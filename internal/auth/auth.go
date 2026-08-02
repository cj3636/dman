package auth

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

const maxBearerTokenSize = 8 << 10

// ValidateBearerToken validates the token68 syntax used by an HTTP Bearer
// credential. Token resolution belongs to config; this function is the one
// syntax rule shared by startup validation and HTTP clients.
func ValidateBearerToken(token string) error {
	if token == "" {
		return errors.New("empty bearer token")
	}
	if len(token) > maxBearerTokenSize {
		return fmt.Errorf("bearer token exceeds %d bytes", maxBearerTokenSize)
	}
	equals := false
	baseCharacters := 0
	for _, character := range []byte(token) {
		if character == '=' {
			equals = true
			continue
		}
		if equals || !isTokenCharacter(character) {
			return errors.New("bearer token contains characters outside the HTTP bearer-token syntax")
		}
		baseCharacters++
	}
	if baseCharacters == 0 {
		return errors.New("bearer token must contain at least one non-padding character")
	}
	return nil
}

func isTokenCharacter(character byte) bool {
	return character >= 'a' && character <= 'z' ||
		character >= 'A' && character <= 'Z' ||
		character >= '0' && character <= '9' ||
		strings.ContainsRune("-._~+/", rune(character))
}

// Bearer requires one exact bearer token. The token is resolved once during
// startup; request handlers never read configuration or environment state.
func Bearer(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		provided := strings.TrimSpace(r.Header.Get("Authorization"))
		if !strings.HasPrefix(provided, "Bearer ") || !equal(provided[len("Bearer "):], token) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="dman"`)
			writeError(w, http.StatusUnauthorized, "invalid bearer token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func equal(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func writeError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
