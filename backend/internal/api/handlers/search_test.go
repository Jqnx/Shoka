package handlers

import (
	"Shoka/internal/auth"
	"Shoka/internal/database"
	"slices"
	"testing"
)

const (
	scopeTestLibraryOne = "lib1"
	scopeTestLibraryTwo = "lib2"
)

type scopeFilterCase struct {
	name    string
	scope   auth.LibraryScope
	id      string
	want    []string
	wantNil bool
	wantOK  bool
}

var scopeFilterCases = []scopeFilterCase{
	{"unrestricted stays nil", auth.LibraryScope{}, "", nil, true, true},
	{"restricted gets allowed ids", auth.LibraryScope{IDs: []string{scopeTestLibraryOne}}, "", []string{scopeTestLibraryOne}, false, true},
	{"restricted with no ids stays empty", auth.LibraryScope{IDs: []string{}}, "", []string{}, false, true},
	{"explicit allowed", auth.LibraryScope{IDs: []string{scopeTestLibraryOne}}, scopeTestLibraryOne, nil, true, true},
	{"explicit disallowed", auth.LibraryScope{IDs: []string{scopeTestLibraryOne}}, scopeTestLibraryTwo, nil, true, false},
}

func assertScopedLibraryIDs(t *testing.T, got, want []string, wantNil bool) {
	t.Helper()

	if wantNil {
		if got != nil {
			t.Fatalf("LibraryIDs = %#v, want nil", got)
		}

		return
	}

	if got == nil {
		t.Fatalf("LibraryIDs = nil, want %#v", want)
	}

	if !slices.Equal(got, want) {
		t.Fatalf("LibraryIDs = %#v, want %#v", got, want)
	}
}

func TestScopeArchiveFilter(t *testing.T) {
	t.Parallel()

	for _, tc := range scopeFilterCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			f := database.ArchiveFilter{LibraryID: tc.id}
			if got := scopeArchiveFilter(tc.scope, &f); got != tc.wantOK {
				t.Fatalf("scopeArchiveFilter = %v, want %v", got, tc.wantOK)
			}

			assertScopedLibraryIDs(t, f.LibraryIDs, tc.want, tc.wantNil)
		})
	}
}

func TestScopeAudioFilter(t *testing.T) {
	t.Parallel()

	for _, tc := range scopeFilterCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			f := database.AudioFilter{LibraryID: tc.id}
			if got := scopeAudioFilter(tc.scope, &f); got != tc.wantOK {
				t.Fatalf("scopeAudioFilter = %v, want %v", got, tc.wantOK)
			}

			assertScopedLibraryIDs(t, f.LibraryIDs, tc.want, tc.wantNil)
		})
	}
}
