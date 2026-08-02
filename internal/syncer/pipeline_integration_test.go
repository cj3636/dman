package syncer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.tyss.io/cj3636/dman/internal/atomicfs"
	"git.tyss.io/cj3636/dman/internal/config"
	"git.tyss.io/cj3636/dman/internal/plan"
	serverapi "git.tyss.io/cj3636/dman/internal/server"
	"git.tyss.io/cj3636/dman/internal/storage"
	"git.tyss.io/cj3636/dman/internal/transfer"
)

const integrationToken = "integration-secret"

type pipelineHarness struct {
	t          *testing.T
	base       string
	home       string
	data       string
	cfg        *config.Config
	store      *storage.Store
	httpServer *httptest.Server
	engine     *Engine
}

func TestHTTPPipelineEmptyInitialPublishAndInstall(t *testing.T) {
	h := newPipelineHarness(t, nil)

	publishPlan := mustPlan(t, h.engine, plan.Publish, false)
	if len(publishPlan.Actions) != 0 {
		t.Fatalf("empty publish actions = %#v", publishPlan.Actions)
	}
	publishResult := mustExecute(t, h.engine, publishPlan, false)
	assertResultMatchesPlan(t, publishResult, publishPlan)

	missingHome := filepath.Join(h.base, "new-machine-home")
	installer := h.engineForHome(t, missingHome, integrationToken)
	installPlan := mustPlan(t, installer, plan.Install, false)
	if len(installPlan.Actions) != 0 {
		t.Fatalf("empty install actions = %#v", installPlan.Actions)
	}
	installResult := mustExecute(t, installer, installPlan, false)
	assertResultMatchesPlan(t, installResult, installPlan)
	if _, err := os.Stat(missingHome); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("empty install created a home: %v", err)
	}
	assertNoTransactionArtifacts(t, h.base)
}

func TestHTTPPipelinePublishInstallLifecycleAndExactPlan(t *testing.T) {
	h := newPipelineHarness(t, nil)
	writeHomeFile(t, h.home, "config/app.conf", "version one")
	writeHomeFile(t, h.home, "shell/rc", "initial rc")

	// Planning is the dry run: it must not mutate remote state. Execution then
	// consumes this exact plan, even if a new tracked file appears afterward.
	initial := mustPlan(t, h.engine, plan.Publish, false)
	assertActionKinds(t, initial, map[string]plan.ActionKind{
		"config/app.conf": plan.Create,
		"shell/rc":        plan.Create,
	})
	assertRemoteMissing(t, h, "config/app.conf")
	writeHomeFile(t, h.home, "created-after-plan", "not in reviewed plan")
	assertRemoteMissing(t, h, "created-after-plan")
	result := mustExecute(t, h.engine, initial, false)
	assertResultMatchesPlan(t, result, initial)
	assertRemoteContents(t, h, "config/app.conf", "version one")
	assertRemoteContents(t, h, "shell/rc", "initial rc")
	assertRemoteMissing(t, h, "created-after-plan")

	second := mustPlan(t, h.engine, plan.Publish, false)
	assertKind(t, second, "created-after-plan", plan.Create)
	mustExecute(t, h.engine, second, false)
	assertRemoteContents(t, h, "created-after-plan", "not in reviewed plan")

	writeHomeFile(t, h.home, "config/app.conf", "version two")
	changed := mustPlan(t, h.engine, plan.Publish, false)
	assertKind(t, changed, "config/app.conf", plan.Update)
	mustExecute(t, h.engine, changed, false)
	assertRemoteContents(t, h, "config/app.conf", "version two")

	// A local deletion is preserved remotely unless prune is explicitly set.
	if err := os.Remove(filepath.Join(h.home, "created-after-plan")); err != nil {
		t.Fatal(err)
	}
	withoutPrune := mustPlan(t, h.engine, plan.Publish, false)
	assertKind(t, withoutPrune, "created-after-plan", plan.Preserve)
	mustExecute(t, h.engine, withoutPrune, false)
	assertRemoteContents(t, h, "created-after-plan", "not in reviewed plan")

	withPrune := mustPlan(t, h.engine, plan.Publish, true)
	assertKind(t, withPrune, "created-after-plan", plan.Delete)
	mustExecute(t, h.engine, withPrune, false)
	assertRemoteMissing(t, h, "created-after-plan")

	// Install into a home that does not yet exist, including its parent tree.
	destinationHome := filepath.Join(h.base, "destination", "home")
	installer := h.engineForHome(t, destinationHome, integrationToken)
	initialInstall := mustPlan(t, installer, plan.Install, false)
	assertActionKinds(t, initialInstall, map[string]plan.ActionKind{
		"config/app.conf": plan.Create,
		"shell/rc":        plan.Create,
	})
	mustExecute(t, installer, initialInstall, false)
	assertHomeContents(t, destinationHome, "config/app.conf", "version two")
	assertHomeContents(t, destinationHome, "shell/rc", "initial rc")

	writeHomeFile(t, h.home, "config/app.conf", "version three")
	remoteUpdate := mustPlan(t, h.engine, plan.Publish, false)
	mustExecute(t, h.engine, remoteUpdate, false)
	writeHomeFile(t, destinationHome, "local-only", "keep unless pruning")

	installWithoutPrune := mustPlan(t, installer, plan.Install, false)
	assertKind(t, installWithoutPrune, "config/app.conf", plan.Update)
	assertKind(t, installWithoutPrune, "local-only", plan.Preserve)
	mustExecute(t, installer, installWithoutPrune, false)
	assertHomeContents(t, destinationHome, "config/app.conf", "version three")
	assertHomeContents(t, destinationHome, "local-only", "keep unless pruning")

	installWithPrune := mustPlan(t, installer, plan.Install, true)
	assertKind(t, installWithPrune, "local-only", plan.Delete)
	mustExecute(t, installer, installWithPrune, false)
	if _, err := os.Stat(filepath.Join(destinationHome, "local-only")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pruned local file still exists: %v", err)
	}
	assertNoTransactionArtifacts(t, h.base)
}

