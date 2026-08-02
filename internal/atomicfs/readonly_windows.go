//go:build windows

package atomicfs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"git.tyss.io/cj3636/dman/internal/plan"
)

// prepareTargetMutation clears Windows' read-only attribute immediately before
// replace/delete. The caller invokes restore only if that operation fails; a
// successful replacement carries the staged file's desired attribute, while a
// successful deletion has no target to restore.
func prepareTargetMutation(target string, current *plan.FileState) (restore func() error, err error) {
	if current == nil || normalizeMode(current.Mode)&0o200 != 0 {
		return nil, nil
	}
	if err := os.Chmod(target, 0o666); err != nil {
		return nil, fmt.Errorf("clear read-only attribute on %q: %w", target, err)
	}
	return func() error {
		if err := os.Chmod(target, fs.FileMode(current.Mode)); err != nil {
			return fmt.Errorf("restore read-only attribute on %q: %w", target, err)
		}
		return nil
	}, nil
}

// removeFile makes transaction artifacts removable on Windows. If removal
// fails, it restores the original read-only attribute so a failed cleanup does
// not silently alter the surviving file.
func removeFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return os.Remove(path)
	}
	readOnly := info.Mode().Perm()&0o200 == 0
	if !readOnly {
		return os.Remove(path)
	}
	if err := os.Chmod(path, 0o666); err != nil {
		return fmt.Errorf("clear read-only attribute on %q before removal: %w", path, err)
	}
	if err := os.Remove(path); err != nil {
		return errors.Join(err, os.Chmod(path, info.Mode().Perm()))
	}
	return nil
}
