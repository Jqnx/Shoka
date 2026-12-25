package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"testing"
)

func TestNewAPIKeyToken(t *testing.T) {
	t.Parallel()

	token, prefix, hash, err := NewAPIKeyToken()
	if err != nil {
		t.Fatalf("NewAPIKeyToken() error = %v", err)
	}

	if !strings.HasPrefix(token, APIKeyTokenPrefix) {
		t.Errorf("token %q does not start with %q", token, APIKeyTokenPrefix)
	}

	if wantLen := len(APIKeyTokenPrefix) + 43; len(token) != wantLen {
		t.Errorf("len(token) = %d, want %d", len(token), wantLen)
	}

	if prefix != token[:APIKeyPrefixLength] {
		t.Errorf("prefix = %q, want %q", prefix, token[:APIKeyPrefixLength])
	}

	sum := sha256.Sum256([]byte(token))

	wantHash := hex.EncodeToString(sum[:])
	if hash != wantHash || hash != HashAPIKeyToken(token) {
		t.Errorf("hash = %q, want %q", hash, wantHash)
	}

	token2, prefix2, hash2, err := NewAPIKeyToken()
	if err != nil {
		t.Fatalf("second NewAPIKeyToken() error = %v", err)
	}

	if token == token2 || prefix == prefix2 || hash == hash2 {
		t.Error("two generated API keys should differ")
	}
}

func TestNormalizeAPIScopes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input []string
		want  []string
		ok    bool
	}{
		{name: "read only", input: []string{APIScopeRead}, want: []string{APIScopeRead}, ok: true},
		{name: "write only", input: []string{APIScopeWrite}, want: []string{APIScopeWrite}, ok: true},
		{
			name:  "deduplicates and uses canonical order",
			input: []string{APIScopeWrite, APIScopeRead, APIScopeWrite},
			want:  []string{APIScopeRead, APIScopeWrite},
			ok:    true,
		},
		{name: "empty list", input: []string{}, ok: false},
		{name: "nil list", input: nil, ok: false},
		{name: "unknown scope", input: []string{"admin"}, ok: false},
		{name: "mixed known and unknown", input: []string{APIScopeRead, "admin"}, ok: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := NormalizeAPIScopes(tt.input)
			if ok != tt.ok {
				t.Fatalf("NormalizeAPIScopes() ok = %v, want %v", ok, tt.ok)
			}

			if !slices.Equal(got, tt.want) {
				t.Errorf("NormalizeAPIScopes() = %v, want %v", got, tt.want)
			}
		})
	}
}
