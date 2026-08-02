package config

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"git.tyss.io/cj3636/dman/internal/auth"
)

var environmentNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ResolveToken resolves env:NAME references. Every other nonempty reference is
// a plaintext token and is returned unchanged.
func ResolveToken(reference string) (string, error) {
	if err := validateTokenReference(reference); err != nil {
		return "", err
	}
	if !strings.HasPrefix(reference, "env:") {
		return reference, nil
	}

	name := strings.TrimPrefix(reference, "env:")
	value, exists := os.LookupEnv(name)
	if !exists || value == "" || strings.TrimSpace(value) == "" {
		return "", fmt.Errorf("token environment variable %s is unset or empty", name)
	}
	if err := auth.ValidateBearerToken(value); err != nil {
		return "", fmt.Errorf("token environment variable %s is invalid: %w", name, err)
	}
	return value, nil
}

func validateTokenReference(reference string) error {
	if reference == "" || strings.TrimSpace(reference) == "" {
		return errors.New("must not be empty")
	}
	if strings.ContainsAny(reference, "\r\n\x00") {
		return errors.New("must not contain control characters")
	}
	if strings.HasPrefix(reference, "env:") {
		name := strings.TrimPrefix(reference, "env:")
		if !environmentNamePattern.MatchString(name) {
			return fmt.Errorf("environment variable name %q is invalid", name)
		}
		return nil
	}
	return auth.ValidateBearerToken(reference)
}
