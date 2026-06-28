package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"git.tyss.io/cj3636/dman/internal/auth"
	"git.tyss.io/cj3636/dman/internal/config"
	"git.tyss.io/cj3636/dman/internal/logx"
	"git.tyss.io/cj3636/dman/internal/storage"
)

func TestScopedTokenAllowsOnlyConfiguredScopes(t *testing.T) {
	cfg := &config.Config{
		ServerURL: "http://x",
		Users:     map[string]config.User{"u": {Home: t.TempDir() + "/"}},
		Auth: config.AuthConfig{Tokens: []config.ClientToken{{
			ClientID: "client-a",
			TokenID:  "read-token",
			Hash:     auth.HashToken("read-secret"),
			Scopes:   []string{"read"},
		}}},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	store, _ := storage.New(t.TempDir())
	meta, _ := loadMeta(t.TempDir())
	ts := httptest.NewServer(newHandler(cfg, store, meta, logx.New()))
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/status", nil)
	req.Header.Set("Authorization", "Bearer read-secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status with read token = %d, want 200", resp.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodPut, ts.URL+"/upload?user=u&path=file.txt", strings.NewReader("x"))
	req.Header.Set("Authorization", "Bearer read-secret")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("upload with read token = %d, want 403", resp.StatusCode)
	}
}

func TestSharedCredentialTokenAllowsAllScopes(t *testing.T) {
	cfg := &config.Config{
		ServerURL:  "http://x",
		Credential: config.LiteralCredential("shared-secret"),
		Users:      map[string]config.User{"u": {Home: t.TempDir() + "/"}},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	store, _ := storage.New(t.TempDir())
	meta, _ := loadMeta(t.TempDir())
	ts := httptest.NewServer(newHandler(cfg, store, meta, logx.New()))
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodPut, ts.URL+"/upload?user=u&path=file.txt", strings.NewReader("x"))
	req.Header.Set("Authorization", "Bearer shared-secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("upload with shared token = %d, want 204", resp.StatusCode)
	}
}
