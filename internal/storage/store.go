// Package storage implements dman's single flat-file server store.
package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"git.tyss.io/cj3636/dman/internal/atomicfs"
	"git.tyss.io/cj3636/dman/internal/inventory"
	"git.tyss.io/cj3636/dman/internal/pathutil"
	"git.tyss.io/cj3636/dman/internal/plan"
)

const filesDirectory = "files"

type Scope struct {
	User  string
	Paths []string
}

type Store struct {
	root      string
	filesRoot string
}

func New(root string) (*Store, error) {
	if strings.TrimSpace(root) == "" || strings.IndexByte(root, 0) >= 0 {
		return nil, errors.New("storage root must not be empty")
	}
	if strings.TrimSpace(root) != root {
		return nil, errors.New("storage root must not have leading or trailing whitespace")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve storage root: %w", err)
	}
	abs = filepath.Clean(abs)
	if err := atomicfs.ValidateDirectoryPath(abs, true); err != nil {
		return nil, fmt.Errorf("validate storage root: %w", err)
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return nil, fmt.Errorf("create storage root: %w", err)
	}
	if err := atomicfs.ValidateDirectoryPath(abs, false); err != nil {
		return nil, fmt.Errorf("validate created storage root: %w", err)
	}
	filesRoot := filepath.Join(abs, filesDirectory)
	if err := atomicfs.ValidateDirectoryPath(filesRoot, true); err != nil {
		return nil, fmt.Errorf("validate storage files directory: %w", err)
	}
	if err := os.MkdirAll(filesRoot, 0o700); err != nil {
		return nil, fmt.Errorf("create storage files directory: %w", err)
	}
	if err := atomicfs.ValidateDirectoryPath(filesRoot, false); err != nil {
		return nil, fmt.Errorf("validate created storage files directory: %w", err)
	}
	store := &Store{root: abs, filesRoot: filesRoot}
	if err := store.cleanupStagedFiles(); err != nil {
		return nil, err
	}
	return store, nil
}

func (s *Store) Root() string { return s.root }

// Path returns the canonical on-disk destination for one logical file.
func (s *Store) Path(user, rel string) (string, error) {
	if err := pathutil.ValidateUser(user); err != nil {
		return "", err
	}
	if pathutil.IsInternalArtifact(rel) {
		return "", fmt.Errorf("path %q uses a reserved dman temporary-file name", rel)
	}
	userRoot := filepath.Join(s.filesRoot, user)
	return pathutil.JoinUnder(userRoot, rel)
}

func (s *Store) Open(ctx context.Context, user, rel string, expected plan.FileState) (*os.File, error) {
	target, err := s.Path(user, rel)
	if err != nil {
		return nil, err
	}
	if err := atomicfs.Verify(ctx, target, &expected); err != nil {
		return nil, err
	}
	file, err := os.Open(target)
	if err != nil {
		return nil, err
	}
	return file, nil
}

// Inventory returns a deterministic, complete inventory for the requested
// tracked scopes. Any filesystem error aborts the inventory.
func (s *Store) Inventory(ctx context.Context, scopes []Scope) ([]plan.Item, error) {
	seenUsers := make(map[string]struct{}, len(scopes))
	users := make([]inventory.User, 0, len(scopes))
	for _, scope := range scopes {
		if err := pathutil.ValidateUser(scope.User); err != nil {
			return nil, err
		}
		if _, exists := seenUsers[scope.User]; exists {
			return nil, fmt.Errorf("duplicate inventory scope for user %q", scope.User)
		}
		seenUsers[scope.User] = struct{}{}
		if err := validatePatterns(scope.Paths); err != nil {
			return nil, fmt.Errorf("user %q: %w", scope.User, err)
		}
		users = append(users, inventory.User{
			Name:  scope.User,
			Home:  filepath.Join(s.filesRoot, scope.User),
			Paths: append([]string(nil), scope.Paths...),
		})
	}
	return inventory.Scan(ctx, users, inventory.Options{AllowMissingHomes: true})
}

func validatePatterns(patterns []string) error {
	if len(patterns) == 0 {
		return errors.New("at least one tracked path is required")
	}
	hasInclude := false
	for _, pattern := range patterns {
		if err := pathutil.ValidatePattern(pattern); err != nil {
			return err
		}
		if !pathutil.IsExclusion(pattern) {
			hasInclude = true
		}
	}
	if !hasInclude {
		return errors.New("at least one non-exclusion tracked path is required")
	}
	return nil
}

func (s *Store) cleanupStagedFiles() error {
	return filepath.WalkDir(s.filesRoot, func(current string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), ".dman-stage-") {
			return nil
		}
		if err := atomicfs.RemoveTemporaryFile(current); err != nil {
			return fmt.Errorf("remove incomplete staging file %s: %w", current, err)
		}
		return nil
	})
}
