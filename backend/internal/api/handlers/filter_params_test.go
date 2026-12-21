package handlers

import (
	"Shoka/internal/auth"
	"net/http"
	"net/http/httptest"
	"testing"
)

const filterStatusInProgress = "in_progress"

func TestFilterParamsArchiveReadStatus(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		query string
		want  string
	}{
		"unread":      {"unread", "unread"},
		"in progress": {filterStatusInProgress, filterStatusInProgress},
		"completed":   {"completed", "completed"},
		"unknown":     {"bogus", ""},
		"absent":      {"", ""},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			target := "/api/archives"
			if tc.query != "" {
				target += "?read_status=" + tc.query
			}

			ctx := auth.WithUserID(t.Context(), "user1")
			req := httptest.NewRequestWithContext(ctx, http.MethodGet, target, nil)

			f := archiveFilterFromRequest(req)
			if f.ReadStatus != tc.want {
				t.Fatalf("ReadStatus = %q, want %q", f.ReadStatus, tc.want)
			}

			if f.UserID != "user1" {
				t.Fatalf("UserID = %q, want user1", f.UserID)
			}
		})
	}
}

func TestFilterParamsAudioPlayStatus(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		query string
		want  string
	}{
		"unplayed":    {"unplayed", "unplayed"},
		"in progress": {filterStatusInProgress, filterStatusInProgress},
		"finished":    {"finished", "finished"},
		"unknown":     {"bogus", ""},
		"absent":      {"", ""},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			target := "/api/audio"
			if tc.query != "" {
				target += "?play_status=" + tc.query
			}

			ctx := auth.WithUserID(t.Context(), "user1")
			req := httptest.NewRequestWithContext(ctx, http.MethodGet, target, nil)

			f := audioFilterFromRequest(req, 1, 10)
			if f.PlayStatus != tc.want {
				t.Fatalf("PlayStatus = %q, want %q", f.PlayStatus, tc.want)
			}

			if f.UserID != "user1" {
				t.Fatalf("UserID = %q, want user1", f.UserID)
			}
		})
	}
}
