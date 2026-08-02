package pathutil

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateUser(t *testing.T) {
	t.Parallel()
	for _, valid := range []string{"alice", "root-admin", "user_1", "équipe"} {
		if err := ValidateUser(valid); err != nil {
			t.Errorf("ValidateUser(%q): %v", valid, err)
		}
	}
	invalidUTF8 := string([]byte{0xff})
	for _, invalid := range []string{"", ".", "..", "a/b", `a\b`, "NUL", "con.txt", "COM¹.log", "user.", "user ", " user", "a:b", "a*b", "a\x00b", invalidUTF8} {
		if err := ValidateUser(invalid); err == nil {
			t.Errorf("ValidateUser(%q) succeeded", invalid)
		}
	}
}

func TestValidateRelativePath(t *testing.T) {
	t.Parallel()
	for _, valid := range []string{"file", ".config/nvim/init.lua", "dir/name..txt", "équipe/config"} {
		if err := ValidateRelativePath(valid); err != nil {
			t.Errorf("ValidateRelativePath(%q): %v", valid, err)
		}
	}
	for _, invalid := range []string{
		"", ".", "..", "/absolute", "//server/share", "C:/absolute", "C:relative",
		`dir\file`, "dir//file", "dir/./file", "dir/../file", "dir/", "CON", "dir/lpt1.txt",
		"trailing.", "trailing ", " leading", "a:b", "a?b", "a*b", "a\x00b",
	} {
		if err := ValidateRelativePath(invalid); err == nil {
			t.Errorf("ValidateRelativePath(%q) succeeded", invalid)
		}
	}
}

func TestJoinUnder(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	got, err := JoinUnder(root, "dir/file")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, "dir", "file")
	if got != want {
		t.Fatalf("JoinUnder() = %q, want %q", got, want)
	}
	for _, rel := range []string{"../escape", "/escape", `..\escape`, "C:/escape"} {
		if _, err := JoinUnder(root, rel); err == nil {
			t.Errorf("JoinUnder(%q) succeeded", rel)
		}
	}
}

func TestValidatePattern(t *testing.T) {
	t.Parallel()
	for _, valid := range []string{
		"docs", "!docs/private", "**/*.zsh", ".config/{nvim,helix}/**", "file?.txt", "dir/[ab].txt",
	} {
		if err := ValidatePattern(valid); err != nil {
			t.Errorf("ValidatePattern(%q): %v", valid, err)
		}
	}
	for _, invalid := range []string{
		"", "!", "!!docs", "/etc/*", "C:/Users/*", `dir\*`, "../*", "a/../*", "a//b", "docs/", " leading/*", "NUL/*", "a:b/*", "bad\n*", "[",
	} {
		if err := ValidatePattern(invalid); err == nil {
			t.Errorf("ValidatePattern(%q) succeeded", invalid)
		}
	}
}

func TestMatchPatternLiteralMatchesDescendants(t *testing.T) {
	t.Parallel()
	for _, rel := range []string{"docs", "docs/guide.md", "docs/nested/guide.md"} {
		matched, err := MatchPattern("docs", rel)
		if err != nil || !matched {
			t.Errorf("MatchPattern(docs, %q) = %v, %v", rel, matched, err)
		}
	}
	matched, err := MatchPattern("docs", "documentation/file")
	if err != nil {
		t.Fatal(err)
	}
	if matched {
		t.Fatal("literal pattern matched a path with only a lexical prefix")
	}
}

func TestMatchTrackedGlobAndExclusion(t *testing.T) {
	t.Parallel()
	patterns := []string{"**/*.zsh", "configs/{dev,prod}.yaml", "!vendor", "!private/**"}
	tests := map[string]bool{
		"shell/theme.zsh":   true,
		"configs/dev.yaml":  true,
		"configs/test.yaml": false,
		"vendor/theme.zsh":  false,
		"private/a.zsh":     false,
		"README.md":         false,
	}
	for rel, want := range tests {
		got, err := MatchTracked(rel, patterns)
		if err != nil {
			t.Fatalf("MatchTracked(%q): %v", rel, err)
		}
		if got != want {
			t.Errorf("MatchTracked(%q) = %v, want %v", rel, got, want)
		}
	}
}

func TestMatchTrackedExclusionWinsRegardlessOfOrder(t *testing.T) {
	t.Parallel()
	for _, patterns := range [][]string{{"docs", "!docs/secret"}, {"!docs/secret", "docs"}} {
		matched, err := MatchTracked("docs/secret/token", patterns)
		if err != nil {
			t.Fatal(err)
		}
		if matched {
			t.Fatalf("exclusion did not win for %v", patterns)
		}
	}
}

func TestValidationErrorsIdentifyInput(t *testing.T) {
	t.Parallel()
	err := ValidateRelativePath("bad//path")
	if err == nil || !strings.Contains(err.Error(), "separator") {
		t.Fatalf("unexpected error: %v", err)
	}
}
