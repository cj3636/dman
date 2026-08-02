// Package server exposes the minimal authenticated API used by publish and
// install. The server never recomputes a submitted operation plan.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"git.tyss.io/cj3636/dman/internal/atomicfs"
	"git.tyss.io/cj3636/dman/internal/auth"
	"git.tyss.io/cj3636/dman/internal/buildinfo"
	"git.tyss.io/cj3636/dman/internal/config"
	"git.tyss.io/cj3636/dman/internal/pathutil"
	"git.tyss.io/cj3636/dman/internal/plan"
	"git.tyss.io/cj3636/dman/internal/storage"
	"git.tyss.io/cj3636/dman/internal/transfer"
)

const (
	maxJSONBody          = 8 << 20
	installArchivePrefix = ".dman-install-"
)

type API struct {
	cfg     *config.Config
	store   *storage.Store
	logger  *slog.Logger
	users   map[string]config.User
	storeMu sync.RWMutex
}

func NewHandler(cfg *config.Config, store *storage.Store, token string, logger *slog.Logger) (http.Handler, error) {
	if cfg == nil || store == nil {
		return nil, errors.New("server requires config and storage")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if err := auth.ValidateBearerToken(token); err != nil {
		return nil, fmt.Errorf("server requires a valid resolved token: %w", err)
	}
	if filepath.Clean(cfg.DataDir) != store.Root() {
		return nil, fmt.Errorf("configured data_dir %q does not match storage root %q", cfg.DataDir, store.Root())
	}
	if err := cleanupInstallArchives(cfg.DataDir); err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	api := &API{cfg: cfg, store: store, logger: logger, users: cfg.Users}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", api.health)
	mux.Handle("POST /v1/inventory", auth.Bearer(token, http.HandlerFunc(api.inventory)))
	mux.Handle("POST /v1/publish", auth.Bearer(token, http.HandlerFunc(api.publish)))
	mux.Handle("POST /v1/install", auth.Bearer(token, http.HandlerFunc(api.install)))
	return requestLog(logger, mux), nil
}

func NewHTTPServer(cfg *config.Config, handler http.Handler) *http.Server {
	timeout := cfg.Timeout.Duration()
	return &http.Server{
		Addr:              cfg.Listen,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       timeout,
		WriteTimeout:      timeout,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
}

func (api *API) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"version": buildinfo.Version,
		"commit":  buildinfo.Commit,
	})
}

func (api *API) inventory(w http.ResponseWriter, r *http.Request) {
	if !requireMediaType(w, r, "application/json") {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBody)
	var request transfer.InventoryRequest
	if err := decodeJSON(r.Body, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid inventory request: "+err.Error())
		return
	}
	scopes, err := api.validateScopes(request.Scopes)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	api.storeMu.RLock()
	items, err := api.store.Inventory(r.Context(), scopes)
	api.storeMu.RUnlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "inventory failed: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, transfer.InventoryResponse{Items: items})
}

func (api *API) publish(w http.ResponseWriter, r *http.Request) {
	if !requireMediaType(w, r, transfer.ArchiveContentType) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, api.cfg.MaxOperationSize)
	var batch *atomicfs.Batch
	var operation plan.Plan
	decoded, err := transfer.ReadArchive(r.Context(), r.Body, api.cfg.MaxOperationSize,
		func(candidate plan.Plan) error {
			if candidate.Direction != plan.Publish {
				return errors.New("publish endpoint requires a publish plan")
			}
			if err := api.validatePlan(candidate); err != nil {
				return err
			}
			operation = candidate
			batch = atomicfs.NewBatch()
			for _, action := range candidate.Actions {
				target, err := api.store.Path(action.User, action.Path)
				if err != nil {
					return err
				}
				switch action.Kind {
				case plan.Delete:
					if err := batch.Delete(target, action.Remote); err != nil {
						return err
					}
				case plan.Unchanged, plan.Preserve:
					if err := batch.Guard(target, action.Remote); err != nil {
						return err
					}
				}
			}
			return nil
		},
		func(_ int, action plan.Action, content io.Reader) error {
			target, err := api.store.Path(action.User, action.Path)
			if err != nil {
				return err
			}
			if action.Local == nil {
				return errors.New("publish transfer action has no local source state")
			}
			return batch.Write(r.Context(), target, action.Remote, *action.Local, content)
		})
	if err != nil {
		if batch != nil {
			err = errors.Join(err, batch.Close())
		}
		writeError(w, http.StatusBadRequest, "invalid publish archive: "+err.Error())
		return
	}
	if decoded.ID != operation.ID || batch == nil {
		invalidErr := errors.New("publish archive did not contain one valid plan")
		if batch != nil {
			invalidErr = errors.Join(invalidErr, batch.Close())
		}
		writeError(w, http.StatusBadRequest, invalidErr.Error())
		return
	}
	api.storeMu.Lock()
	err = batch.Commit(r.Context())
	api.storeMu.Unlock()
	if err != nil {
		err = errors.Join(err, batch.Close())
		status := http.StatusInternalServerError
		if errors.Is(err, atomicfs.ErrPreconditionFailed) {
			status = http.StatusConflict
		}
		writeError(w, status, "publish plan was not applied: "+err.Error())
		return
	}
	cleanupErr := batch.CleanupError()
	closeErr := batch.Close()
	if cleanupErr != nil || closeErr != nil {
		api.logger.Warn("publish committed with transaction artifact cleanup warning",
			"plan_id", operation.ID,
			"initial_error", cleanupErr,
			"retry_error", closeErr)
	}
	writeJSON(w, http.StatusOK, resultFor(operation))
}

