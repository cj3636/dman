package config

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"git.tyss.io/cj3636/dman/pkg/model"
)

const (
	DefaultConfigFileName = "dman.yaml"
	DefaultServerHost     = "localhost"
	DefaultServerPort     = "7099"
	DefaultListenAddr     = ":" + DefaultServerPort
	DefaultServerURL      = "http://" + DefaultServerHost + ":" + DefaultServerPort
	DefaultStorageMode    = "flatfile"
	DefaultCredentialEnv  = "DMAN_AUTH_TOKEN"
	DefaultCredential     = "env:" + DefaultCredentialEnv
)

var defaultTrack = []string{
	".agent",
	".bash_aliases",
	".bashrc",
	".colors",
	".dircolors",
	".gitconfig",
	".config/",
	".nano/",
	".nanoh/",
	".nanorc",
	".oh-my-zsh/",
	".profile",
	".ssh/",
	".secrets",
	".selected_editor",
	".tmux.conf",
	".trashrc",
	".vimrc",
	".wakeonlan/",
	".zshenv",
	".zshrc",
	".zprofile",
	".zlogin",
	".zlogout",
}

func DefaultTrack() []string {
	return append([]string(nil), defaultTrack...)
}

func DefaultTrackEntries() []TrackEntry {
	return TrackEntries(DefaultTrack())
}

func DefaultUsers() map[string]User {
	name := defaultUserName()
	home := defaultUserHome()
	if name == "" {
		name = "user"
	}
	if home == "" {
		home = "/home/" + name + "/"
	}
	return map[string]User{
		name: {Home: ensureTrailingPathSeparator(home)},
	}
}

func DefaultUserNames() []string {
	users := DefaultUsers()
	names := make([]string, 0, len(users))
	for name := range users {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func DefaultConfig() *Config {
	return &Config{
		ServerURL:   DefaultServerURL,
		Credential:  DefaultCredential,
		Storage:     StorageConfig{Mode: DefaultStorageMode},
		GlobalTrack: DefaultTrackEntries(),
		Client:      ClientConfig{Hostname: "auto"},
		Users:       DefaultUsers(),
		Safety:      DefaultSafety(),
	}
}

func DefaultSafety() model.Safety {
	return model.Safety{
		Enabled: true,
		Warn: model.SafetyThresholds{
			MaxChangePercentage: 25,
			MaxDeletePercentage: 15,
		},
		Refuse: model.SafetyThresholds{
			MaxChangePercentage: 50,
			MaxDeletePercentage: 30,
		},
	}
}

func LiteralCredential(token string) string {
	return "literal:" + token
}

func HomeForUser(name string) string {
	if name == "root" {
		return "/root/"
	}
	return "/home/" + name + "/"
}

func defaultUserName() string {
	for _, key := range []string{"USER", "USERNAME"} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			return value
		}
	}
	home := defaultUserHome()
	if home == "" {
		return ""
	}
	return filepath.Base(filepath.Clean(home))
}

func defaultUserHome() string {
	home, err := os.UserHomeDir()
	if err == nil {
		return home
	}
	return ""
}

func ensureTrailingPathSeparator(path string) string {
	if path == "" || strings.HasSuffix(path, string(os.PathSeparator)) || strings.HasSuffix(path, "/") {
		return path
	}
	return path + string(os.PathSeparator)
}
