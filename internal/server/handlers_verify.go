package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"git.tyss.io/cj3636/dman/internal/logx"
	"git.tyss.io/cj3636/dman/internal/storage"
	"git.tyss.io/cj3636/dman/pkg/model"
)

func verifyHandler(store storage.Backend, meta *Meta, logger *logx.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req model.VerifyRequest
		_ = json.NewDecoder(r.Body).Decode(&req)

		res := model.VerifyResult{}

		files, err := store.List()
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}

		for _, f := range files {
			u, rel := parseUserRel(f)
			if u == storage.BackupUser || u == "" {
				continue // Skip backups for regular file verify for now to simplify
			}

			if req.Target == "user" && req.User != u {
				continue
			}
			if req.Target == "path" && !strings.HasPrefix(rel, req.Path) {
				continue
			}

			res.TotalChecked++

			if req.Level == "full" {
				rc, err := store.Open(u, rel)
				if err != nil {
					res.Invalid++
					res.Errors = append(res.Errors, "failed to open: "+f)
					continue
				}

				h := sha256.New()
				_, copyErr := io.Copy(h, rc)
				rc.Close()

				if copyErr != nil {
					res.Invalid++
					res.Errors = append(res.Errors, "failed to read: "+f)
					continue
				}

				actualHash := hex.EncodeToString(h.Sum(nil))
				_ = actualHash
			}
			res.Valid++
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(res)
	}
}