func TestHTTPPipelineRejectsStaleLocalAndRemoteState(t *testing.T) {
	h := newPipelineHarness(t, nil)
	writeHomeFile(t, h.home, "file", "version one")
	initial := mustPlan(t, h.engine, plan.Publish, false)
	mustExecute(t, h.engine, initial, false)

	writeHomeFile(t, h.home, "file", "planned local version")
	staleRemotePlan := mustPlan(t, h.engine, plan.Publish, false)
	writeRemoteFile(t, h, "file", "concurrent remote version")
	if _, err := h.engine.Execute(context.Background(), staleRemotePlan, false); err == nil || !strings.Contains(err.Error(), "HTTP 409") {
		t.Fatalf("stale remote publish error = %v, want HTTP 409", err)
	}
	assertRemoteContents(t, h, "file", "concurrent remote version")

	staleLocalPlan := mustPlan(t, h.engine, plan.Publish, false)
	writeHomeFile(t, h.home, "file", "changed after planning")
	if _, err := h.engine.Execute(context.Background(), staleLocalPlan, false); !errors.Is(err, atomicfs.ErrPreconditionFailed) {
		t.Fatalf("stale local publish error = %v, want precondition failure", err)
	}
	assertRemoteContents(t, h, "file", "concurrent remote version")

	modePlan := mustPlan(t, h.engine, plan.Publish, false)
	localPath := filepath.Join(h.home, "file")
	if err := os.Chmod(localPath, 0o400); err != nil {
		t.Fatal(err)
	}
	if _, err := h.engine.Execute(context.Background(), modePlan, false); !errors.Is(err, atomicfs.ErrPreconditionFailed) {
		t.Fatalf("mode-changed local publish error = %v, want precondition failure", err)
	}
	assertRemoteContents(t, h, "file", "concurrent remote version")

	destinationHome := filepath.Join(h.base, "stale-install-home")
	installer := h.engineForHome(t, destinationHome, integrationToken)
	staleInstallPlan := mustPlan(t, installer, plan.Install, false)
	writeRemoteFile(t, h, "file", "remote changed after install plan")
	if _, err := installer.Execute(context.Background(), staleInstallPlan, false); err == nil || !strings.Contains(err.Error(), "HTTP 409") {
		t.Fatalf("stale remote install error = %v, want HTTP 409", err)
	}
	if _, err := os.Stat(filepath.Join(destinationHome, "file")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale install mutated destination: %v", err)
	}
	assertNoTransactionArtifacts(t, h.base)
}