func (api *API) install(w http.ResponseWriter, r *http.Request) {
	if !requireMediaType(w, r, "application/json") {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBody)
	var operation plan.Plan
	if err := decodeJSON(r.Body, &operation); err != nil {
		writeError(w, http.StatusBadRequest, "invalid install plan: "+err.Error())
		return
	}
	if operation.Direction != plan.Install {
		writeError(w, http.StatusBadRequest, "install endpoint requires an install plan")
		return
	}
	if err := api.validatePlan(operation); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	temporary, err := os.CreateTemp(api.cfg.DataDir, installArchivePrefix+"*.tar")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "create install archive: "+err.Error())
		return
	}
	temporaryName := temporary.Name()
	defer func() {
		if err := atomicfs.RemoveTemporaryFile(temporaryName); err != nil {
			api.logger.Warn("remove install snapshot", "path", temporaryName, "error", err)
		}
	}()

	api.storeMu.RLock()
	err = api.verifyRemote(r.Context(), operation)
	if err == nil {
		err = transfer.WriteArchive(r.Context(), temporary, operation, api.cfg.MaxOperationSize,
			func(action plan.Action) (io.ReadCloser, error) {
				if action.Remote == nil {
					return nil, errors.New("install transfer action has no remote source state")
				}
				return api.store.Open(r.Context(), action.User, action.Path, *action.Remote)
			})
	}
	if err == nil {
		// The archive verifies content bytes; this second complete-state check
		// also catches mode and guard changes made while the snapshot was built.
		err = api.verifyRemote(r.Context(), operation)
	}
	api.storeMu.RUnlock()
	if err != nil {
		err = errors.Join(err, temporary.Close())
		status := http.StatusInternalServerError
		if errors.Is(err, atomicfs.ErrPreconditionFailed) {
			status = http.StatusConflict
		}
		writeError(w, status, "install plan could not be fulfilled: "+err.Error())
		return
	}
	if err := temporary.Sync(); err != nil {
		err = errors.Join(err, temporary.Close())
		writeError(w, http.StatusInternalServerError, "sync install archive: "+err.Error())
		return
	}
	info, err := temporary.Stat()
	if err != nil {
		err = errors.Join(err, temporary.Close())
		writeError(w, http.StatusInternalServerError, "inspect install archive: "+err.Error())
		return
	}
	if _, err := temporary.Seek(0, io.SeekStart); err != nil {
		err = errors.Join(err, temporary.Close())
		writeError(w, http.StatusInternalServerError, "rewind install archive: "+err.Error())
		return
	}
	defer func() {
		if err := temporary.Close(); err != nil {
			api.logger.Warn("close install snapshot", "path", temporaryName, "error", err)
		}
	}()
	w.Header().Set("Content-Type", transfer.ArchiveContentType)
	w.Header().Set("X-Dman-Plan-ID", operation.ID)
	w.Header().Set("Content-Length", fmt.Sprintf("%d", info.Size()))
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, temporary); err != nil {
		api.logger.Error("write install archive", "plan_id", operation.ID, "error", err)
	}
}

