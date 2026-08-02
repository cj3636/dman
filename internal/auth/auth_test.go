package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBearer(t *testing.T) {
	h := Bearer("secret", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	for _, tc := range []struct {
		name   string
		header string
		want   int
	}{
		{name: "valid", header: "Bearer secret", want: http.StatusNoContent},
		{name: "wrong", header: "Bearer other", want: http.StatusUnauthorized},
		{name: "missing", want: http.StatusUnauthorized},
		{name: "wrong scheme", header: "Basic secret", want: http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			res := httptest.NewRecorder()
			h.ServeHTTP(res, req)
			if res.Code != tc.want {
				t.Fatalf("status = %d, want %d", res.Code, tc.want)
			}
		})
	}
}

func TestValidateBearerToken(t *testing.T) {
	for _, valid := range []string{"secret", "header.payload.signature", "abc+/==", "a_b-c~d"} {
		if err := ValidateBearerToken(valid); err != nil {
			t.Errorf("ValidateBearerToken(%q): %v", valid, err)
		}
	}
	for _, invalid := range []string{"", "=", "has space", "line\nbreak", "abc=def", "é"} {
		if err := ValidateBearerToken(invalid); err == nil {
			t.Errorf("ValidateBearerToken(%q) succeeded", invalid)
		}
	}
}