func TestHTTPPipelineRejectsAuthenticationTraversalAndMalformedUploads(t *testing.T) {
	h := newPipelineHarness(t, nil)

	wrongTokenEngine := h.engineForHome(t, h.home, "wrong-secret")
	if _, err := wrongTokenEngine.Plan(context.Background(), plan.Publish, false); err == nil || !strings.Contains(err.Error(), "HTTP 401") {
		t.Fatalf("wrong-token inventory error = %v, want HTTP 401", err)
	}

	for _, endpoint := range []struct {
		path        string
		contentType string
		body        string
	}{
		{path: "/v1/inventory", contentType: "application/json", body: `{"scopes":[]}`},
		{path: "/v1/publish", contentType: transfer.ArchiveContentType, body: "not an archive"},
		{path: "/v1/install", contentType: "application/json", body: `{}`},
	} {
		request, err := http.NewRequest(http.MethodPost, h.httpServer.URL+endpoint.path, strings.NewReader(endpoint.body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", endpoint.contentType)
		response, err := h.httpServer.Client().Do(request)
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		if response.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s without credentials = HTTP %d, want 401", endpoint.path, response.StatusCode)
		}
	}

	valid, err := plan.Build(plan.Install, false, nil, []plan.Item{{
		User: "alice", Path: "safe", State: stateForBytes([]byte("safe"), 0o600),
	}})
	if err != nil {
		t.Fatal(err)
	}
	valid.Actions[0].Path = "../escape"
	traversalBody, err := json.Marshal(valid)
	if err != nil {
		t.Fatal(err)
	}
	response := authorizedRequest(t, h, "/v1/install", "application/json", traversalBody)
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("traversal install = HTTP %d, want 400", response.StatusCode)
	}
	_ = response.Body.Close()
	if _, err := os.Stat(filepath.Join(h.base, "escape")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("traversal request created outside file: %v", err)
	}

	response = authorizedRequest(t, h, "/v1/publish", transfer.ArchiveContentType, []byte("malformed tar"))
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("malformed publish = HTTP %d, want 400", response.StatusCode)
	}
	_ = response.Body.Close()

	writeHomeFile(t, h.home, "partial", "payload for truncated upload")
	operation := mustPlan(t, h.engine, plan.Publish, false)
	archive := writePublishArchive(t, h, operation)
	response = authorizedRequest(t, h, "/v1/publish", transfer.ArchiveContentType, archive[:len(archive)/2])
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("truncated publish = HTTP %d, want 400", response.StatusCode)
	}
	_ = response.Body.Close()
	assertRemoteMissing(t, h, "partial")
	assertNoTransactionArtifacts(t, h.base)
}

func TestHTTPPipelineRejectsArchiveHashMismatch(t *testing.T) {
	want := []byte("HASH-MISMATCH-PAYLOAD")
	replacement := []byte("hash-mismatch-payload")
	if len(want) != len(replacement) {
		t.Fatal("test replacement must preserve archive size")
	}
	var tampered bool
	h := newPipelineHarness(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/publish" {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("read publish body: %v", err)
				}
				changed := bytes.Replace(body, want, replacement, 1)
				tampered = !bytes.Equal(changed, body)
				r.Body = io.NopCloser(bytes.NewReader(changed))
				r.ContentLength = int64(len(changed))
			}
			next.ServeHTTP(w, r)
		})
	})
	writeHomeBytes(t, h.home, "hash-file", want)
	operation := mustPlan(t, h.engine, plan.Publish, false)
	if _, err := h.engine.Execute(context.Background(), operation, false); err == nil ||
		(!strings.Contains(err.Error(), "hash mismatch") && !strings.Contains(err.Error(), "content does not match")) {
		t.Fatalf("tampered publish error = %v, want integrity mismatch", err)
	}
	if !tampered {
		t.Fatal("test proxy did not find and corrupt the file payload")
	}
	assertRemoteMissing(t, h, "hash-file")
	assertNoTransactionArtifacts(t, h.base)
}

