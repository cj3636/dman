package server

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"git.tyss.io/cj3636/dman/internal/config"
	"git.tyss.io/cj3636/dman/internal/logx"
	"git.tyss.io/cj3636/dman/internal/storage"
	"git.tyss.io/cj3636/dman/internal/transfer"
	"git.tyss.io/cj3636/dman/pkg/model"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPublishAndInstallEndpoints(t *testing.T) {
	cfg := &config.Config{Credential: config.LiteralCredential("tok"), Users: map[string]config.User{"u": {Home: t.TempDir() + "/", Track: []config.TrackEntry{{Path: "file.txt"}}}}}
	store, _ := storage.New(t.TempDir())
	meta, _ := loadMeta(t.TempDir())
	logger := logx.New()
	h := newHandler(cfg, store, meta, logger)
	ts := httptest.NewServer(h)
	defer ts.Close()

	// Build tar with one file user u/file.txt
	var tarBuf bytes.Buffer
	tw := tar.NewWriter(&tarBuf)
	{ // single file entry
		data := []byte("hello world")
		hdr := &tar.Header{Name: "u/file.txt", Mode: 0o644, Size: int64(len(data))}
		if err := tw.WriteHeader(hdr); err != nil {
			fatalIf(t, err)
		}
		if _, err := tw.Write(data); err != nil {
			fatalIf(t, err)
		}
	}
	tw.Close()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/publish", bytes.NewReader(tarBuf.Bytes()))
	req.Header.Set("Authorization", "Bearer tok")
	req.Header.Set("Content-Type", "application/x-tar")
	resp, err := http.DefaultClient.Do(req)
	fatalIf(t, err)
	if resp.StatusCode != 200 {
		t.Fatalf("publish status %d", resp.StatusCode)
	}
	resp.Body.Close()

	// Now request install with empty inventory (should get the file)
	comp := model.CompareRequest{Users: []string{"u"}, Inventory: []model.InventoryItem{}}
	b, _ := json.Marshal(comp)
	instReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/install", bytes.NewReader(b))
	instReq.Header.Set("Authorization", "Bearer tok")
	instReq.Header.Set("Content-Type", "application/json")
	instResp, err := http.DefaultClient.Do(instReq)
	fatalIf(t, err)
	if instResp.StatusCode != 200 {
		t.Fatalf("install status %d", instResp.StatusCode)
	}
	// parse tar
	tr := tar.NewReader(instResp.Body)
	entries := 0
	for {
		_, err := tr.Next()
		if err == io.EOF {
			break
		}
		fatalIf(t, err)
		entries++
	}
	instResp.Body.Close()
	if entries != 1 {
		t.Fatalf("expected 1 entry got %d", entries)
	}
}

func TestUploadComparePreservesSpecialPathCharacters(t *testing.T) {
	cfg := &config.Config{Credential: config.LiteralCredential("tok"), Users: map[string]config.User{"u": {Home: t.TempDir() + "/"}}}
	store, _ := storage.New(t.TempDir())
	meta, _ := loadMeta(t.TempDir())
	logger := logx.New()
	h := newHandler(cfg, store, meta, logger)
	ts := httptest.NewServer(h)
	defer ts.Close()

	path := ".oh-my-zsh/themes/wezm+.zsh-theme"
	data := []byte("theme contents")
	client := transfer.New(ts.URL, "tok")
	if err := client.UploadFile(context.Background(), "u", path, bytes.NewReader(data)); err != nil {
		t.Fatalf("upload failed: %v", err)
	}

	files, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0] != "u/"+path {
		t.Fatalf("stored files = %#v, want %#v", files, []string{"u/" + path})
	}

	sum := sha256.Sum256(data)
	req := model.CompareRequest{
		Users: []string{"u"},
		Inventory: []model.InventoryItem{{
			User: "u",
			Path: path,
			Size: int64(len(data)),
			Hash: hex.EncodeToString(sum[:]),
		}},
	}
	changes, err := client.Compare(context.Background(), req, false)
	if err != nil {
		t.Fatalf("compare failed: %v", err)
	}
	if len(changes) != 0 {
		t.Fatalf("changes = %#v, want none", changes)
	}
}

func fatalIf(t *testing.T, err error) {
	if err != nil {
		t.Fatal(err)
	}
}
