// Package activity records administrative and system events in the shared
// activity log and prunes entries past their configured retention.
package activity

import (
	"Shoka/internal/auth"
	"Shoka/internal/database/sqlc"
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

// Severity classifies how much attention an entry deserves.
type Severity string

// Severity levels.
const (
	SeverityInfo    Severity = "info"
	SeverityWarning Severity = "warning"
	SeverityError   Severity = "error"
)

// Categories are the stable prefixes of event types.
const (
	CategoryAuth        = "auth"
	CategoryUser        = "user"
	CategoryLibrary     = "library"
	CategoryArchive     = "archive"
	CategoryAudio       = "audio"
	CategoryMaintenance = "maintenance"
	CategoryJob         = "job"
	CategorySettings    = "settings"
)

// Event types recorded by the backend and frontend.
const (
	EventAuthSignedIn          = "auth.signed_in"
	EventAuthSignInFailed      = "auth.sign_in_failed"
	EventAuthSignedOut         = "auth.signed_out"
	EventAuthAccountRegistered = "auth.account_registered"
	EventAuthPasswordChanged   = "auth.password_changed"
	EventAuthAPIKeyCreated     = "auth.api_key_created" //nolint:gosec // event type, not a credential
	EventAuthAPIKeyRevoked     = "auth.api_key_revoked" //nolint:gosec // event type, not a credential

	EventUserCreated             = "user.created"
	EventUserUpdated             = "user.updated"
	EventUserRoleChanged         = "user.role_changed"
	EventUserBanned              = "user.banned"
	EventUserUnbanned            = "user.unbanned"
	EventUserSessionsRevoked     = "user.sessions_revoked"
	EventUserPasswordReset       = "user.password_reset"
	EventUserDeleted             = "user.deleted"
	EventUserLibraryAccessUpdate = "user.library_access_updated"

	EventLibraryCreated       = "library.created"
	EventLibraryUpdated       = "library.updated"
	EventLibraryDeleted       = "library.deleted"
	EventLibraryScanCompleted = "library.scan_completed"
	EventLibraryScanFailed    = "library.scan_failed"

	EventArchiveRead    = "archive.read"
	EventArchiveDeleted = "archive.deleted"

	EventAudioListened = "audio.listened"

	EventMaintenanceCovers              = "maintenance.covers"
	EventMaintenancePHashes             = "maintenance.phashes"
	EventMaintenanceBackupCreated       = "maintenance.backup_created"
	EventMaintenanceBackupFailed        = "maintenance.backup_failed"
	EventMaintenanceBackupDeleted       = "maintenance.backup_deleted"
	EventMaintenanceBackupRestoreStaged = "maintenance.backup_restore_staged"
	EventMaintenanceBackupRestored      = "maintenance.backup_restored"

	EventJobFailed = "job.failed"

	EventSettingsSignupChanged = "settings.signup_changed"
)

// ValidCategory reports whether category is a known event category.
func ValidCategory(category string) bool {
	switch category {
	case CategoryAuth, CategoryUser, CategoryLibrary, CategoryArchive, CategoryAudio, CategoryMaintenance, CategoryJob, CategorySettings:
		return true
	default:
		return false
	}
}

// ValidSeverity reports whether severity is a known severity.
func ValidSeverity(severity string) bool {
	switch Severity(severity) {
	case SeverityInfo, SeverityWarning, SeverityError:
		return true
	default:
		return false
	}
}

// Recorder writes activity events and prunes expired entries. Record is
// best-effort: it logs its own failures and never propagates them.
type Recorder struct {
	queries       *sqlc.Queries
	retentionDays int
	log           *slog.Logger
}

// NewRecorder constructs a Recorder. retentionDays <= 0 disables pruning.
func NewRecorder(queries *sqlc.Queries, retentionDays int, log *slog.Logger) *Recorder {
	if log == nil {
		log = slog.Default()
	}

	return &Recorder{queries: queries, retentionDays: retentionDays, log: log}
}

// Record inserts an entry for the event, using the authenticated user and
// display name carried by ctx. A nil Recorder is a no-op.
func (r *Recorder) Record(ctx context.Context, severity Severity, eventType, message string) {
	if r == nil || r.queries == nil {
		return
	}

	category, _, ok := strings.Cut(eventType, ".")
	if !ok || !ValidCategory(category) || !ValidSeverity(string(severity)) {
		r.log.Warn("discarding invalid activity event", "event_type", eventType, "severity", severity)
		return
	}

	userID := auth.UserIDFromContext(ctx)

	var userIDPtr *string
	if userID != "" {
		userIDPtr = &userID
	}

	err := r.queries.InsertActivityLog(ctx, sqlc.InsertActivityLogParams{
		Severity:  string(severity),
		Category:  category,
		EventType: eventType,
		Message:   message,
		UserID:    userIDPtr,
		ActorName: auth.UserNameFromContext(ctx),
	})
	if err != nil {
		r.log.Error("failed to record activity", "event_type", eventType, "error", err)
	}
}

// RecordOnce behaves like Record, but skips the entry when the same user
// already recorded the same event type and message within window. It is for
// start markers whose client may retry or reload within one reading session.
func (r *Recorder) RecordOnce(ctx context.Context, severity Severity, eventType, message string, window time.Duration) {
	if r == nil || r.queries == nil {
		return
	}

	userID := auth.UserIDFromContext(ctx)
	if userID == "" || window <= 0 {
		r.Record(ctx, severity, eventType, message)
		return
	}

	modifier := fmt.Sprintf("-%d seconds", int(window/time.Second))

	recent, err := r.queries.HasRecentActivity(ctx, sqlc.HasRecentActivityParams{
		UserID:    &userID,
		EventType: eventType,
		Message:   message,
		Modifier:  modifier,
	})
	if err != nil {
		r.log.Error("failed to check recent activity", "event_type", eventType, "error", err)
		r.Record(ctx, severity, eventType, message)

		return
	}

	if recent {
		return
	}

	r.Record(ctx, severity, eventType, message)
}

// Start launches the background retention loop. It returns immediately and
// stops when ctx is canceled or retention is disabled.
func (r *Recorder) Start(ctx context.Context) {
	if r == nil || r.queries == nil || r.retentionDays <= 0 {
		return
	}

	go func() {
		days := strconv.Itoa(r.retentionDays)
		prune := func() {
			if err := r.queries.DeleteActivityLogOlderThan(ctx, days); err != nil {
				r.log.Error("failed to prune activity log", "days", r.retentionDays, "error", err)
			}
		}

		prune()

		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				prune()
			}
		}
	}()
}
