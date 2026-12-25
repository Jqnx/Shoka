package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
)

// API key token and scope constants.
const (
	APIKeyTokenPrefix  = "shoka_"
	APIKeyPrefixLength = 12
	APIScopeRead       = "read"
	APIScopeWrite      = "write"
)

// Auth methods carried on the request context.
const (
	AuthMethodSession = "session"
	AuthMethodAPIKey  = "api_key"
)

// APIKeyScopes lists the valid scopes in canonical order.
var APIKeyScopes = []string{APIScopeRead, APIScopeWrite}

const (
	authMethodKey contextKey = "auth_method"
	apiScopesKey  contextKey = "api_scopes"
)

// NewAPIKeyToken generates a random API key token, its display prefix, and the
// hash stored in the database.
func NewAPIKeyToken() (token, prefix, hash string, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", "", err
	}

	token = APIKeyTokenPrefix + base64.RawURLEncoding.EncodeToString(raw)

	return token, token[:APIKeyPrefixLength], HashAPIKeyToken(token), nil
}

// HashAPIKeyToken returns the lowercase hex SHA-256 hash of a full key token.
func HashAPIKeyToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// NormalizeAPIScopes validates and deduplicates scopes, returning them in
// canonical order. It reports false when the list is empty or has an unknown
// scope.
func NormalizeAPIScopes(scopes []string) ([]string, bool) {
	if len(scopes) == 0 {
		return nil, false
	}

	seen := make(map[string]struct{}, len(scopes))
	for _, scope := range scopes {
		switch scope {
		case APIScopeRead, APIScopeWrite:
			seen[scope] = struct{}{}
		default:
			return nil, false
		}
	}

	normalized := make([]string, 0, len(seen))
	for _, scope := range APIKeyScopes {
		if _, ok := seen[scope]; ok {
			normalized = append(normalized, scope)
		}
	}

	return normalized, true
}

// WithAuthMethod returns a copy of ctx carrying the caller's auth method.
func WithAuthMethod(ctx context.Context, method string) context.Context {
	return context.WithValue(ctx, authMethodKey, method)
}

// AuthMethodFromContext returns the auth method stored in ctx, or "" if none
// was set.
//
//nolint:revive // name pairs with WithAuthMethod.
func AuthMethodFromContext(ctx context.Context) string {
	method, _ := ctx.Value(authMethodKey).(string)
	return method
}

// WithAPIScopes returns a copy of ctx carrying an API key's granted scopes.
func WithAPIScopes(ctx context.Context, scopes []string) context.Context {
	return context.WithValue(ctx, apiScopesKey, scopes)
}

// APIScopesFromContext returns the API key scopes stored in ctx, or nil when
// the caller did not authenticate with an API key.
func APIScopesFromContext(ctx context.Context) []string {
	scopes, _ := ctx.Value(apiScopesKey).([]string)
	return scopes
}
