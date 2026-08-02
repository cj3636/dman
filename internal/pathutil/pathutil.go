// Package pathutil validates the portable logical paths used by dman.
//
// Logical paths always use forward slashes. They are deliberately stricter
// than paths accepted by any one operating system so a plan produced on one
// machine has the same meaning on every other machine.
package pathutil

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/bmatcuk/doublestar/v4"
)

var errEmpty = errors.New("path is empty")

// ValidateUser validates a logical user name. User names are protocol keys,
// not operating-system account names, and must be one portable path segment.
func ValidateUser(user string) error {
	if user == "" {
		return errors.New("user is empty")
	}
	if !utf8.ValidString(user) {
		return errors.New("user is not valid UTF-8")
	}
	if strings.ContainsAny(user, "/\\") {
		return fmt.Errorf("user %q must be one path segment", user)
	}
	if err := validateComponent(user, false); err != nil {
		return fmt.Errorf("invalid user %q: %w", user, err)
	}
	return nil
}

// ValidateRelativePath validates a canonical, slash-separated relative path.
// Validation never cleans or otherwise changes the supplied value.
func ValidateRelativePath(rel string) error {
	if err := validateRelativePrefix(rel); err != nil {
		return err
	}
	if path.Clean(rel) != rel {
		return fmt.Errorf("path %q is not canonical", rel)
	}
	for _, component := range strings.Split(rel, "/") {
		if err := validateComponent(component, false); err != nil {
			return fmt.Errorf("invalid path %q: %w", rel, err)
		}
	}
	return nil
}

// JoinUnder converts a logical relative path to an operating-system path
// beneath root. The returned path is absolute and lexically contained by root.
func JoinUnder(root, rel string) (string, error) {
	if strings.IndexByte(root, 0) >= 0 {
		return "", errors.New("root contains NUL")
	}
	if root == "" {
		return "", errors.New("root is empty")
	}
	if err := ValidateRelativePath(rel); err != nil {
		return "", err
	}

	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("resolve root: %w", err)
	}
	rootAbs = filepath.Clean(rootAbs)
	joined := filepath.Clean(filepath.Join(rootAbs, filepath.FromSlash(rel)))
	contained, err := filepath.Rel(rootAbs, joined)
	if err != nil {
		return "", fmt.Errorf("check joined path: %w", err)
	}
	if contained == "." || contained == ".." || strings.HasPrefix(contained, ".."+string(filepath.Separator)) || filepath.IsAbs(contained) {
		return "", fmt.Errorf("path %q escapes root", rel)
	}
	return joined, nil
}

// ValidatePattern validates one tracked pattern. A leading ! marks an
// exclusion. Pattern paths are relative, use forward slashes, and may use the
// glob syntax supported by doublestar.
func ValidatePattern(pattern string) error {
	body, err := patternBody(pattern)
	if err != nil {
		return err
	}
	if err := validateRelativePrefix(body); err != nil {
		return fmt.Errorf("invalid pattern %q: %w", pattern, err)
	}
	if path.Clean(body) != body {
		return fmt.Errorf("pattern %q is not canonical", pattern)
	}
	if !doublestar.ValidatePattern(body) {
		return fmt.Errorf("invalid glob pattern %q", pattern)
	}

	for _, component := range strings.Split(body, "/") {
		if component == "." || component == ".." {
			return fmt.Errorf("pattern %q contains traversal", pattern)
		}
		if strings.TrimSpace(component) != component {
			return fmt.Errorf("pattern %q has a component with leading or trailing whitespace", pattern)
		}
		if strings.HasSuffix(component, ".") || strings.HasSuffix(component, " ") {
			return fmt.Errorf("pattern %q has a component ending in dot or space", pattern)
		}
		if strings.ContainsAny(component, "<>:\"|") {
			return fmt.Errorf("pattern %q contains a Windows-invalid character", pattern)
		}
		for _, r := range component {
			if r < 0x20 {
				return fmt.Errorf("pattern %q contains a control character", pattern)
			}
		}
		if !containsGlobMeta(component) {
			if err := validateComponent(component, false); err != nil {
				return fmt.Errorf("invalid pattern %q: %w", pattern, err)
			}
		}
	}
	return nil
}

// MatchPattern reports whether one non-exclusion pattern selects rel. Literal
// patterns select both the exact path and all descendants of that path.
func MatchPattern(pattern, rel string) (bool, error) {
	if strings.HasPrefix(pattern, "!") {
		return false, errors.New("MatchPattern does not accept exclusion patterns")
	}
	if err := ValidatePattern(pattern); err != nil {
		return false, err
	}
	if err := ValidateRelativePath(rel); err != nil {
		return false, err
	}
	if !containsGlobMeta(pattern) {
		return rel == pattern || strings.HasPrefix(rel, pattern+"/"), nil
	}
	matched, err := doublestar.Match(pattern, rel)
	if err != nil {
		return false, fmt.Errorf("match pattern %q: %w", pattern, err)
	}
	return matched, nil
}

