// Package inventory produces strict, deterministic local file inventories.
package inventory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"git.tyss.io/cj3636/dman/internal/atomicfs"
	"git.tyss.io/cj3636/dman/internal/pathutil"
	"git.tyss.io/cj3636/dman/internal/plan"
)

type User struct {
	Name  string
	Home  string
	Paths []string
}

type Options struct {
	// AllowMissingHomes makes a nonexistent home an empty inventory. Install
	// uses this when preparing a new machine; publish must leave it false so a
	// missing mount or home cannot be mistaken for intentional deletion.
	AllowMissingHomes bool
}

// Scan inventories tracked regular files for users. Results are sorted by
// logical user and slash-relative path regardless of input or filesystem order.
func Scan(ctx context.Context, users []User, options Options) ([]plan.Item, error) {
	if ctx == nil {
		return nil, errors.New("context is nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	ordered, err := validateUsers(users)
	if err != nil {
		return nil, err
	}
	items := make([]plan.Item, 0)
	for _, user := range ordered {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		userItems, err := scanUser(ctx, user, options)
		if err != nil {
			return nil, fmt.Errorf("scan user %q: %w", user.Name, err)
		}
		items = append(items, userItems...)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].User != items[j].User {
			return items[i].User < items[j].User
		}
		return items[i].Path < items[j].Path
	})
	return items, nil
}

func validateUsers(users []User) ([]User, error) {
	ordered := make([]User, len(users))
	copy(ordered, users)
	seen := make(map[string]struct{}, len(users))
	for i := range ordered {
		user := &ordered[i]
		if err := pathutil.ValidateUser(user.Name); err != nil {
			return nil, fmt.Errorf("user %d: %w", i, err)
		}
		if _, exists := seen[user.Name]; exists {
			return nil, fmt.Errorf("duplicate user %q", user.Name)
		}
		seen[user.Name] = struct{}{}
		if user.Home == "" {
			return nil, fmt.Errorf("user %q has an empty home", user.Name)
		}
		if strings.IndexByte(user.Home, 0) >= 0 {
			return nil, fmt.Errorf("user %q home contains NUL", user.Name)
		}
		if !filepath.IsAbs(user.Home) {
			return nil, fmt.Errorf("user %q home must be absolute", user.Name)
		}
		patterns, err := canonicalPatterns(user.Paths)
		if err != nil {
			return nil, fmt.Errorf("user %q paths: %w", user.Name, err)
		}
		user.Home = filepath.Clean(user.Home)
		user.Paths = patterns
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Name < ordered[j].Name })
	return ordered, nil
}

func canonicalPatterns(patterns []string) ([]string, error) {
	seen := make(map[string]struct{}, len(patterns))
	result := make([]string, 0, len(patterns))
	hasInclude := false
	for _, pattern := range patterns {
		if err := pathutil.ValidatePattern(pattern); err != nil {
			return nil, err
		}
		if _, exists := seen[pattern]; exists {
			continue
		}
		seen[pattern] = struct{}{}
		result = append(result, pattern)
		if !pathutil.IsExclusion(pattern) {
			hasInclude = true
		}
	}
	if !hasInclude {
		return nil, errors.New("at least one include pattern is required")
	}
	sort.Strings(result)
	return result, nil
}

