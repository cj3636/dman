package storage

import (
	"errors"
	"path"
	"path/filepath"
	"strings"
)

// sanitizeRelPath validates and normalizes a relative slash path.
func sanitizeRelPath(rel string) (string, error) {
	rel = filepath.ToSlash(rel)
	for strings.HasPrefix(rel, "./") {
		rel = strings.TrimPrefix(rel, "./")
	}
	if rel == "" {
		return "", errors.New("empty path")
	}
	if len(rel) > MaxPathLen {
		return "", errors.New("path too long")
	}
	if strings.HasPrefix(rel, "/") || filepath.IsAbs(filepath.FromSlash(rel)) {
		return "", errors.New("absolute path disallowed")
	}
	for _, part := range strings.Split(rel, "/") {
		if part == ".." {
			return "", errors.New("path traversal disallowed")
		}
	}
	clean := path.Clean(rel)
	if clean == "." {
		return "", errors.New("empty path")
	}
	return clean, nil
}
