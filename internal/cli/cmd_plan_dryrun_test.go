package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.tyss.io/cj3636/dman/internal/config"
)

func TestUploadDryRunPrintsPlanAndDoesNotRequireServer(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".bashrc"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg = &config.Config{ServerURL: "http://127.0.0.1:1", Users: map[string]config.User{"alice": {Home: home}}}
	defer func() { cfg = nil }()
	oldDryRun, oldVerbose, oldJSON := uploadDryRun, uploadVerbose, uploadJSON
	defer func() { uploadDryRun, uploadVerbose, uploadJSON = oldDryRun, oldVerbose, oldJSON }()
	uploadDryRun = true
	uploadVerbose = true
	uploadJSON = false

	buf := &bytes.Buffer{}
	uploadCmd.SetOut(buf)
	defer uploadCmd.SetOut(nil)
	if err := uploadCmd.RunE(uploadCmd, []string{"alice", ".bashrc"}); err != nil {
		t.Fatalf("upload dry-run failed: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "upload plan:") || !strings.Contains(out, "update\talice\t.bashrc\t5") {
		t.Fatalf("unexpected dry-run output: %q", out)
	}
}

func TestDownloadDryRunPrintsJSONPlanAndDoesNotWriteFile(t *testing.T) {
	home := t.TempDir()
	cfg = &config.Config{ServerURL: "http://127.0.0.1:1", Users: map[string]config.User{"alice": {Home: home}}}
	defer func() { cfg = nil }()
	oldDryRun, oldVerbose, oldJSON := downloadDryRun, downloadVerbose, downloadJSON
	defer func() { downloadDryRun, downloadVerbose, downloadJSON = oldDryRun, oldVerbose, oldJSON }()
	downloadDryRun = true
	downloadVerbose = false
	downloadJSON = true

	buf := &bytes.Buffer{}
	downloadCmd.SetOut(buf)
	defer downloadCmd.SetOut(nil)
	if err := downloadCmd.RunE(downloadCmd, []string{"alice", ".profile"}); err != nil {
		t.Fatalf("download dry-run failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".profile")); !os.IsNotExist(err) {
		t.Fatalf("dry-run created file, stat err=%v", err)
	}
	out := buf.String()
	if !strings.Contains(out, `"operation": "download"`) || !strings.Contains(out, `"path": ".profile"`) {
		t.Fatalf("unexpected json plan: %q", out)
	}
}
