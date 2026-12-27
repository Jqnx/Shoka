package database

import "testing"

func TestTitleSortKey(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		title string
		want  string
	}{
		"empty":                       {"", ""},
		"plain":                       {"Middle", "Middle"},
		"plain leading spaces":        {"  Middle", "Middle"},
		"single square group":         {"[Circle] Jogging", "Jogging"},
		"single round group":          {"(Circle) Alpha", "Alpha"},
		"two adjacent groups":         {"[Circle] [Artist] 2 Beta", "2 Beta"},
		"separated groups":            {"[Circle] - (Artist) Bravo", "Bravo"},
		"three groups":                {"[Circle] [Artist] [Series] Charlie", "Charlie"},
		"alphanumeric title":          {"[Circle] 2nd Season", "2nd Season"},
		"separator only after group":  {"[Circle] - Title", "Title"},
		"numeric title without group": {"123 Numeric", "123 Numeric"},
		"unclosed group":              {"[Circle Title", "[Circle Title"},
		"only group":                  {"[Circle]", ""},
		"beyond group limit":          {"[A] [B] [C] [D] [E] [F] [G] Title", "[G] Title"},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if got := titleSortKey(tc.title); got != tc.want {
				t.Errorf("titleSortKey(%q) = %q, want %q", tc.title, got, tc.want)
			}
		})
	}
}
