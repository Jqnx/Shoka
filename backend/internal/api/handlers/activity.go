package handlers

import (
	"Shoka/internal/activity"
	"Shoka/internal/api/response"
	"Shoka/internal/database/sqlc"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// ActivityHandler serves the filtered activity log feed.
type ActivityHandler struct {
	Queries *sqlc.Queries
	Log     *slog.Logger
}

// ActivityEntry is one row in the admin activity feed.
type ActivityEntry struct {
	ID        int64     `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	Severity  string    `json:"severity"`
	Category  string    `json:"category"`
	EventType string    `json:"event_type"`
	Message   string    `json:"message"`
	UserID    *string   `json:"user_id"`
	ActorName string    `json:"actor_name"`
}

// ActivityPage is a filtered page of activity entries and the matching total.
type ActivityPage struct {
	Entries []ActivityEntry `json:"entries"`
	Total   int64           `json:"total"`
	Limit   int             `json:"limit"`
	Offset  int             `json:"offset"`
}

// NewActivityHandler returns an ActivityHandler backed by queries and logger.
func NewActivityHandler(queries *sqlc.Queries, logger *slog.Logger) *ActivityHandler {
	return &ActivityHandler{
		Queries: queries,
		Log:     logger.With("handler", "activity"),
	}
}

// activityQuery is the validated filter and page requested by the caller.
type activityQuery struct {
	category string
	severity string
	since    string
	until    string
	limit    int
	offset   int
}

// parseActivityQuery validates every query parameter, returning a
// user-facing message when one is invalid.
func parseActivityQuery(r *http.Request) (activityQuery, string) {
	raw := r.URL.Query()

	category, severity, since, until, problem := parseActivityFilters(raw)
	if problem != "" {
		return activityQuery{}, problem
	}

	limit, offset, problem := parseActivityPaging(raw)
	if problem != "" {
		return activityQuery{}, problem
	}

	return activityQuery{
		category: category,
		severity: severity,
		since:    since,
		until:    until,
		limit:    limit,
		offset:   offset,
	}, ""
}

func parseActivityFilters(raw url.Values) (string, string, string, string, string) {
	category := raw.Get("category")
	if category != "" && !activity.ValidCategory(category) {
		return "", "", "", "", "invalid category"
	}

	severity := raw.Get("severity")
	if severity != "" && !activity.ValidSeverity(severity) {
		return "", "", "", "", "invalid severity"
	}

	since, sinceTime, problem := parseActivityTime(raw.Get("since"), "since")
	if problem != "" {
		return "", "", "", "", problem
	}

	until, untilTime, problem := parseActivityTime(raw.Get("until"), "until")
	if problem != "" {
		return "", "", "", "", problem
	}

	if sinceTime != nil && untilTime != nil && !sinceTime.Before(*untilTime) {
		return "", "", "", "", "since must be before until"
	}

	return category, severity, since, until, ""
}

func parseActivityPaging(raw url.Values) (int, int, string) {
	limit := 50

	if rawLimit := raw.Get("limit"); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed < 1 || parsed > 200 {
			return 0, 0, "limit must be between 1 and 200"
		}

		limit = parsed
	}

	offset := 0

	if rawOffset := raw.Get("offset"); rawOffset != "" {
		parsed, err := strconv.Atoi(rawOffset)
		if err != nil || parsed < 0 {
			return 0, 0, "offset must be zero or greater"
		}

		offset = parsed
	}

	return limit, offset, ""
}

// GetActivity godoc
//
//	@Summary		List activity log entries
//	@Description	Returns the admin activity feed, newest first, filtered by optional category, severity, and time range.
//	@Tags			admin
//	@Produce		json
//	@Param			category	query		string	false	"Filter by category (auth, user, library, archive, audio, maintenance, job, settings)"
//	@Param			severity	query		string	false	"Filter by severity (info, warning, error)"
//	@Param			since		query		string	false	"Include entries at or after this RFC3339 timestamp"
//	@Param			until		query		string	false	"Include entries before this RFC3339 timestamp"
//	@Param			limit		query		int		false	"Page size (1-200)"	default(50)
//	@Param			offset		query		int		false	"Number of entries to skip"	default(0)
//	@Success		200			{object}	ActivityPage
//	@Failure		400			{object}	response.Error
//	@Failure		403			{object}	response.Error
//	@Failure		500			{object}	response.Error
//	@Router			/api/admin/activity [get]
func (h *ActivityHandler) GetActivity(w http.ResponseWriter, r *http.Request) {
	filter, problem := parseActivityQuery(r)
	if problem != "" {
		response.BadRequest(w, problem)

		return
	}

	total, err := h.Queries.CountActivityLog(r.Context(), sqlc.CountActivityLogParams{
		Category: filter.category,
		Severity: filter.severity,
		Since:    filter.since,
		Until:    filter.until,
	})
	if err != nil {
		h.Log.Error("count activity failed", "error", err)
		response.InternalError(w, "failed to load activity log")

		return
	}

	rows, err := h.Queries.ListActivityLog(r.Context(), sqlc.ListActivityLogParams{
		Category: filter.category,
		Severity: filter.severity,
		Since:    filter.since,
		Until:    filter.until,
		Offset:   int64(filter.offset),
		Limit:    int64(filter.limit),
	})
	if err != nil {
		h.Log.Error("list activity failed", "error", err)
		response.InternalError(w, "failed to load activity log")

		return
	}

	entries := make([]ActivityEntry, 0, len(rows))
	for _, row := range rows {
		entries = append(entries, ActivityEntry{
			ID:        row.ID,
			CreatedAt: row.CreatedAt,
			Severity:  row.Severity,
			Category:  row.Category,
			EventType: row.EventType,
			Message:   row.Message,
			UserID:    row.UserID,
			ActorName: row.ActorName,
		})
	}

	response.JSON(w, http.StatusOK, ActivityPage{
		Entries: entries,
		Total:   total,
		Limit:   filter.limit,
		Offset:  filter.offset,
	})
}

func parseActivityTime(raw, name string) (string, *time.Time, string) {
	if raw == "" {
		return "", nil, ""
	}

	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return "", nil, name + " must be an RFC3339 timestamp"
	}

	return parsed.UTC().Format(time.RFC3339), &parsed, ""
}