func scanUser(ctx context.Context, user User, options Options) ([]plan.Item, error) {
	if err := atomicfs.ValidateDirectoryPath(user.Home, options.AllowMissingHomes); err != nil {
		return nil, fmt.Errorf("validate home %q: %w", user.Home, err)
	}
	homeInfo, err := os.Lstat(user.Home)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && options.AllowMissingHomes {
			return []plan.Item{}, nil
		}
		return nil, fmt.Errorf("inspect home %q: %w", user.Home, err)
	}
	if homeInfo.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("home %q is a symlink", user.Home)
	}
	if !homeInfo.IsDir() {
		return nil, fmt.Errorf("home %q is not a directory", user.Home)
	}

	roots, err := scanRoots(user.Home, user.Paths)
	if err != nil {
		return nil, err
	}
	byPath := make(map[string]plan.Item)
	missingRoots := make([]string, 0)
	for _, root := range roots {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		info, err := os.Lstat(root)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				missingRoots = append(missingRoots, root)
				continue // Missing tracked files and glob roots are valid.
			}
			return nil, fmt.Errorf("inspect tracked root %q: %w", root, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("tracked root %q is a symlink", root)
		}
		if info.IsDir() {
			if err := walkRoot(ctx, user, root, byPath); err != nil {
				return nil, err
			}
			continue
		}
		if err := inspectEntry(ctx, user, root, info, byPath); err != nil {
			return nil, err
		}
	}
	for _, root := range missingRoots {
		if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
			if err != nil {
				return nil, fmt.Errorf("recheck missing tracked root %q: %w", root, err)
			}
			return nil, fmt.Errorf("tracked root appeared during inventory: %q", root)
		}
	}
	currentHome, err := os.Lstat(user.Home)
	if err != nil {
		return nil, fmt.Errorf("recheck home %q: %w", user.Home, err)
	}
	if !stableDirectoryIdentity(homeInfo, currentHome) {
		return nil, fmt.Errorf("home changed during inventory: %q", user.Home)
	}

	items := make([]plan.Item, 0, len(byPath))
	for _, item := range byPath {
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Path < items[j].Path })
	return items, nil
}

func scanRoots(home string, patterns []string) ([]string, error) {
	candidates := make(map[string]struct{})
	for _, pattern := range patterns {
		if pathutil.IsExclusion(pattern) {
			continue
		}
		body := strings.TrimPrefix(pattern, "!")
		prefix := staticPrefix(body)
		root := home
		var err error
		if prefix != "" {
			root, err = pathutil.JoinUnder(home, prefix)
			if err != nil {
				return nil, fmt.Errorf("resolve pattern %q: %w", pattern, err)
			}
		}
		candidates[filepath.Clean(root)] = struct{}{}
	}

	ordered := make([]string, 0, len(candidates))
	for root := range candidates {
		ordered = append(ordered, root)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if len(ordered[i]) != len(ordered[j]) {
			return len(ordered[i]) < len(ordered[j])
		}
		return ordered[i] < ordered[j]
	})

	minimal := make([]string, 0, len(ordered))
	for _, candidate := range ordered {
		covered := false
		for _, root := range minimal {
			if containsOSPath(root, candidate) {
				covered = true
				break
			}
		}
		if !covered {
			minimal = append(minimal, candidate)
		}
	}
	return minimal, nil
}

func staticPrefix(pattern string) string {
	parts := strings.Split(pattern, "/")
	end := 0
	for end < len(parts) && !pathutil.HasGlob(parts[end]) {
		end++
	}
	return strings.Join(parts[:end], "/")
}

