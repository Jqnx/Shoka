package sources

import (
	"Shoka/internal/metadata"
	"os"
	"path/filepath"
	"testing"
)

func TestFilenameSourceKeepsDottedDirectoryNames(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		fileName string
		isDir    bool
	}{
		{name: "directory", fileName: "Title.v1", isDir: true},
		{name: "archive file", fileName: "Title.v1.cbz"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			path := filepath.Join(t.TempDir(), tc.fileName)
			if tc.isDir {
				if err := os.MkdirAll(path, 0o750); err != nil {
					t.Fatalf("mkdir %s: %v", path, err)
				}
			} else if err := os.WriteFile(path, []byte("archive"), 0o600); err != nil {
				t.Fatalf("write %s: %v", path, err)
			}

			result, err := NewFilenameSource().Fetch(t.Context(), metadata.Input{FilePath: path})
			if err != nil {
				t.Fatalf("fetch filename metadata: %v", err)
			}

			if result.Title == nil || *result.Title != "Title.v1" {
				t.Fatalf("title = %v, want Title.v1", result.Title)
			}
		})
	}
}