// MatchTracked reports whether rel is selected by patterns. At least one
// include must match, and any matching exclusion wins regardless of order.
func MatchTracked(rel string, patterns []string) (bool, error) {
	if err := ValidateRelativePath(rel); err != nil {
		return false, err
	}
	included := false
	excluded := false
	for _, pattern := range patterns {
		if err := ValidatePattern(pattern); err != nil {
			return false, err
		}
		body := strings.TrimPrefix(pattern, "!")
		matched, err := MatchPattern(body, rel)
		if err != nil {
			return false, err
		}
		if !matched {
			continue
		}
		if strings.HasPrefix(pattern, "!") {
			excluded = true
		} else {
			included = true
		}
	}
	return included && !excluded, nil
}

// IsExclusion reports whether pattern is an exclusion pattern.
func IsExclusion(pattern string) bool { return strings.HasPrefix(pattern, "!") }

// HasGlob reports whether a validated pattern contains glob metacharacters.
// A leading exclusion marker is ignored.
func HasGlob(pattern string) bool {
	return containsGlobMeta(strings.TrimPrefix(pattern, "!"))
}

// IsInternalArtifact reports whether a canonical logical path uses dman's
// reserved transaction-artifact namespace in any component. These names are
// never user data: inventories ignore them and destinations reject them.
func IsInternalArtifact(rel string) bool {
	for _, component := range strings.Split(rel, "/") {
		if strings.HasPrefix(component, ".dman-stage-") || strings.HasPrefix(component, ".dman-backup-") {
			return true
		}
	}
	return false
}

func patternBody(pattern string) (string, error) {
	if pattern == "" || pattern == "!" {
		return "", errors.New("pattern is empty")
	}
	body := strings.TrimPrefix(pattern, "!")
	if strings.HasPrefix(body, "!") {
		return "", fmt.Errorf("pattern %q has more than one exclusion marker", pattern)
	}
	return body, nil
}

func validateRelativePrefix(value string) error {
	if value == "" {
		return errEmpty
	}
	if !utf8.ValidString(value) {
		return errors.New("path is not valid UTF-8")
	}
	if strings.IndexByte(value, 0) >= 0 {
		return errors.New("path contains NUL")
	}
	if strings.Contains(value, "\\") {
		return errors.New("path must use forward slashes")
	}
	if strings.HasPrefix(value, "/") || filepath.IsAbs(filepath.FromSlash(value)) {
		return errors.New("absolute path is not allowed")
	}
	if hasPortableVolume(value) {
		return errors.New("volume-qualified path is not allowed")
	}
	if strings.Contains(value, "//") {
		return errors.New("duplicate path separator is not allowed")
	}
	return nil
}

func hasPortableVolume(value string) bool {
	if len(value) >= 2 && ((value[0] >= 'A' && value[0] <= 'Z') || (value[0] >= 'a' && value[0] <= 'z')) && value[1] == ':' {
		return true
	}
	return strings.Contains(value, ":")
}

func validateComponent(component string, allowGlob bool) error {
	if component == "" {
		return errors.New("empty path component")
	}
	if strings.TrimSpace(component) != component {
		return errors.New("path component has leading or trailing whitespace")
	}
	if component == "." || component == ".." {
		return errors.New("dot path component is not allowed")
	}
	if strings.HasSuffix(component, ".") || strings.HasSuffix(component, " ") {
		return errors.New("path component ends in dot or space")
	}
	invalid := "<>:\"|"
	if !allowGlob {
		invalid += "?*"
	}
	if strings.ContainsAny(component, invalid) {
		return errors.New("path component contains a Windows-invalid character")
	}
	for _, r := range component {
		if r < 0x20 {
			return errors.New("path component contains a control character")
		}
	}
	base := component
	if dot := strings.IndexByte(base, '.'); dot >= 0 {
		base = base[:dot]
	}
	if isWindowsReserved(base) {
		return fmt.Errorf("reserved Windows path component %q", component)
	}
	return nil
}

func isWindowsReserved(base string) bool {
	switch strings.ToUpper(base) {
	case "CON", "PRN", "AUX", "NUL", "CLOCK$", "CONIN$", "CONOUT$",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"COM¹", "COM²", "COM³",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9",
		"LPT¹", "LPT²", "LPT³":
		return true
	default:
		return false
	}
}

func containsGlobMeta(value string) bool {
	return strings.ContainsAny(value, "*?[{")
}
