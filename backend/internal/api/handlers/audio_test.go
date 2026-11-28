package handlers

import (
	"Shoka/internal/database/sqlc"
	"testing"
)

func TestAudioDlsiteID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		audio sqlc.Audio
		want  string
	}{
		{"folder code", sqlc.Audio{FolderPath: "/mnt/voice/RJ01074235", Title: "Title"}, "RJ01074235"},
		{"lowercase folder code", sqlc.Audio{FolderPath: "/mnt/voice/rj01074235"}, "RJ01074235"},
		{"title fallback", sqlc.Audio{FolderPath: "/mnt/voice/custom", Title: "[VJ01000123] Work"}, "VJ01000123"},
		{"no code", sqlc.Audio{FolderPath: "/mnt/voice/custom", Title: "Work"}, ""},
	}

	for _, test := range tests {
		if got := audioDlsiteID(test.audio); got != test.want {
			t.Errorf("%s: audioDlsiteID() = %q, want %q", test.name, got, test.want)
		}
	}
}

func TestAudioDlsiteURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		audio sqlc.Audio
		want  string
	}{
		{
			name: "stored url",
			audio: sqlc.Audio{
				FolderPath: "/mnt/voice/BJ01000123",
				DlsiteUrl:  "https://www.dlsite.com/girls/work/=/product_id/BJ01000123.html",
			},
			want: "https://www.dlsite.com/girls/work/=/product_id/BJ01000123.html",
		},
		{
			name:  "rj fallback",
			audio: sqlc.Audio{FolderPath: "/mnt/voice/RJ01074235"},
			want:  "https://www.dlsite.com/maniax/work/=/product_id/RJ01074235.html",
		},
		{
			name:  "bj without stored url",
			audio: sqlc.Audio{FolderPath: "/mnt/voice/BJ01000123"},
			want:  "",
		},
		{
			name: "invalid stored url falls back for rj",
			audio: sqlc.Audio{
				FolderPath: "/mnt/voice/RJ01074235",
				DlsiteUrl:  "https://evil.example/work/=/product_id/RJ01074235.html",
			},
			want: "https://www.dlsite.com/maniax/work/=/product_id/RJ01074235.html",
		},
	}

	for _, test := range tests {
		if got := audioDlsiteURL(test.audio); got != test.want {
			t.Errorf("%s: audioDlsiteURL() = %q, want %q", test.name, got, test.want)
		}
	}
}

func TestTrackFolder(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"chapter.wav":                 "",
		"SEあり/chapter.wav":            "SEあり",
		"SEなし/disc1/chapter.wav":      "SEなし/disc1",
		"01_WAV/SEあり/track 01.wav":    "01_WAV/SEあり",
		"01_本編『SEありWAV』/track 01.wav": "01_本編『SEありWAV』",
	}

	for path, want := range tests {
		if got := trackFolder(path); got != want {
			t.Errorf("trackFolder(%q) = %q, want %q", path, got, want)
		}
	}
}