func containsOSPath(root, candidate string) bool {
	rel, err := filepath.Rel(root, candidate)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

type directorySnapshot struct {
	path    string
	info    os.FileInfo
	entries []directoryEntry
}

type directoryEntry struct {
	name     string
	typeBits os.FileMode
}

func walkRoot(ctx context.Context, user User, root string, byPath map[string]plan.Item) error {
	directories := make([]directorySnapshot, 0)
	err := filepath.WalkDir(root, func(current string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("walk %q: %w", current, walkErr)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if filepath.Clean(current) != user.Home {
			rel, err := logicalRelative(user.Home, current)
			if err != nil {
				return err
			}
			if pathutil.IsInternalArtifact(rel) {
				if entry.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		info, err := entry.Info()
		if err != nil {
			return fmt.Errorf("inspect %q: %w", current, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("tracked tree contains symlink %q", current)
		}
		if info.IsDir() {
			entries, err := readDirectory(current)
			if err != nil {
				return fmt.Errorf("snapshot directory %q: %w", current, err)
			}
			directories = append(directories, directorySnapshot{path: current, info: info, entries: entries})
			return nil
		}
		return inspectEntry(ctx, user, current, info, byPath)
	})
	if err != nil {
		return fmt.Errorf("scan tracked root %q: %w", root, err)
	}
	for _, snapshot := range directories {
		if err := ctx.Err(); err != nil {
			return err
		}
		current, err := os.Lstat(snapshot.path)
		if err != nil {
			return fmt.Errorf("recheck directory %q: %w", snapshot.path, err)
		}
		entries, err := readDirectory(snapshot.path)
		if err != nil {
			return fmt.Errorf("recheck directory entries %q: %w", snapshot.path, err)
		}
		if !stableDirectoryIdentity(snapshot.info, current) || !equalDirectoryEntries(snapshot.entries, entries) {
			return fmt.Errorf("directory changed during inventory: %q", snapshot.path)
		}
	}
	return nil
}

func inspectEntry(ctx context.Context, user User, absolute string, info os.FileInfo, byPath map[string]plan.Item) error {
	rel, err := logicalRelative(user.Home, absolute)
	if err != nil {
		return err
	}
	if pathutil.IsInternalArtifact(rel) {
		return nil
	}
	tracked, err := pathutil.MatchTracked(rel, user.Paths)
	if err != nil {
		return fmt.Errorf("match %q: %w", rel, err)
	}
	if !tracked {
		return nil
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("tracked path %q is not a regular file", absolute)
	}
	if _, exists := byPath[rel]; exists {
		return nil
	}
	state, err := fileState(ctx, absolute, info)
	if err != nil {
		return fmt.Errorf("inventory %q: %w", absolute, err)
	}
	byPath[rel] = plan.Item{User: user.Name, Path: rel, State: state}
	return nil
}

func logicalRelative(home, absolute string) (string, error) {
	rel, err := filepath.Rel(home, absolute)
	if err != nil {
		return "", fmt.Errorf("make %q relative to home: %w", absolute, err)
	}
	if rel == "." || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q escapes home %q", absolute, home)
	}
	logical := filepath.ToSlash(rel)
	if err := pathutil.ValidateRelativePath(logical); err != nil {
		return "", fmt.Errorf("invalid matched path %q: %w", logical, err)
	}
	return logical, nil
}

func fileState(ctx context.Context, path string, before os.FileInfo) (plan.FileState, error) {
	if err := ctx.Err(); err != nil {
		return plan.FileState{}, err
	}
	f, err := os.Open(path)
	if err != nil {
		return plan.FileState{}, err
	}
	opened, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return plan.FileState{}, err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(before, opened) || !stableMetadata(before, opened) {
		_ = f.Close()
		return plan.FileState{}, errors.New("file changed before hashing")
	}

	hash := sha256.New()
	written, err := copyWithContext(ctx, hash, f)
	if err != nil {
		_ = f.Close()
		return plan.FileState{}, err
	}
	after, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return plan.FileState{}, err
	}
	if err := f.Close(); err != nil {
		return plan.FileState{}, err
	}
	current, err := os.Lstat(path)
	if err != nil {
		return plan.FileState{}, err
	}
	if written != opened.Size() || !stableMetadata(opened, after) || !stableMetadata(opened, current) || !os.SameFile(opened, current) {
		return plan.FileState{}, errors.New("file changed while hashing")
	}
	return plan.FileState{
		Size:   written,
		SHA256: hex.EncodeToString(hash.Sum(nil)),
		Mode:   uint32(opened.Mode().Perm()),
	}, nil
}

func copyWithContext(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	buffer := make([]byte, 64*1024)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, readErr := src.Read(buffer)
		if n > 0 {
			written, writeErr := dst.Write(buffer[:n])
			total += int64(written)
			if writeErr != nil {
				return total, writeErr
			}
			if written != n {
				return total, io.ErrShortWrite
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return total, nil
			}
			return total, readErr
		}
	}
}

func stableMetadata(before, after os.FileInfo) bool {
	return os.SameFile(before, after) &&
		before.Size() == after.Size() &&
		before.Mode() == after.Mode() &&
		before.ModTime().Equal(after.ModTime())
}

func stableDirectoryIdentity(before, after os.FileInfo) bool {
	return before.IsDir() && after.IsDir() && os.SameFile(before, after) && before.Mode() == after.Mode()
}

func readDirectory(path string) ([]directoryEntry, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	result := make([]directoryEntry, len(entries))
	for i, entry := range entries {
		result[i] = directoryEntry{name: entry.Name(), typeBits: entry.Type()}
	}
	return result, nil
}

func equalDirectoryEntries(a, b []directoryEntry) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