func TestHTTPPipelineInterruptedInstallLeavesDestinationUntouched(t *testing.T) {
	responseStarted := make(chan struct{})
	h := newPipelineHarness(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/install" {
				next.ServeHTTP(w, r)
				return
			}
			recorder := httptest.NewRecorder()
			next.ServeHTTP(recorder, r)
			for name, values := range recorder.Header() {
				for _, value := range values {
					w.Header().Add(name, value)
				}
			}
			w.WriteHeader(recorder.Code)
			body := recorder.Body.Bytes()
			cutoff := len(body) / 2
			if cutoff == 0 {
				cutoff = len(body)
			}
			_, _ = w.Write(body[:cutoff])
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			close(responseStarted)
			<-r.Context().Done()
		})
	})
	large := bytes.Repeat([]byte("interrupt-me-"), 32*1024)
	writeRemoteBytes(t, h, "large", large)

	destinationHome := filepath.Join(h.base, "interrupted-install-home")
	installer := h.engineForHome(t, destinationHome, integrationToken)
	operation := mustPlan(t, installer, plan.Install, false)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := installer.Execute(ctx, operation, false)
		done <- err
	}()

	select {
	case <-responseStarted:
		cancel()
	case <-time.After(10 * time.Second):
		cancel()
		t.Fatal("install response did not begin")
	}
	select {
	case err := <-done:
		if err == nil || (!errors.Is(err, context.Canceled) && !strings.Contains(err.Error(), "context canceled")) {
			t.Fatalf("interrupted install error = %v, want cancellation", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("interrupted install did not return")
	}
	if _, err := os.Stat(filepath.Join(destinationHome, "large")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("interrupted install changed destination: %v", err)
	}
	if _, err := os.Stat(destinationHome); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("interrupted install left a partial home tree: %v", err)
	}
	assertNoTransactionArtifacts(t, h.base)
}

