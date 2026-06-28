package config

import (
	"errors"

	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"git.tyss.io/cj3636/dman/pkg/model"

	"gopkg.in/yaml.v3"
)

type User struct {
	Home        string       `yaml:"home" json:"home"`
	Track       []TrackEntry `yaml:"track" json:"track"`
	LegacyTrack []string     `yaml:"include,omitempty" json:"-"`
}

// Redis configuration.
type Redis struct {
	Addr            string `yaml:"addr" json:"addr"` // host:port for TCP
	Socket          string `yaml:"socket" json:"socket"`
	Username        string `yaml:"username" json:"username"`
	Password        string `yaml:"password" json:"password"`
	DB              int    `yaml:"db" json:"db"`
	TLS             bool   `yaml:"tls" json:"tls"`
	TLSCA           string `yaml:"tls_ca" json:"tls_ca"`
	TLSInsecureSkip bool   `yaml:"tls_insecure_skip_verify" json:"tls_insecure_skip_verify"`
	TLSServerName   string `yaml:"tls_server_name" json:"tls_server_name"`
}

// MariaDB configuration.
type Maria struct {
	Addr            string `yaml:"addr" json:"addr"` // host:port
	Socket          string `yaml:"socket" json:"socket"`
	DB              string `yaml:"db" json:"db"`
	User            string `yaml:"user" json:"user"`
	Password        string `yaml:"password" json:"password"`
	Credential      string `yaml:"credential" json:"credential"`
	TLS             bool   `yaml:"tls" json:"tls"`
	TLSCA           string `yaml:"tls_ca" json:"tls_ca"`
	TLSCert         string `yaml:"tls_cert" json:"tls_cert"`
	TLSKey          string `yaml:"tls_key" json:"tls_key"`
	TLSInsecureSkip bool   `yaml:"tls_insecure_skip_verify" json:"tls_insecure_skip_verify"`
	TLSServerName   string `yaml:"tls_server_name" json:"tls_server_name"`
}

type AuthToken struct {
	ClientID  string   `yaml:"client_id" json:"client_id"`
	TokenID   string   `yaml:"token_id" json:"token_id"`
	Hash      string   `yaml:"hash" json:"hash"`
	Scopes    []string `yaml:"scopes" json:"scopes"`
	CreatedAt string   `yaml:"created_at,omitempty" json:"created_at,omitempty"`
	ExpiresAt string   `yaml:"expires_at,omitempty" json:"expires_at,omitempty"`
	LastUsed  string   `yaml:"last_used,omitempty" json:"last_used,omitempty"`
	Revoked   bool     `yaml:"revoked,omitempty" json:"revoked,omitempty"`
}

type AuthConfig struct {
	Tokens []AuthToken `yaml:"tokens" json:"tokens"`
}

type StorageConfig struct {
	Mode string `yaml:"mode" json:"mode"`
}

type Config struct {
	AuthToken     string                `yaml:"auth_token" json:"auth_token"`
	Credential    string                `yaml:"credential" json:"credential"`
	Auth          AuthConfig            `yaml:"auth" json:"auth"`
	ServerURL     string                `yaml:"server_url" json:"server_url"`
	StorageDriver string                `yaml:"storage_driver" json:"storage_driver"`
	Storage       StorageConfig         `yaml:"storage" json:"storage"`
	GlobalTrack   []TrackEntry          `yaml:"track" json:"track"`
	LegacyTrack   []string              `yaml:"include,omitempty" json:"-"`
	Client        ClientConfig          `yaml:"client" json:"client"`
	Hosts         map[string]HostConfig `yaml:"hosts" json:"hosts"`
	Users         map[string]User       `yaml:"users" json:"users"`
	Redis         Redis                 `yaml:"redis" json:"redis"`
	Maria         Maria                 `yaml:"db" json:"db"`
	Limits        model.Limits          `yaml:"limits" json:"limits"`
	Safety        model.Safety          `yaml:"safety" json:"safety"`
	Backups       model.BackupConfig    `yaml:"backups" json:"backups"`
	authMu        sync.Mutex
	runtimeToken  string
	path          string // loaded from
}

