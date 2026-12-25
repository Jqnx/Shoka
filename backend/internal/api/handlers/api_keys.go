package handlers

import (
	"Shoka/internal/activity"
	"Shoka/internal/api/response"
	"Shoka/internal/auth"
	"Shoka/internal/database/sqlc"
	"Shoka/internal/util"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
)

const maxAPIKeyNameRunes = 64

// APIKeysHandler manages the current user's scoped API keys.
type APIKeysHandler struct {
	queries  *sqlc.Queries
	logger   *slog.Logger
	activity *activity.Recorder
}

// NewAPIKeysHandler returns an APIKeysHandler backed by the given queries,
// logger, and activity recorder.
func NewAPIKeysHandler(queries *sqlc.Queries, log *slog.Logger, recorder *activity.Recorder) *APIKeysHandler {
	return &APIKeysHandler{
		queries:  queries,
		logger:   log.With("handler", "api_keys"),
		activity: recorder,
	}
}

// APIKeyResponse is the public shape of a stored API key. The plaintext token
// and its hash never appear here.
type APIKeyResponse struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Prefix    string     `json:"prefix"`
	Scopes    []string   `json:"scopes"`
	ExpiresAt *time.Time `json:"expires_at" extensions:"x-nullable"`
	CreatedAt time.Time  `json:"created_at"`
}

// APIKeyListResponse is the response to listing the current user's API keys.
type APIKeyListResponse struct {
	Keys []APIKeyResponse `json:"keys"`
}

// CreateAPIKeyRequest is the body of POST /api/api-keys.
type CreateAPIKeyRequest struct {
	Name      string   `json:"name" example:"Homepage dashboard"`
	Scopes    []string `json:"scopes" enums:"read,write" example:"read,write"`
	ExpiresAt *string  `json:"expires_at" example:"2027-01-01T00:00:00Z" extensions:"x-nullable"`
}

// CreateAPIKeyResponse carries the newly created key's metadata plus its
// plaintext token, which is only returned once at creation.
type CreateAPIKeyResponse struct {
	APIKeyResponse
	Key string `json:"key"`
}

func apiKeyResponse(row sqlc.ApiKey, scopes []string) APIKeyResponse {
	return APIKeyResponse{
		ID:        row.ID,
		Name:      row.Name,
		Prefix:    row.Prefix,
		Scopes:    scopes,
		ExpiresAt: row.ExpiresAt,
		CreatedAt: row.CreatedAt,
	}
}

// parseAPIKeyExpiresAt parses the optional RFC3339 expiry and returns a
// user-facing validation message when it is malformed or not in the future.
func parseAPIKeyExpiresAt(raw *string) (*time.Time, string) {
	if raw == nil {
		return nil, ""
	}

	value := strings.TrimSpace(*raw)
	if value == "" {
		return nil, ""
	}

	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return nil, "expires_at must be an RFC3339 timestamp"
	}

	parsed = parsed.UTC()
	if !parsed.After(time.Now()) {
		return nil, "expires_at must be in the future"
	}

	return &parsed, ""
}

func apiKeyScopesFromStored(raw string) ([]string, error) {
	var scopes []string
	if err := json.Unmarshal([]byte(raw), &scopes); err != nil {
		return nil, err
	}

	if scopes == nil {
		scopes = []string{}
	}

	return scopes, nil
}

// ListAPIKeys godoc
//
//	@Summary		List the current user's API keys
//	@Description	Returns the signed-in user's API keys, including expired ones. Plaintext tokens and hashes are never included.
//	@Tags			api-keys
//	@Produce		json
//	@Success		200	{object}	APIKeyListResponse
//	@Failure		403	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/api-keys [get]
func (h *APIKeysHandler) ListAPIKeys(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromContext(r.Context())

	rows, err := h.queries.ListAPIKeysForUser(r.Context(), userID)
	if err != nil {
		h.logger.Error("list api keys failed", "user_id", userID, "error", err)
		response.InternalError(w, "failed to list api keys")

		return
	}

	keys := make([]APIKeyResponse, 0, len(rows))
	for _, row := range rows {
		scopes, err := apiKeyScopesFromStored(row.Scopes)
		if err != nil {
			h.logger.Error("parse api key scopes failed", "api_key_id", row.ID, "error", err)
			response.InternalError(w, "failed to list api keys")

			return
		}

		keys = append(keys, apiKeyResponse(row, scopes))
	}

	response.JSON(w, http.StatusOK, APIKeyListResponse{Keys: keys})
}

