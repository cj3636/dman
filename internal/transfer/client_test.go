package transfer

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientEscapesUploadAndDownloadQueryPaths(t *testing.T) {
	paths := []string{
		".oh-my-zsh/themes/wezm+.zsh-theme",
		"dir/name with spaces.txt",
		"dir/100% done.txt",
		"dir/hash#fragment.txt",
		"dir/amp&equals=.txt",
		"dir/brackets[1].txt",
		"dir/semi;quote'.txt",
		"dir/unicode-\u2603.txt",
	}

	for _, wantPath := range paths {
		t.Run(wantPath, func(t *testing.T) {
			var uploadSeen, downloadSeen bool
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.URL.Query().Get("user"); got != "u" {
					t.Fatalf("user = %q, want u", got)
				}
				if got := r.URL.Query().Get("path"); got != wantPath {
					t.Fatalf("path = %q, want %q; raw query was %q", got, wantPath, r.URL.RawQuery)
				}

				switch r.URL.Path {
				case "/upload":
					uploadSeen = true
					if r.Method != http.MethodPut {
						t.Fatalf("upload method = %s, want PUT", r.Method)
					}
					if _, err := io.Copy(io.Discard, r.Body); err != nil {
						t.Fatal(err)
					}
					w.WriteHeader(http.StatusNoContent)
				case "/download":
					downloadSeen = true
					if r.Method != http.MethodGet {
						t.Fatalf("download method = %s, want GET", r.Method)
					}
					_, _ = w.Write([]byte("ok"))
				default:
					t.Fatalf("unexpected path %q", r.URL.Path)
				}
			}))
			defer ts.Close()

			client := New(ts.URL, "")
			if err := client.UploadFile(context.Background(), "u", wantPath, http.NoBody); err != nil {
				t.Fatalf("upload failed: %v", err)
			}
			rc, err := client.DownloadFile(context.Background(), "u", wantPath)
			if err != nil {
				t.Fatalf("download failed: %v", err)
			}
			_ = rc.Close()
			if !uploadSeen || !downloadSeen {
				t.Fatalf("uploadSeen=%t downloadSeen=%t", uploadSeen, downloadSeen)
			}
		})
	}
}

func TestClientIncludesServerErrorBody(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "publish: MariaDB/MySQL packet size error (1153): packet exceeded max_allowed_packet", http.StatusInternalServerError)
	}))
	defer ts.Close()

	client := New(ts.URL, "")
	err := client.BulkPublish(context.Background(), http.NoBody, "")
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "HTTP 500") || !strings.Contains(msg, "max_allowed_packet") {
		t.Fatalf("unexpected error: %s", msg)
	}
}
