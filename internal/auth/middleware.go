package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"git.tyss.io/cj3636/dman/internal/config"
)

func Bearer(expected string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if expected == "" {
				http.Error(w, "auth disabled", http.StatusUnauthorized)
				return
			}
			authz := r.Header.Get("Authorization")
			if !strings.HasPrefix(authz, "Bearer ") || strings.TrimPrefix(authz, "Bearer ") != expected {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func Scoped(cfg *config.Config, requiredScope string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if cfg == nil {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			authz := r.Header.Get("Authorization")
			if !strings.HasPrefix(authz, "Bearer ") {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			token := strings.TrimPrefix(authz, "Bearer ")
			if token == "" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			if ok, code := authorize(cfg, token, requiredScope); ok {
				next.ServeHTTP(w, r)
			} else {
				http.Error(w, http.StatusText(code), code)
			}
		})
	}
}

func authorize(cfg *config.Config, token, requiredScope string) (bool, int) {
	legacy := cfg.AuthTokenValue()
	if legacy != "" && subtle.ConstantTimeCompare([]byte(token), []byte(legacy)) == 1 {
		return true, http.StatusOK
	}

	hash := HashToken(token)
	unlock := cfg.LockAuth()
	defer unlock()
	for i := range cfg.Auth.Tokens {
		t := &cfg.Auth.Tokens[i]
		if t.Revoked || t.Hash == "" {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(hash), []byte(t.Hash)) != 1 {
			continue
		}
		if expired(t.ExpiresAt) {
			return false, http.StatusUnauthorized
		}
		if !hasScope(t.Scopes, requiredScope) {
			return false, http.StatusForbidden
		}
		t.LastUsed = time.Now().UTC().Format(time.RFC3339)
		return true, http.StatusOK
	}
	return false, http.StatusUnauthorized
}

func expired(value string) bool {
	if value == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, value)
	return err == nil && time.Now().UTC().After(t)
}

func hasScope(scopes []string, required string) bool {
	for _, scope := range scopes {
		scope = strings.TrimSpace(strings.ToLower(scope))
		if scope == "*" || scope == "admin" || scope == strings.ToLower(required) {
			return true
		}
	}
	return false
}
