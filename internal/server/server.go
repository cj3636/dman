package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"git.tyss.io/cj3636/dman/internal/auth"
	"git.tyss.io/cj3636/dman/internal/buildinfo"
	"git.tyss.io/cj3636/dman/internal/config"
	"git.tyss.io/cj3636/dman/internal/logx"
	"git.tyss.io/cj3636/dman/internal/storage"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

func New(addr string, cfg *config.Config, logger *logx.Logger) (*http.Server, error) {
	if cfg.Credential != "" && !cfg.HasRuntimeAuthToken() {
		if err := cfg.ResolveAuthToken(""); err != nil {
			return nil, err
		}
	}
	store, err := storage.NewBackend(cfg, "data")
	if err != nil {
		return nil, fmt.Errorf("%s", storage.DescribeError(err))
	}
	meta, err := loadMeta("data")
	if err != nil {
		return nil, err
	}
	if logger == nil {
		logger = logx.New()
	}
	h := newHandler(cfg, store, meta, logger)
	return &http.Server{Addr: addr, Handler: h}, nil
}

func newHandler(cfg *config.Config, store storage.Backend, meta *Meta, logger *logx.Logger) http.Handler {
	cmp := diffComparator()
	r := chi.NewRouter()
	r.Use(middleware.RequestID, middleware.RealIP, middleware.Recoverer, requestLogger(logger))
	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		resp := map[string]any{"ok": true, "version": buildinfo.Version, "build_time": buildinfo.BuildTime, "commit": buildinfo.Commit, "server_time": time.Now().UTC().Format(time.RFC3339)}
		_ = json.NewEncoder(w).Encode(resp)
	})
	readAuth := auth.Scoped(cfg, "read")
	publishAuth := auth.Scoped(cfg, "publish")
	installAuth := auth.Scoped(cfg, "install")
	deleteAuth := auth.Scoped(cfg, "delete")
	backupAuth := auth.Scoped(cfg, "backup")
	restoreAuth := auth.Scoped(cfg, "restore")

	r.Group(func(pr chi.Router) {
		pr.With(readAuth).Post("/compare", compareHandler(store, cmp, cfg, logger))
		pr.With(publishAuth).Post("/publish", publishHandler(store, meta, logger))
		pr.With(installAuth).Post("/install", installHandler(store, cmp, cfg, meta, logger))
		pr.With(deleteAuth).Post("/prune", pruneHandler(store, logger))
		pr.With(publishAuth).Put("/upload", uploadHandler(store, logger))
		pr.With(readAuth).Get("/download", downloadHandler(store, logger))

		pr.With(backupAuth).Get("/backups", listBackupsHandler(store, logger))
		pr.With(backupAuth).Get("/backups/{id}", getBackupHandler(store, logger))
		pr.With(backupAuth).Get("/backups/{id}/payload", downloadBackupPayloadHandler(store, logger))
		pr.With(backupAuth).Post("/backups", createBackupHandler(store, logger))
		pr.With(deleteAuth).Delete("/backups/{id}", deleteBackupHandler(store, logger))
		pr.With(restoreAuth).Post("/backups/{id}/restore", restoreBackupHandler(store, logger))

		pr.With(readAuth).Get("/status", func(w http.ResponseWriter, r *http.Request) {
			st, err := buildStatus(store, meta)
			if err != nil {
				logger.Error("status error", "err", err)
				http.Error(w, err.Error(), 500)
				return
			}
			_ = json.NewEncoder(w).Encode(st)
		})

		pr.With(readAuth).Post("/verify", verifyHandler(store, meta, logger))
	})
	return r
}

func requestLogger(l *logx.Logger) func(next http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			next.ServeHTTP(w, r)
			l.Info("request", "method", r.Method, "path", r.URL.Path, "dur_ms", time.Since(start).Milliseconds())
		})
	}
}

func diffComparator() Comparator { return newComparator() }