// CreateAPIKey godoc
//
//	@Summary		Create an API key
//	@Description	Creates a scoped API key for the current user. The plaintext key is returned only in this response.
//	@Tags			api-keys
//	@Accept			json
//	@Produce		json
//	@Param			body	body		CreateAPIKeyRequest	true	"API key settings"
//	@Success		201		{object}	CreateAPIKeyResponse
//	@Failure		400		{object}	response.Error
//	@Failure		403		{object}	response.Error
//	@Failure		500		{object}	response.Error
//	@Router			/api/api-keys [post]
func (h *APIKeysHandler) CreateAPIKey(w http.ResponseWriter, r *http.Request) {
	var body CreateAPIKeyRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		response.BadRequest(w, "invalid request body")
		return
	}

	name := strings.TrimSpace(body.Name)
	if name == "" {
		response.BadRequest(w, "name is required")
		return
	}

	if utf8.RuneCountInString(name) > maxAPIKeyNameRunes {
		response.BadRequest(w, "name must be at most 64 characters")
		return
	}

	scopes, ok := auth.NormalizeAPIScopes(body.Scopes)
	if !ok {
		response.BadRequest(w, "scopes must be a non-empty list of known scopes (read, write)")
		return
	}

	expiresAt, expiresErr := parseAPIKeyExpiresAt(body.ExpiresAt)
	if expiresErr != "" {
		response.BadRequest(w, expiresErr)
		return
	}

	id, err := util.GenerateID()
	if err != nil {
		h.logger.Error("generate api key id failed", "error", err)
		response.InternalError(w, "failed to create api key")

		return
	}

	token, prefix, hash, err := auth.NewAPIKeyToken()
	if err != nil {
		h.logger.Error("generate api key token failed", "error", err)
		response.InternalError(w, "failed to create api key")

		return
	}

	scopesJSON, err := json.Marshal(scopes)
	if err != nil {
		h.logger.Error("marshal api key scopes failed", "error", err)
		response.InternalError(w, "failed to create api key")

		return
	}

	row, err := h.queries.CreateAPIKey(r.Context(), sqlc.CreateAPIKeyParams{
		ID:        id,
		UserID:    auth.UserIDFromContext(r.Context()),
		Name:      name,
		Prefix:    prefix,
		KeyHash:   hash,
		Scopes:    string(scopesJSON),
		ExpiresAt: expiresAt,
	})
	if err != nil {
		h.logger.Error("create api key failed", "error", err)
		response.InternalError(w, "failed to create api key")

		return
	}

	h.activity.Record(r.Context(), activity.SeverityInfo, activity.EventAuthAPIKeyCreated,
		fmt.Sprintf("Created API key %q", name))

	response.JSON(w, http.StatusCreated, CreateAPIKeyResponse{
		APIKeyResponse: apiKeyResponse(row, scopes),
		Key:            token,
	})
}

// RevokeAPIKey godoc
//
//	@Summary		Revoke an API key
//	@Description	Permanently deletes one of the current user's API keys. The key stops working immediately.
//	@Tags			api-keys
//	@Param			id	path	string	true	"API key ID"
//	@Success		204	"No Content"
//	@Failure		403	{object}	response.Error
//	@Failure		404	{object}	response.Error
//	@Failure		500	{object}	response.Error
//	@Router			/api/api-keys/{id} [delete]
func (h *APIKeysHandler) RevokeAPIKey(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	userID := auth.UserIDFromContext(r.Context())

	name, err := h.queries.DeleteAPIKeyForUser(r.Context(), sqlc.DeleteAPIKeyForUserParams{
		ID:     id,
		UserID: userID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		response.NotFound(w, "api key not found")
		return
	}

	if err != nil {
		h.logger.Error("revoke api key failed", "api_key_id", id, "error", err)
		response.InternalError(w, "failed to revoke api key")

		return
	}

	h.activity.Record(r.Context(), activity.SeverityInfo, activity.EventAuthAPIKeyRevoked,
		fmt.Sprintf("Revoked API key %q", name))

	response.NoContent(w)
}
