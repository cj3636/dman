package config

import (
	"strings"
	"testing"
)

func TestResolveTokenPlaintext(t *testing.T) {
	t.Setenv("DMAN_TOKEN", "ambient-token-must-not-win")
	for _, reference := range []string{"plain-token", "base64+/token==", "ENV-also-plaintext"} {
		got, err := ResolveToken(reference)
		if err != nil {
			t.Fatalf("ResolveToken(%q) error = %v", reference, err)
		}
		if got != reference {
			t.Fatalf("ResolveToken(%q) = %q", reference, got)
		}
	}
}

func TestResolveTokenEnvironment(t *testing.T) {
	t.Setenv("DMAN_TEST_TOKEN", "environment-token")
	got, err := ResolveToken("env:DMAN_TEST_TOKEN")
	if err != nil {
		t.Fatalf("ResolveToken() error = %v", err)
	}
	if got != "environment-token" {
		t.Fatalf("ResolveToken() = %q", got)
	}
}

func TestResolveTokenRejectsInvalidReferences(t *testing.T) {
	tests := []string{"", "   ", "env:", "env:1INVALID", "env:HAS-HYPHEN", "token\nheader", "token with spaces", "token:with-colon", "=padding-only"}
	for _, reference := range tests {
		t.Run(reference, func(t *testing.T) {
			if _, err := ResolveToken(reference); err == nil {
				t.Fatal("ResolveToken() unexpectedly succeeded")
			}
		})
	}
}

func TestResolveTokenRejectsUnsetOrEmptyEnvironment(t *testing.T) {
	t.Setenv("DMAN_UNSET_TOKEN", "")
	if _, err := ResolveToken("env:DMAN_UNSET_TOKEN"); err == nil || !strings.Contains(err.Error(), "unset or empty") {
		t.Fatalf("empty environment error = %v", err)
	}

	t.Setenv("DMAN_BLANK_TOKEN", "   ")
	if _, err := ResolveToken("env:DMAN_BLANK_TOKEN"); err == nil || !strings.Contains(err.Error(), "unset or empty") {
		t.Fatalf("blank environment error = %v", err)
	}

	t.Setenv("DMAN_INVALID_TOKEN", "contains spaces")
	if _, err := ResolveToken("env:DMAN_INVALID_TOKEN"); err == nil || !strings.Contains(err.Error(), "is invalid") {
		t.Fatalf("invalid environment token error = %v", err)
	}
}

func TestConfigValidationChecksEnvironmentReferenceSyntaxWithoutResolvingIt(t *testing.T) {
	cfg := validResolvedConfig(t)
	cfg.Token = "env:VALID_BUT_UNSET"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() resolved an environment reference: %v", err)
	}
	cfg.Token = "env:not-portable"
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate() accepted an invalid environment name")
	}
}
