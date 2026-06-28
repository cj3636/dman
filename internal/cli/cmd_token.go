package cli

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"git.tyss.io/cj3636/dman/internal/auth"
	"git.tyss.io/cj3636/dman/internal/config"
	"github.com/spf13/cobra"
)

var tokenCmd = &cobra.Command{
	Use:   "token",
	Short: "Manage named client tokens in the local server config",
}

var tokenCreateCmd = &cobra.Command{
	Use:   "create <client-id>",
	Short: "Create a hashed named client token",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := requireConfig()
		if err != nil {
			return err
		}
		tokenID, _ := cmd.Flags().GetString("id")
		scopesValue, _ := cmd.Flags().GetString("scopes")
		ttlValue, _ := cmd.Flags().GetString("ttl")
		if tokenID == "" {
			tokenID = "tok-" + time.Now().UTC().Format("20060102150405")
		}
		if findToken(c, tokenID) >= 0 {
			return fmt.Errorf("token id %q already exists", tokenID)
		}
		token, err := newTokenSecret()
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		entry := config.ClientToken{
			ClientID:  args[0],
			TokenID:   tokenID,
			Hash:      auth.HashToken(token),
			Scopes:    parseScopes(scopesValue),
			CreatedAt: now.Format(time.RFC3339),
		}
		if ttlValue != "" {
			ttl, err := time.ParseDuration(ttlValue)
			if err != nil {
				return err
			}
			entry.ExpiresAt = now.Add(ttl).Format(time.RFC3339)
		}
		c.Auth.Tokens = append(c.Auth.Tokens, entry)
		if err := config.Save(c, cfgPath); err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "client_id: %s\n", entry.ClientID)
		fmt.Fprintf(cmd.OutOrStdout(), "token_id: %s\n", entry.TokenID)
		fmt.Fprintf(cmd.OutOrStdout(), "scopes: %s\n", strings.Join(entry.Scopes, ","))
		fmt.Fprintf(cmd.OutOrStdout(), "token: %s\n", token)
		fmt.Fprintln(cmd.OutOrStdout(), "Store this token now; only its SHA-256 hash was saved.")
		return nil
	},
}

var tokenListCmd = &cobra.Command{
	Use:   "list",
	Short: "List configured client token metadata",
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := requireConfig()
		if err != nil {
			return err
		}
		for _, t := range c.Auth.Tokens {
			state := "active"
			if t.Revoked {
				state = "revoked"
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\t%s\t%s", t.TokenID, t.ClientID, strings.Join(t.Scopes, ","), state)
			if t.ExpiresAt != "" {
				fmt.Fprintf(cmd.OutOrStdout(), "\texpires=%s", t.ExpiresAt)
			}
			if t.LastUsed != "" {
				fmt.Fprintf(cmd.OutOrStdout(), "\tlast_used=%s", t.LastUsed)
			}
			fmt.Fprintln(cmd.OutOrStdout())
		}
		return nil
	},
}

var tokenRevokeCmd = &cobra.Command{
	Use:   "revoke <token-id>",
	Short: "Revoke a configured token",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := requireConfig()
		if err != nil {
			return err
		}
		idx := findToken(c, args[0])
		if idx < 0 {
			return fmt.Errorf("token id %q not found", args[0])
		}
		c.Auth.Tokens[idx].Revoked = true
		if err := config.Save(c, cfgPath); err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "revoked %s\n", args[0])
		return nil
	},
}

var tokenRotateCmd = &cobra.Command{
	Use:   "rotate <token-id>",
	Short: "Revoke a token and create a replacement for the same client",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := requireConfig()
		if err != nil {
			return err
		}
		idx := findToken(c, args[0])
		if idx < 0 {
			return fmt.Errorf("token id %q not found", args[0])
		}
		old := c.Auth.Tokens[idx]
		c.Auth.Tokens[idx].Revoked = true
		token, err := newTokenSecret()
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		newID := args[0] + "-rotated-" + now.Format("20060102150405")
		c.Auth.Tokens = append(c.Auth.Tokens, config.ClientToken{
			ClientID:  old.ClientID,
			TokenID:   newID,
			Hash:      auth.HashToken(token),
			Scopes:    old.Scopes,
			CreatedAt: now.Format(time.RFC3339),
			ExpiresAt: old.ExpiresAt,
		})
		if err := config.Save(c, cfgPath); err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "revoked: %s\n", args[0])
		fmt.Fprintf(cmd.OutOrStdout(), "token_id: %s\n", newID)
		fmt.Fprintf(cmd.OutOrStdout(), "token: %s\n", token)
		fmt.Fprintln(cmd.OutOrStdout(), "Store this token now; only its SHA-256 hash was saved.")
		return nil
	},
}

func init() {
	tokenCreateCmd.Flags().String("id", "", "token id to store in config")
	tokenCreateCmd.Flags().String("scopes", "read,publish,install", "comma-separated scopes")
	tokenCreateCmd.Flags().String("ttl", "", "optional token lifetime such as 720h")
	tokenCmd.AddCommand(tokenCreateCmd, tokenListCmd, tokenRevokeCmd, tokenRotateCmd)
}

func newTokenSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func parseScopes(value string) []string {
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(strings.ToLower(p))
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func findToken(c *config.Config, tokenID string) int {
	for i, t := range c.Auth.Tokens {
		if t.TokenID == tokenID {
			return i
		}
	}
	return -1
}
