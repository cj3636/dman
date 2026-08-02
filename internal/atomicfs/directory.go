package atomicfs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ValidateDirectoryPath verifies that path and every existing ancestor are
// real directories rather than symbolic links or special files. Missing final
// components are permitted only when allowMissing is true; their nearest
// existing ancestor is still validated.
func ValidateDirectoryPath(path string, allowMissing bool) error {
	if path == "" || strings.IndexByte(path, 0) >= 0 {
		return errors.New("atomicfs: empty or invalid directory path")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolve directory %q: %w", path, err)
	}
	abs = filepath.Clean(abs)
	info, err := os.Lstat(abs)
	if errors.Is(err, fs.ErrNotExist) {
		if !allowMissing {
			return fmt.Errorf("inspect directory %q: %w", abs, err)
		}
		if err := rejectSymlinkParents(abs); err != nil {
			return fmt.Errorf("validate directory %q: %w", abs, err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect directory %q: %w", abs, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: directory %s", ErrSymlink, abs)
	}
	if !info.IsDir() {
		return fmt.Errorf("atomicfs: path is not a directory: %s", abs)
	}
	if err := rejectSymlinkParents(abs); err != nil {
		return fmt.Errorf("validate directory %q: %w", abs, err)
	}
	return nil
}

// RemoveTemporaryFile removes one known transaction/snapshot artifact without
// ever following a link or deleting a special file. Platform-specific removal
// handles Windows read-only attributes.
func RemoveTemporaryFile(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect temporary file %q: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: temporary file %s", ErrSymlink, path)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: temporary file %s", ErrSpecialFile, path)
	}
	if err := removeFile(path); err != nil {
		return fmt.Errorf("remove temporary file %q: %w", path, err)
	}
	return nil
}