func newPipelineHarness(t *testing.T, wrap func(http.Handler) http.Handler) *pipelineHarness {
	t.Helper()
	base := t.TempDir()
	home := filepath.Join(base, "source-home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(base, "server-data")
	store, err := storage.New(data)
	if err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(home, data, "http://127.0.0.1:1")
	handler, err := serverapi.NewHandler(cfg, store, integrationToken, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if wrap != nil {
		handler = wrap(handler)
	}
	httpServer := httptest.NewServer(handler)
	t.Cleanup(httpServer.Close)
	cfg.ServerURL = httpServer.URL
	engine, err := NewHTTP(cfg, integrationToken, httpServer.Client())
	if err != nil {
		t.Fatal(err)
	}
	return &pipelineHarness{
		t: t, base: base, home: home, data: data, cfg: cfg, store: store,
		httpServer: httpServer, engine: engine,
	}
}

func testConfig(home, data, serverURL string) *config.Config {
	return &config.Config{
		ServerURL:        serverURL,
		Listen:           "127.0.0.1:7099",
		DataDir:          data,
		Token:            integrationToken,
		Timeout:          config.Duration(10 * time.Second),
		MaxFileSize:      8 << 20,
		MaxOperationSize: 32 << 20,
		Users: map[string]config.User{
			"alice": {Home: home, Paths: []string{"**"}},
		},
	}
}

func (h *pipelineHarness) engineForHome(t *testing.T, home, token string) *Engine {
	t.Helper()
	cfg := testConfig(home, h.data, h.httpServer.URL)
	engine, err := NewHTTP(cfg, token, h.httpServer.Client())
	if err != nil {
		t.Fatal(err)
	}
	return engine
}

func mustPlan(t *testing.T, engine *Engine, direction plan.Direction, prune bool) plan.Plan {
	t.Helper()
	operation, err := engine.Plan(context.Background(), direction, prune)
	if err != nil {
		t.Fatalf("plan %s (prune=%v): %v", direction, prune, err)
	}
	if err := operation.Validate(); err != nil {
		t.Fatalf("generated plan is invalid: %v", err)
	}
	return operation
}

func mustExecute(t *testing.T, engine *Engine, operation plan.Plan, allowEmptyPrune bool) transfer.Result {
	t.Helper()
	result, err := engine.Execute(context.Background(), operation, allowEmptyPrune)
	if err != nil {
		t.Fatalf("execute %s plan %s: %v", operation.Direction, operation.ID, err)
	}
	return result
}

func assertResultMatchesPlan(t *testing.T, result transfer.Result, operation plan.Plan) {
	t.Helper()
	want := resultFor(operation)
	if result != want {
		t.Fatalf("result = %+v, want %+v", result, want)
	}
}

func assertActionKinds(t *testing.T, operation plan.Plan, want map[string]plan.ActionKind) {
	t.Helper()
	if len(operation.Actions) != len(want) {
		t.Fatalf("actions = %#v, want %d", operation.Actions, len(want))
	}
	for path, kind := range want {
		assertKind(t, operation, path, kind)
	}
}

func assertKind(t *testing.T, operation plan.Plan, path string, want plan.ActionKind) {
	t.Helper()
	for _, action := range operation.Actions {
		if action.Path == path {
			if action.Kind != want {
				t.Fatalf("action %q kind = %s, want %s", path, action.Kind, want)
			}
			return
		}
	}
	t.Fatalf("plan has no action for %q: %#v", path, operation.Actions)
}

func writeHomeFile(t *testing.T, home, rel, contents string) {
	t.Helper()
	writeHomeBytes(t, home, rel, []byte(contents))
}

func writeHomeBytes(t *testing.T, home, rel string, contents []byte) {
	t.Helper()
	target := filepath.Join(home, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, contents, 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertHomeContents(t *testing.T, home, rel, want string) {
	t.Helper()
	contents, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read home file %q: %v", rel, err)
	}
	if string(contents) != want {
		t.Fatalf("home file %q = %q, want %q", rel, contents, want)
	}
}

func writeRemoteFile(t *testing.T, h *pipelineHarness, rel, contents string) {
	t.Helper()
	writeRemoteBytes(t, h, rel, []byte(contents))
}

func writeRemoteBytes(t *testing.T, h *pipelineHarness, rel string, contents []byte) {
	t.Helper()
	target, err := h.store.Path("alice", rel)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, contents, 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertRemoteContents(t *testing.T, h *pipelineHarness, rel, want string) {
	t.Helper()
	target, err := h.store.Path("alice", rel)
	if err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read remote file %q: %v", rel, err)
	}
	if string(contents) != want {
		t.Fatalf("remote file %q = %q, want %q", rel, contents, want)
	}
}

func assertRemoteMissing(t *testing.T, h *pipelineHarness, rel string) {
	t.Helper()
	target, err := h.store.Path("alice", rel)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("remote file %q exists or cannot be inspected: %v", rel, err)
	}
}

func stateForBytes(contents []byte, mode uint32) plan.FileState {
	digest := sha256.Sum256(contents)
	return plan.FileState{
		Size:   int64(len(contents)),
		SHA256: hex.EncodeToString(digest[:]),
		Mode:   mode,
	}
}

func authorizedRequest(t *testing.T, h *pipelineHarness, path, contentType string, body []byte) *http.Response {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, h.httpServer.URL+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+integrationToken)
	request.Header.Set("Content-Type", contentType)
	response, err := h.httpServer.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func writePublishArchive(t *testing.T, h *pipelineHarness, operation plan.Plan) []byte {
	t.Helper()
	var archive bytes.Buffer
	err := transfer.WriteArchive(context.Background(), &archive, operation, h.cfg.MaxOperationSize,
		func(action plan.Action) (io.ReadCloser, error) {
			return os.Open(filepath.Join(h.home, filepath.FromSlash(action.Path)))
		})
	if err != nil {
		t.Fatal(err)
	}
	return archive.Bytes()
}

func assertNoTransactionArtifacts(t *testing.T, root string) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if strings.HasPrefix(entry.Name(), ".dman-stage-") ||
			strings.HasPrefix(entry.Name(), ".dman-backup-") ||
			strings.HasPrefix(entry.Name(), ".dman-install-") ||
			strings.HasPrefix(entry.Name(), ".dman-publish-") {
			return errors.New("transaction artifact remains: " + path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
