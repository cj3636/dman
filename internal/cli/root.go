package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"git.tyss.io/cj3636/dman/internal/config"
	"git.tyss.io/cj3636/dman/internal/logx"
	"github.com/spf13/cobra"
)

var (
	cfgPath           string
	cfg               *config.Config
	logLevel          string
	authTokenOverride string
	operationDryRun   bool
	operationVerbose  bool
)

var rootCmd = &cobra.Command{
	Use:   "dman",
	Short: "Dotfile sync tool (client & server)",
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		if cfg != nil { // already loaded (tests)
			return nil
		}
		if !commandRequiresConfig(cmd) {
			return nil
		}
		loaded, err := config.Load(cfgPath)
		if err != nil {
			return err
		}
		if err := loaded.Validate(); err != nil {
			return err
		}
		if authTokenOverride != "" || commandUsesBearerToken(cmd) {
			if err := loaded.ResolveAuthToken(authTokenOverride); err != nil {
				return err
			}
		}
		cfg = loaded
		return nil
	},
}

func Execute() error {
	rootCmd.PersistentFlags().StringVar(&cfgPath, "config", defaultConfigPath(), "path to config file ("+config.DefaultConfigFileName+")")
	rootCmd.PersistentFlags().StringVar(&logLevel, "log-level", "info", "log level (info|debug)")
	rootCmd.PersistentFlags().StringVar(&authTokenOverride, "token", "", "temporary bearer token override")
	rootCmd.PersistentFlags().BoolVar(&operationDryRun, "dry-run", false, "plan mutating operations without executing")
	rootCmd.PersistentFlags().BoolVar(&operationVerbose, "verbose", false, "show detailed operation output")
	// register subcommands
	rootCmd.AddCommand(initCmd)
	rootCmd.AddCommand(statusCmd)
	rootCmd.AddCommand(compareCmd)
	rootCmd.AddCommand(publishCmd)
	rootCmd.AddCommand(installCmd)
	rootCmd.AddCommand(uploadCmd)
	rootCmd.AddCommand(downloadCmd)
	rootCmd.AddCommand(loginCmd)
	rootCmd.AddCommand(logoutCmd)
	rootCmd.AddCommand(tokenCmd)
	rootCmd.AddCommand(storageCmd)
	rootCmd.AddCommand(serveCmd)
	rootCmd.AddCommand(backupCmd)
	rootCmd.AddCommand(archiveCmd)
	rootCmd.AddCommand(configCmd)
	rootCmd.AddCommand(verifyCmd)
	rootCmd.AddCommand(versionCmd)
	return rootCmd.Execute()
}

func mustLogger() *logx.Logger { return logx.New() }

func defaultConfigPath() string {
	// search current dir then home
	pwd, _ := os.Getwd()
	cand := filepath.Join(pwd, config.DefaultConfigFileName)
	if _, err := os.Stat(cand); err == nil {
		return cand
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, config.DefaultConfigFileName)
}

func requireConfig() (*config.Config, error) {
	if cfg == nil {
		return nil, fmt.Errorf("config not loaded")
	}
	return cfg, nil
}

func commandRequiresConfig(cmd *cobra.Command) bool {
	for c := cmd; c != nil; c = c.Parent() {
		switch c.Name() {
		case "init", "version", "help", "example":
			return false
		}
	}
	return true
}

func commandUsesBearerToken(cmd *cobra.Command) bool {
	for c := cmd; c != nil; c = c.Parent() {
		switch c.Name() {
		case "status", "compare", "publish", "install", "upload", "download", "serve", "backup", "verify":
			return true
		}
	}
	return false
}