func (c *Config) UserNames() []string {
	var names []string
	for k := range c.Users {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

func (c *Config) UsersList() []model.UserSpec {
	_, _, activeTags := ResolveHost(c.Client, c.Hosts)
	var out []model.UserSpec
	for name, u := range c.Users {
		inc := effectiveTrack(u.Track, c.GlobalTrack)
		filtered := FilterTrackByTags(inc, activeTags)
		out = append(out, model.UserSpec{Name: name, Home: u.Home, Track: filtered})
	}
	return out
}

func (c *Config) expand() {
	home, _ := os.UserHomeDir()
	for k, u := range c.Users {
		h := u.Home
		if strings.HasPrefix(h, "~") {
			if h == "~" || strings.HasPrefix(h, "~/") {
				h = filepath.Join(home, strings.TrimPrefix(h, "~/")) + string(os.PathSeparator)
			}
		}
		h = os.ExpandEnv(h)
		if !strings.HasSuffix(h, string(os.PathSeparator)) {
			h += string(os.PathSeparator)
		}
		u.Home = h
		c.Users[k] = u
	}
}

func (c *Config) validateRedis() error {
	if c.Redis.Socket == "" && c.Redis.Addr == "" {
		c.Redis.Addr = "127.0.0.1:6379" // sensible default
	}
	if c.Redis.Socket != "" && c.Redis.Addr != "" {
		return errors.New("redis.socket and redis.addr are mutually exclusive")
	}
	return nil
}

func (c *Config) validateMaria() error {
	if c.Maria.DB == "" {
		return errors.New("db.db required for MariaDB storage")
	}
	if c.Maria.User == "" {
		return errors.New("db.user required for MariaDB storage")
	}
	if c.Maria.Socket == "" && c.Maria.Addr == "" {
		c.Maria.Addr = "127.0.0.1:3306" // sensible default
	}
	if c.Maria.Socket != "" && c.Maria.Addr != "" {
		return errors.New("db.socket and db.addr are mutually exclusive")
	}
	return nil
}

func (c *Config) Validate() error {
	if c.ServerURL == "" {
		return errors.New("server_url is required")
	}
	if c.Users == nil || len(c.Users) == 0 {
		return errors.New("at least one user must be configured")
	}
	if c.Storage.Mode != "" {
		c.StorageDriver = c.Storage.Mode
	}
	if c.StorageDriver == "" {
		c.StorageDriver = "flatfile"
	}
	c.StorageDriver = canonicalStorageMode(c.StorageDriver)
	switch c.StorageDriver {
	case "flatfile", "redis", "mariadb-primary", "flatfile-with-mariadb-backup", "redis-mem":
	default:
		return errors.New("unsupported storage mode: " + c.StorageDriver)
	}
	if c.StorageDriver == "redis" {
		if err := c.validateRedis(); err != nil {
			return err
		}
	}
	if c.StorageDriver == "mariadb-primary" || c.StorageDriver == "flatfile-with-mariadb-backup" {
		if err := c.validateMaria(); err != nil {
			return err
		}
	}
	c.Storage.Mode = c.StorageDriver

	// validate tracking patterns (global + per-user effective lists)
	globalTrack := c.GlobalTrack
	if len(globalTrack) == 0 {
		globalTrack = buildTrackEntryList(DefaultTrack)
	}
	if err := validateTrackList(globalTrack, "global track list"); err != nil {
		return err
	}
	c.GlobalTrack = globalTrack
	for name, u := range c.Users {
		if u.Home == "" {
			return errors.New("user " + name + " requires home path")
		}
		list := effectiveTrack(u.Track, c.GlobalTrack)
		if err := validateTrackList(list, "user "+name+" track list"); err != nil {
			return err
		}
	}
	return nil
}

func canonicalStorageMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "disk", "flatfile":
		return "flatfile"
	case "maria", "mariadb", "mysql", "mariadb-primary":
		return "mariadb-primary"
	default:
		return strings.ToLower(strings.TrimSpace(mode))
	}
}

func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Config
	if err := yaml.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	c.path = path
	if c.Users == nil {
		c.Users = map[string]User{}
	}
	c.migrateLegacyIncludes()
	c.normalizeTracks()
	c.expand()
	return &c, nil
}

func Save(c *Config, path string) error {
	if path == "" {
		path = c.path
	}
	if path == "" {
		return errors.New("no path for config")
	}
	b, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, b, fs.FileMode(0o600))
}

func (c *Config) migrateLegacyIncludes() {
	// merge legacy include keys into track lists for backwards compatibility
	if len(c.LegacyTrack) > 0 {
		c.GlobalTrack = append(c.GlobalTrack, buildTrackEntryList(c.LegacyTrack)...)
	}
	c.LegacyTrack = nil
	for name, u := range c.Users {
		if len(u.LegacyTrack) > 0 {
			u.Track = append(u.Track, buildTrackEntryList(u.LegacyTrack)...)
		}
		u.LegacyTrack = nil
		c.Users[name] = u
	}
}

func (c *Config) normalizeTracks() {
	c.GlobalTrack = normalizeTrackList(c.GlobalTrack)
	for name, u := range c.Users {
		u.Track = normalizeTrackList(u.Track)
		c.Users[name] = u
	}
}
