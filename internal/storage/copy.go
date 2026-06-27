package storage

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"
)

type CopyFilter func(user, rel string) bool

type CopyReport struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

type VerifyReport struct {
	Compared int      `json:"compared"`
	Missing  []string `json:"missing"`
	Changed  []string `json:"changed"`
	Extra    []string `json:"extra"`
}

type ExportManifest struct {
	CreatedAt string               `json:"created_at"`
	Files     []ExportManifestFile `json:"files"`
}

type ExportManifestFile struct {
	User string `json:"user"`
	Path string `json:"path"`
	Size int64  `json:"size"`
	Hash string `json:"sha256"`
}

func CopyBackend(src, dst Backend, filter CopyFilter) (CopyReport, error) {
	files, err := src.List()
	if err != nil {
		return CopyReport{}, err
	}
	sort.Strings(files)
	var report CopyReport
	for _, file := range files {
		user, rel := parseUserRel(file)
		if user == "" || rel == "" {
			continue
		}
		if filter != nil && !filter(user, rel) {
			continue
		}
		rc, err := src.Open(user, rel)
		if err != nil {
			return report, err
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return report, err
		}
		if err := dst.Save(user, rel, bytes.NewReader(data)); err != nil {
			return report, err
		}
		report.Files++
		report.Bytes += int64(len(data))
	}
	return report, nil
}

func VerifyBackends(expected, actual Backend, filter CopyFilter) (VerifyReport, error) {
	expectedFiles, err := backendHashMap(expected, filter)
	if err != nil {
		return VerifyReport{}, err
	}
	actualFiles, err := backendHashMap(actual, filter)
	if err != nil {
		return VerifyReport{}, err
	}
	var report VerifyReport
	for path, wantHash := range expectedFiles {
		report.Compared++
		gotHash, ok := actualFiles[path]
		if !ok {
			report.Missing = append(report.Missing, path)
			continue
		}
		if gotHash != wantHash {
			report.Changed = append(report.Changed, path)
		}
	}
	for path := range actualFiles {
		if _, ok := expectedFiles[path]; !ok {
			report.Extra = append(report.Extra, path)
		}
	}
	sort.Strings(report.Missing)
	sort.Strings(report.Changed)
	sort.Strings(report.Extra)
	return report, nil
}

func ExportBackendFlatfile(src Backend, outputDir string, filter CopyFilter) (ExportManifest, error) {
	files, err := src.List()
	if err != nil {
		return ExportManifest{}, err
	}
	sort.Strings(files)
	manifest := ExportManifest{CreatedAt: time.Now().UTC().Format(time.RFC3339)}
	for _, file := range files {
		user, rel := parseUserRel(file)
		if user == "" || rel == "" {
			continue
		}
		if filter != nil && !filter(user, rel) {
			continue
		}
		rc, err := src.Open(user, rel)
		if err != nil {
			return manifest, err
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return manifest, err
		}
		target := filepath.Join(outputDir, user, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return manifest, err
		}
		if err := os.WriteFile(target, data, 0o600); err != nil {
			return manifest, err
		}
		sum := sha256.Sum256(data)
		manifest.Files = append(manifest.Files, ExportManifestFile{
			User: user,
			Path: rel,
			Size: int64(len(data)),
			Hash: hex.EncodeToString(sum[:]),
		})
	}
	metaDir := filepath.Join(outputDir, "_dman")
	if err := os.MkdirAll(metaDir, 0o755); err != nil {
		return manifest, err
	}
	b, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return manifest, err
	}
	if err := os.WriteFile(filepath.Join(metaDir, "manifest.json"), b, 0o600); err != nil {
		return manifest, err
	}
	return manifest, nil
}

func backendHashMap(b Backend, filter CopyFilter) (map[string]string, error) {
	files, err := b.List()
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, file := range files {
		user, rel := parseUserRel(file)
		if user == "" || rel == "" {
			continue
		}
		if filter != nil && !filter(user, rel) {
			continue
		}
		rc, err := b.Open(user, rel)
		if err != nil {
			return nil, err
		}
		h := sha256.New()
		if _, err := io.Copy(h, rc); err != nil {
			rc.Close()
			return nil, err
		}
		rc.Close()
		out[fmt.Sprintf("%s/%s", user, rel)] = hex.EncodeToString(h.Sum(nil))
	}
	return out, nil
}
