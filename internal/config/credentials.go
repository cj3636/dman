package config

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
)

func (c *Config) ResolveAuthToken(override string) error {
	switch {
	case override != "":
		c.runtimeToken = override
	case os.Getenv("DMAN_AUTH_TOKEN") != "":
		c.runtimeToken = os.Getenv("DMAN_AUTH_TOKEN")
	case c.Credential != "":
		tok, err := ResolveCredential(c.Credential)
		if err != nil {
			return err
		}
		c.runtimeToken = tok
	default:
		c.runtimeToken = ""
	}
	return nil
}

func (c *Config) BearerToken() string {
	unlock := c.LockAuth()
	defer unlock()
	if c.runtimeToken != "" || c.Credential == "" {
		return c.runtimeToken
	}
	token, err := ResolveCredential(c.Credential)
	if err != nil {
		return ""
	}
	c.runtimeToken = token
	return c.runtimeToken
}

func (c *Config) HasRuntimeAuthToken() bool {
	return c.runtimeToken != ""
}

func (c *Config) LockAuth() func() {
	c.authMu.Lock()
	return c.authMu.Unlock
}

func ResolveCredential(ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", errors.New("empty credential reference")
	}
	if strings.HasPrefix(ref, "$") {
		return envCredential(strings.TrimPrefix(ref, "$"))
	}

	scheme, value, ok := strings.Cut(ref, ":")
	if !ok {
		return "", fmt.Errorf("unsupported credential reference %q", ref)
	}
	switch strings.ToLower(scheme) {
	case "env":
		return envCredential(value)
	case "file":
		b, err := os.ReadFile(value)
		if err != nil {
			return "", fmt.Errorf("read credential file: %w", err)
		}
		return strings.TrimSpace(string(b)), nil
	case "literal", "dev":
		return value, nil
	case "gpg-agent", "gpg", "gpg2", "openpgp":
		return gpgAgentCredential(value)
	case "ssh-agent", "ssh", "ssh-keyring", "keyring":
		return secretToolCredential(value)
	default:
		return "", fmt.Errorf("unsupported credential reference scheme %q", scheme)
	}
}

func envCredential(name string) (string, error) {
	if name == "" {
		return "", errors.New("empty environment credential name")
	}
	value := os.Getenv(name)
	if value == "" {
		return "", fmt.Errorf("credential environment variable %s is empty or unset", name)
	}
	return value, nil
}

func gpgAgentCredential(cacheKey string) (string, error) {
	if cacheKey == "" {
		return "", errors.New("empty gpg-agent credential key")
	}
	keyHex := strings.ToUpper(hex.EncodeToString([]byte(cacheKey)))
	out, err := exec.Command("gpg-connect-agent", "GET_PASSPHRASE --data "+keyHex+" X dman "+cacheKey, "/bye").Output()
	if err != nil {
		return "", fmt.Errorf("gpg-agent credential lookup failed: %w", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "D ") {
			value, err := url.QueryUnescape(strings.TrimPrefix(line, "D "))
			if err != nil {
				return "", err
			}
			return strings.TrimSpace(value), nil
		}
	}
	return "", errors.New("gpg-agent did not return a credential")
}

func secretToolCredential(name string) (string, error) {
	if name == "" {
		return "", errors.New("empty keyring credential name")
	}
	out, err := exec.Command("secret-tool", "lookup", "application", "dman", "token", name).Output()
	if err != nil {
		return "", fmt.Errorf("keyring credential lookup failed: %w", err)
	}
	value := strings.TrimSpace(string(out))
	if value == "" {
		return "", fmt.Errorf("keyring credential %q is empty or not found", name)
	}
	return value, nil
}