func (api *API) validateScopes(request []transfer.Scope) ([]storage.Scope, error) {
	if len(request) == 0 {
		return nil, errors.New("at least one inventory scope is required")
	}
	if len(request) > len(api.users) {
		return nil, errors.New("inventory contains more users than configured")
	}
	seen := make(map[string]struct{}, len(request))
	scopes := make([]storage.Scope, 0, len(request))
	for _, scope := range request {
		configured, ok := api.users[scope.User]
		if !ok {
			return nil, fmt.Errorf("user %q is not configured on the server", scope.User)
		}
		if _, exists := seen[scope.User]; exists {
			return nil, fmt.Errorf("duplicate inventory scope for user %q", scope.User)
		}
		seen[scope.User] = struct{}{}
		if !samePatterns(configured.Paths, scope.Paths) {
			return nil, fmt.Errorf("tracked paths for user %q do not match the server configuration", scope.User)
		}
		scopes = append(scopes, storage.Scope{User: scope.User, Paths: append([]string(nil), scope.Paths...)})
	}
	sort.Slice(scopes, func(i, j int) bool { return scopes[i].User < scopes[j].User })
	return scopes, nil
}

func (api *API) validatePlan(operation plan.Plan) error {
	if err := operation.Validate(); err != nil {
		return fmt.Errorf("invalid operation plan: %w", err)
	}
	for _, action := range operation.Actions {
		user, ok := api.users[action.User]
		if !ok {
			return fmt.Errorf("plan user %q is not configured", action.User)
		}
		matched, err := pathutil.MatchTracked(action.Path, user.Paths)
		if err != nil {
			return err
		}
		if !matched {
			return fmt.Errorf("plan path %s:%s is outside the configured tracked paths", action.User, action.Path)
		}
		if source, ok := operation.SourceState(action); ok && source.Size > api.cfg.MaxFileSize {
			return fmt.Errorf("plan file %s:%s size %d exceeds max_file_size %d", action.User, action.Path, source.Size, api.cfg.MaxFileSize)
		}
	}
	archiveSize, err := transfer.ArchiveSize(operation)
	if err != nil {
		return fmt.Errorf("calculate plan archive size: %w", err)
	}
	if archiveSize > api.cfg.MaxOperationSize {
		return fmt.Errorf("plan encoded archive size %d exceeds max_operation_size %d", archiveSize, api.cfg.MaxOperationSize)
	}
	return nil
}

func (api *API) verifyRemote(ctx context.Context, operation plan.Plan) error {
	for _, action := range operation.Actions {
		target, err := api.store.Path(action.User, action.Path)
		if err != nil {
			return err
		}
		if err := atomicfs.Verify(ctx, target, action.Remote); err != nil {
			return fmt.Errorf("remote precondition for %s:%s: %w", action.User, action.Path, err)
		}
	}
	return nil
}

func resultFor(operation plan.Plan) transfer.Result {
	summary := operation.Summary()
	return transfer.Result{
		PlanID:    operation.ID,
		Created:   summary.Creates,
		Updated:   summary.Updates,
		Deleted:   summary.Deletes,
		Unchanged: summary.Unchanged,
		Preserved: summary.Preserved,
		Bytes:     summary.TransferBytes,
	}
}

func samePatterns(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	left := append([]string(nil), a...)
	right := append([]string(nil), b...)
	sort.Strings(left)
	sort.Strings(right)
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func cleanupInstallArchives(dataDir string) error {
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		return fmt.Errorf("inspect server snapshot directory: %w", err)
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), installArchivePrefix) {
			continue
		}
		artifact := filepath.Join(dataDir, entry.Name())
		if err := atomicfs.RemoveTemporaryFile(artifact); err != nil {
			return fmt.Errorf("clean incomplete server snapshot: %w", err)
		}
	}
	return nil
}

func requireMediaType(w http.ResponseWriter, r *http.Request, expected string) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != expected {
		writeError(w, http.StatusUnsupportedMediaType, "Content-Type must be "+expected)
		return false
	}
	return true
}

func decodeJSON(reader io.Reader, output any) error {
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(output); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		slog.Error("write JSON response", "error", err)
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func requestLog(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		next.ServeHTTP(w, r)
		logger.Info("request", "method", r.Method, "path", r.URL.Path, "duration", time.Since(started))
	})
}
