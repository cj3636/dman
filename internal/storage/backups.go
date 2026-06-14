package storage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"git.tyss.io/cj3636/dman/pkg/model"
)

const BackupUser = "_backups"

// BackupStore manages backups using a given Backend interface.
type BackupStore struct {
	inner Backend
}

func NewBackupStore(b Backend) *BackupStore {
	return &BackupStore{inner: b}
}

func (bs *BackupStore) SaveBackup(b *model.Backup, payload io.Reader) error {
	metaBytes, err := json.Marshal(b)
	if err != nil {
		return err
	}

	metaPath := fmt.Sprintf("%s.json", b.ID)
	if err := bs.inner.Save(BackupUser, metaPath, bytes.NewReader(metaBytes)); err != nil {
		return err
	}

	if payload != nil {
		tarPath := fmt.Sprintf("%s.tar", b.ID)
		if err := bs.inner.Save(BackupUser, tarPath, payload); err != nil {
			return err
		}
	}
	return nil
}

func (bs *BackupStore) ListBackups() ([]model.Backup, error) {
	files, err := bs.inner.List()
	if err != nil {
		return nil, err
	}

	var backups []model.Backup
	for _, f := range files {
		user, rel := parseUserRel(f)
		if user != BackupUser || filepath.Ext(rel) != ".json" {
			continue
		}

		rc, err := bs.inner.Open(user, rel)
		if err != nil {
			continue
		}

		var b model.Backup
		if err := json.NewDecoder(rc).Decode(&b); err == nil {
			backups = append(backups, b)
		}
		rc.Close()
	}

	sort.Slice(backups, func(i, j int) bool {
		return backups[i].CreatedAt.After(backups[j].CreatedAt)
	})

	return backups, nil
}

func (bs *BackupStore) GetBackup(id string) (*model.Backup, error) {
	rc, err := bs.inner.Open(BackupUser, id+".json")
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	var b model.Backup
	if err := json.NewDecoder(rc).Decode(&b); err != nil {
		return nil, err
	}
	return &b, nil
}

func (bs *BackupStore) DeleteBackup(id string) error {
	all, err := bs.ListBackups()
	if err == nil && len(all) <= 1 {
		return errors.New("refusing to delete the final valid backup unless explicitly forced")
	}

	_ = bs.inner.Delete(BackupUser, id+".tar")
	_ = bs.inner.Delete(BackupUser, id+".json")
	return nil
}

func (bs *BackupStore) ForceDeleteBackup(id string) error {
	_ = bs.inner.Delete(BackupUser, id+".tar")
	_ = bs.inner.Delete(BackupUser, id+".json")
	return nil
}

func (bs *BackupStore) OpenBackupPayload(id string) (*os.File, error) {
	return bs.inner.Open(BackupUser, id+".tar")
}

func parseUserRel(path string) (string, string) {
	path = filepath.ToSlash(path)
	parts := strings.SplitN(path, "/", 2)
	if len(parts) < 2 {
		return "", path
	}
	return parts[0], parts[1]
}
