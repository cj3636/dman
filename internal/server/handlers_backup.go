package server

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"git.tyss.io/cj3636/dman/internal/logx"
	"git.tyss.io/cj3636/dman/internal/storage"
	"git.tyss.io/cj3636/dman/pkg/model"
	"github.com/go-chi/chi/v5"
)

func listBackupsHandler(store storage.Backend, logger *logx.Logger) http.HandlerFunc {
	bs := storage.NewBackupStore(store)
	return func(w http.ResponseWriter, r *http.Request) {
		list, err := bs.ListBackups()
		if err != nil {
			logger.Error("failed to list backups", "err", err)
			http.Error(w, err.Error(), 500)
			return
		}
		if list == nil {
			list = []model.Backup{}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(model.BackupList{Backups: list})
	}
}

func getBackupHandler(store storage.Backend, logger *logx.Logger) http.HandlerFunc {
	bs := storage.NewBackupStore(store)
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		b, err := bs.GetBackup(id)
		if err != nil {
			logger.Error("failed to get backup", "id", id, "err", err)
			http.Error(w, "not found", 404)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(b)
	}
}

func createBackupHandler(store storage.Backend, logger *logx.Logger) http.HandlerFunc {
	bs := storage.NewBackupStore(store)
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Description string `json:"description"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)

		files, err := store.List()
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}

		b := &model.Backup{
			ID:             fmt.Sprintf("backup-%d", time.Now().Unix()),
			CreatedAt:      time.Now(),
			SourceOp:       "manual",
			ClientIdentity: "admin",
			StorageBackend: "unknown",
			Description:    req.Description,
			Manifest:       make([]model.BackupFile, 0),
		}

		pr, pw := io.Pipe()

		go func() {
			err := extractToTar(store, files, pw, b)
			pw.CloseWithError(err)
		}()

		if err := bs.SaveBackup(b, pr); err != nil {
			logger.Error("failed to save backup", "err", err)
			http.Error(w, err.Error(), 500)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(b)
	}
}

func deleteBackupHandler(store storage.Backend, logger *logx.Logger) http.HandlerFunc {
	bs := storage.NewBackupStore(store)
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		force := r.URL.Query().Get("force") == "1"

		var err error
		if force {
			err = bs.ForceDeleteBackup(id)
		} else {
			err = bs.DeleteBackup(id)
		}

		if err != nil {
			logger.Error("failed to delete backup", "id", id, "err", err)
			http.Error(w, err.Error(), 400)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func extractToTar(store storage.Backend, files []string, w io.Writer, b *model.Backup) error {
	tw := tar.NewWriter(w)
	defer tw.Close()

	for _, f := range files {
		user, rel := parseUserRel(f)
		if user == storage.BackupUser || user == "" {
			continue
		}

		rc, err := store.Open(user, rel)
		if err != nil {
			continue
		}

		// Create temporary file to get size and hash easily since Backend interface doesn't give Stat
		tmp, _ := os.CreateTemp("", "backup-*")
		hasher := sha256.New()
		mw := io.MultiWriter(tmp, hasher)
		size, copyErr := io.Copy(mw, rc)
		rc.Close()

		if copyErr != nil {
			tmp.Close()
			os.Remove(tmp.Name())
			continue
		}

		b.Manifest = append(b.Manifest, model.BackupFile{
			User: user,
			Path: rel,
			Hash: hex.EncodeToString(hasher.Sum(nil)),
			Size: size,
		})
		b.TotalBytes += size
		b.TotalFiles++

		hdr := &tar.Header{
			Name:     f,
			Mode:     0o644,
			Size:     size,
			ModTime:  time.Now(),
			Typeflag: tar.TypeReg,
		}

		if err := tw.WriteHeader(hdr); err == nil {
			tmp.Seek(0, 0)
			io.Copy(tw, tmp)
		}

		tmp.Close()
		os.Remove(tmp.Name())
	}
	return nil
}

func parseUserRel(path string) (string, string) {
	path = filepath.ToSlash(path)
	parts := strings.SplitN(path, "/", 2)
	if len(parts) < 2 {
		return "", path
	}
	return parts[0], parts[1]
}

func downloadBackupPayloadHandler(store storage.Backend, logger *logx.Logger) http.HandlerFunc {
	bs := storage.NewBackupStore(store)
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		rc, err := bs.OpenBackupPayload(id)
		if err != nil {
			logger.Error("failed to open backup payload", "id", id, "err", err)
			http.Error(w, "not found", 404)
			return
		}
		defer rc.Close()

		w.Header().Set("Content-Type", "application/x-tar")
		io.Copy(w, rc)
	}
}
