package server

import (
	"archive/tar"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"time"

	"git.tyss.io/cj3636/dman/internal/logx"
	"git.tyss.io/cj3636/dman/internal/plan"
	"git.tyss.io/cj3636/dman/internal/storage"
	"git.tyss.io/cj3636/dman/pkg/model"
	"github.com/go-chi/chi/v5"
)

type restoreRequest struct {
	DryRun    bool `json:"dry_run"`
	PreBackup bool `json:"pre_backup"`
}

func restoreBackupHandler(store storage.Backend, logger *logx.Logger) http.HandlerFunc {
	bs := storage.NewBackupStore(store)
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")

		var req restoreRequest
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&req)
		}

		b, err := bs.GetBackup(id)
		if err != nil {
			http.Error(w, "backup not found", 404)
			return
		}

		// Build the plan
		currentFiles, err := store.List()
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}

		changes := make([]model.Change, 0)

		serverMap := make(map[string]bool)
		for _, f := range currentFiles {
			u, _ := parseUserRel(f)
			if u == storage.BackupUser || u == "" {
				continue
			}
			serverMap[f] = true
		}

		backupMap := make(map[string]model.BackupFile)
		for _, manifestF := range b.Manifest {
			path := filepath.ToSlash(filepath.Join(manifestF.User, manifestF.Path))
			backupMap[path] = manifestF

			if _, ok := serverMap[path]; !ok {
				changes = append(changes, model.Change{
					User: manifestF.User,
					Path: manifestF.Path,
					Type: model.ChangeAdd,
					Size: manifestF.Size,
					Hash: manifestF.Hash,
				})
			} else {
				changes = append(changes, model.Change{
					User: manifestF.User,
					Path: manifestF.Path,
					Type: model.ChangeModify,
					Size: manifestF.Size,
					Hash: manifestF.Hash,
				})
			}
		}

		for f := range serverMap {
			if _, ok := backupMap[f]; !ok {
				u, rel := parseUserRel(f)
				changes = append(changes, model.Change{
					User: u,
					Path: rel,
					Type: model.ChangeDelete,
				})
			}
		}

		p := plan.BuildPlan("restore", changes)

		if req.DryRun {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(p)
			return
		}

		if req.PreBackup {
			preB := &model.Backup{
				ID:             fmt.Sprintf("backup-prerestore-%d", time.Now().UnixNano()),
				CreatedAt:      time.Now(),
				SourceOp:       "pre-restore",
				ClientIdentity: "admin",
				StorageBackend: "unknown",
				Description:    "Pre-restore backup before restoring " + id,
			}
			pr, pw := io.Pipe()
			go func() {
				err := extractToTar(store, currentFiles, pw, preB)
				pw.CloseWithError(err)
			}()
			_ = bs.SaveBackup(preB, pr)
			p.BackupActions = append(p.BackupActions, "Created pre-restore backup: "+preB.ID)
		}

		// Actually restore
		rc, err := bs.OpenBackupPayload(id)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		defer rc.Close()

		// apply tar
		tr := tar.NewReader(rc)
		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				continue
			}
			if hdr.FileInfo().IsDir() {
				continue
			}
			u, rel := parseUserRel(hdr.Name)
			if u == "" || u == storage.BackupUser {
				continue
			}
			store.Save(u, rel, tr)
		}

		// delete missing
		for f := range serverMap {
			if _, ok := backupMap[f]; !ok {
				u, rel := parseUserRel(f)
				store.Delete(u, rel)
			}
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(p)
	}
}
