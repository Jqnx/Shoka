// Package api exposes the HTTP API: it wires the chi router, the auth and
// permission middleware, and delegates each route to a handler in
// internal/api/handlers.
package api

import (
	"Shoka/internal/api/response"
	"Shoka/internal/auth"
	"Shoka/internal/database"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"
)

// authenticatedCaller is the identity resolved from either a session or an API
// key before the request context is populated.
type authenticatedCaller struct {
	userID     string
	name       string
	role       string
	banned     bool
	authMethod string
	scopes     []string
}

// resolveCaller resolves a Bearer API key or a Better Auth session. API key
// lookup failures return an error; an unknown or expired session is treated the
// same as no session (nil, nil), preserving the existing middleware behavior.
func resolveCaller(ctx context.Context, db *sql.DB, token, source string) (*authenticatedCaller, error) {
	if source == credentialBearer && strings.HasPrefix(token, auth.APIKeyTokenPrefix) {
		key, err := database.GetAPIKeyAuth(ctx, db, auth.HashAPIKeyToken(token))
		if err != nil {
			return nil, err
		}

		if key == nil {
			return nil, nil
		}

		return &authenticatedCaller{
			userID:     key.UserID,
			name:       key.Name,
			role:       key.Role,
			banned:     key.Banned,
			authMethod: auth.AuthMethodAPIKey,
			scopes:     key.Scopes,
		}, nil
	}

	session, err := database.GetSession(ctx, db, token)
	if err != nil || session == nil {
		//nolint:nilerr // session lookup failures stay 401, matching the prior middleware behavior.
		return nil, nil
	}

	return &authenticatedCaller{
		userID:     session.UserID,
		name:       session.Name,
		role:       session.Role,
		banned:     session.Banned,
		authMethod: auth.AuthMethodSession,
	}, nil
}

func authMiddleware(db *sql.DB) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, source, err := extractToken(r)
			if err != nil || token == "" {
				response.Unauthorized(w)
				return
			}

			ctx := r.Context()

			caller, err := resolveCaller(ctx, db, token, source)
			if err != nil {
				response.InternalError(w, "failed to resolve api key")
				return
			}

			if caller == nil {
				response.Unauthorized(w)
				return
			}

			// Banning deletes the user's sessions, so this is normally
			// unreachable - it's here so a stale token can't outlive a ban.
			if caller.banned {
				response.Forbidden(w, "account is banned")
				return
			}

			ctx = auth.WithRole(auth.WithUserID(ctx, caller.userID), caller.role)
			ctx = auth.WithUserName(ctx, caller.name)
			ctx = auth.WithAuthMethod(ctx, caller.authMethod)

			if caller.authMethod == auth.AuthMethodAPIKey {
				ctx = auth.WithAPIScopes(ctx, caller.scopes)
			}

			// Admins bypass the access list, so their request carries no
			// scope entry and LibraryScopeFromContext reports unrestricted.
			if !auth.IsAdmin(caller.role) {
				ids, err := database.AccessibleLibraryIDs(ctx, db, caller.userID)
				if err != nil {
					response.InternalError(w, "failed to resolve library access")
					return
				}

				ctx = auth.WithLibraryScope(ctx, auth.LibraryScope{IDs: ids})
			}

			if caller.authMethod == auth.AuthMethodAPIKey &&
				!slices.Contains(caller.scopes, requiredAPIScope(r.Method)) {
				response.Forbidden(w, "api key lacks required scope")
				return
			}

			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// requiredAPIScope maps an HTTP method to the API key scope needed to use it.
func requiredAPIScope(method string) string {
	if method == http.MethodGet || method == http.MethodHead {
		return auth.APIScopeRead
	}

	return auth.APIScopeWrite
}

// requireSession rejects API key callers on session-only routes. Must be
// mounted inside the authMiddleware group.
func requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if auth.AuthMethodFromContext(r.Context()) == auth.AuthMethodAPIKey {
			response.Forbidden(w, "api keys cannot manage api keys")
			return
		}

		next.ServeHTTP(w, r)
	})
}

// requirePermission gates a route behind the role matrix in internal/auth.
// Must be mounted inside the authMiddleware group - it reads the role that
// puts on the request context.
func requirePermission(permission auth.Permission) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !auth.Can(auth.RoleFromContext(r.Context()), permission) {
				response.Forbidden(w, "insufficient permissions")
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// sessionCookieName is the unprefixed Better Auth session cookie. Better Auth
// prepends "__Secure-" when its baseURL is https, so a production instance
// behind TLS sends "__Secure-better-auth.session_token" instead; both carry
// the same token.
const sessionCookieName = "better-auth.session_token"

const (
	credentialBearer        = "bearer"
	credentialSessionCookie = "session_cookie"
)

// extractToken checks the Authorization header first, then falls back
// to the Better Auth session cookie. It returns the credential source so
// callers can tell a Bearer API key from a session token.
func extractToken(r *http.Request) (string, string, error) {
	// Authorization: Bearer <token>
	header := r.Header.Get("Authorization")

	token, ok := strings.CutPrefix(header, "Bearer ")
	if ok {
		return token, credentialBearer, nil
	}

	// Prefer the secure name: after an http -> https move the browser can still
	// send the old plain cookie, and Better Auth only writes/clears the secure
	// one, so it is the authoritative session.
	// A missing cookie just means "no token" — any other error is real.
	cookie, err := r.Cookie("__Secure-" + sessionCookieName)
	if errors.Is(err, http.ErrNoCookie) {
		cookie, err = r.Cookie(sessionCookieName)
	}

	if errors.Is(err, http.ErrNoCookie) {
		return "", "", nil
	}

	if err != nil {
		return "", "", err
	}

	cookieToken, _, _ := strings.Cut(cookie.Value, ".")

	return cookieToken, credentialSessionCookie, nil
}
