package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.tyss.io/cj3636/dman/internal/config"
	serverapi "git.tyss.io/cj3636/dman/internal/server"
	"git.tyss.io/cj3636/dman/internal/storage"
)

func TestExecuteDryRunAndApplyUseSamePlan(t *testing.T) {
	const token = "cli-integration-secret"
	base := t.TempDir()
	sourceHome := filepath.Join(base, "source-home")
	sourcePath := filepath.Join(sourceHome, "sync", "settings.txt")
	if err := os.MkdirAll(filepath.Dir(sourcePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sourcePath, []byte("authoritative settings"), 0o600); err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(base, "server-data")
	store, err := storage.New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	serverConfig := &config.Config{
		ServerURL:        "http://127.0.0.1:1",
		Listen:           "127.0.0.1:7099",
		DataDir:          dataDir,
		Token:            token,
		Timeout:          config.Duration(10 * time.Second),
		MaxFileSize:      8 << 20,
		MaxOperationSize: 32 << 20,
		Users: map[string]config.User{
			"alice": {Home: sourceHome, Paths: []string{"sync/**"}},
		},
	}
	handler, err := serverapi.NewHandler(serverConfig, store, token, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(handler)
	t.Cleanup(httpServer.Close)

	t.Setenv("DMAN_CLI_INTEGRATION_TOKEN", token)
	publishConfig := filepath.Join(base, "publish.yaml")
	writeStrictCLIConfig(t, publishConfig, httpServer.URL, dataDir, sourceHome, "env:DMAN_CLI_INTEGRATION_TOKEN")

	publishDryOutput := executeCLI(t, publishConfig, "publish", "--dry-run", "--verbose")
	if !strings.Contains(publishDryOutput, "Dry run: no changes applied.") ||
		!strings.Contains(publishDryOutput, "create\talice:sync/settings.txt") {
		t.Fatalf("unexpected publish dry-run output:\n%s", publishDryOutput)
	}
	publishPlanID := outputPlanID(t, publishDryOutput)
	remotePath, err := store.Path("alice", "sync/settings.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(remotePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("publish dry run mutated remote state: %v", err)
	}

	publishApplyOutput := executeCLI(t, publishConfig, "publish", "--yes", "--verbose")
	if got := outputPlanID(t, publishApplyOutput); got != publishPlanID {
		t.Fatalf("publish apply plan ID = %s, dry-run plan ID = %s\ndry:\n%s\napply:\n%s",
			got, publishPlanID, publishDryOutput, publishApplyOutput)
	}
	if !strings.Contains(publishApplyOutput, "Applied plan "+publishPlanID) {
		t.Fatalf("publish output does not report applied reviewed plan:\n%s", publishApplyOutput)
	}
	assertFileContents(t, remotePath, "authoritative settings")

	destinationHome := filepath.Join(base, "missing-destination-home")
	installConfig := filepath.Join(base, "install.yaml")
	writeStrictCLIConfig(t, installConfig, httpServer.URL, dataDir, destinationHome, token)

	installDryOutput := executeCLI(t, installConfig, "install", "--dry-run", "--verbose")
	if !strings.Contains(installDryOutput, "Dry run: no changes applied.") ||
		!strings.Contains(installDryOutput, "create\talice:sync/settings.txt") {
		t.Fatalf("unexpected install dry-run output:\n%s", installDryOutput)
	}
	installPlanID := outputPlanID(t, installDryOutput)
	if _, err := os.Stat(destinationHome); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("install dry run created missing home: %v", err)
	}

	installApplyOutput := executeCLI(t, installConfig, "install", "--yes", "--verbose")
	if got := outputPlanID(t, installApplyOutput); got != installPlanID {
		t.Fatalf("install apply plan ID = %s, dry-run plan ID = %s\ndry:\n%s\napply:\n%s",
			got, installPlanID, installDryOutput, installApplyOutput)
	}
	if !strings.Contains(installApplyOutput, "Applied plan "+installPlanID) {
		t.Fatalf("install output does not report applied reviewed plan:\n%s", installApplyOutput)
	}
	assertFileContents(t, filepath.Join(destinationHome, "sync", "settings.txt"), "authoritative settings")
}

func writeStrictCLIConfig(t *testing.T, path, serverURL, dataDir, home, token string) {
	t.Helper()
	quote := func(value string) string { return strconv.Quote(filepath.ToSlash(value)) }
	document := fmt.Sprintf(`server_url: %s
listen: "127.0.0.1:7099"
data_dir: %s
token: %s
timeout: "10s"
max_file_size: 8388608
max_operation_size: 33554432
users:
  alice:
    home: %s
    paths:
      - "sync/**"
`, quote(serverURL), quote(dataDir), quote(token), quote(home))
	if err := os.WriteFile(path, []byte(document), 0o600); err != nil {
		t.Fatal(err)
	}
}

func executeCLI(t *testing.T, configPath string, args ...string) string {
	t.Helper()
	commandArgs := append([]string{"--config", configPath}, args...)
	var output, errorOutput bytes.Buffer
	if err := Execute(context.Background(), commandArgs, strings.NewReader(""), &output, &errorOutput); err != nil {
		t.Fatalf("Execute(%q): %v\nstdout:\n%s\nstderr:\n%s", commandArgs, err, output.String(), errorOutput.String())
	}
	if errorOutput.Len() != 0 {
		t.Fatalf("Execute(%q) wrote unexpected stderr:\n%s", commandArgs, errorOutput.String())
	}
	return output.String()
}

func outputPlanID(t *testing.T, output string) string {
	t.Helper()
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "Plan" {
			if len(fields[1]) != 64 {
				t.Fatalf("malformed plan ID in output: %q", line)
			}
			return fields[1]
		}
	}
	t.Fatalf("output contains no plan ID:\n%s", output)
	return ""
}

func assertFileContents(t *testing.T, path, want string) {
	t.Helper()
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if string(contents) != want {
		t.Fatalf("%s = %q, want %q", path, contents, want)
	}
}
