package config

import (
	"bytes"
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
	Home  string       `yaml:"home" json:"home"`
	Track []TrackEntry `yaml:"track,omitempty" json:"track,omitempty"`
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

type ClientToken struct {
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
	Tokens []ClientToken `yaml:"tokens,omitempty" json:"tokens,omitempty"`
}

type StorageConfig struct {
	Mode string `yaml:"mode" json:"mode"`
}

type Config struct {
	Credential   string                `yaml:"credential,omitempty" json:"credential,omitempty"`
	Auth         AuthConfig            `yaml:"auth,omitempty" json:"auth,omitempty"`
	ServerURL    string                `yaml:"server_url,omitempty" json:"server_url,omitempty"`
	Storage      StorageConfig         `yaml:"storage,omitempty" json:"storage,omitempty"`
	GlobalTrack  []TrackEntry          `yaml:"track,omitempty" json:"track,omitempty"`
	Client       ClientConfig          `yaml:"client,omitempty" json:"client,omitempty"`
	Hosts        map[string]HostConfig `yaml:"hosts,omitempty" json:"hosts,omitempty"`
	Users        map[string]User       `yaml:"users,omitempty" json:"users,omitempty"`
	Redis        Redis                 `yaml:"redis,omitempty" json:"redis,omitempty"`
	Maria        Maria                 `yaml:"db,omitempty" json:"db,omitempty"`
	Limits       model.Limits          `yaml:"limits,omitempty" json:"limits,omitempty"`
	Safety       model.Safety          `yaml:"safety,omitempty" json:"safety,omitempty"`
	Backups      model.BackupConfig    `yaml:"backups,omitempty" json:"backups,omitempty"`
	authMu       sync.Mutex
	runtimeToken string
	path         string // loaded from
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
		u.Home = ensureTrailingPathSeparator(h)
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
	c.applyDefaults()
	if c.ServerURL == "" {
		return errors.New("server_url is required")
	}
	if c.Users == nil || len(c.Users) == 0 {
		return errors.New("at least one user must be configured")
	}
	mode := c.StorageMode()
	switch mode {
	case "flatfile", "redis", "mariadb", "flatfile-with-mariadb-backup", "redis-mem":
	default:
		return errors.New("unsupported storage mode: " + mode)
	}
	if mode == "redis" {
		if err := c.validateRedis(); err != nil {
			return err
		}
	}
	if mode == "mariadb" || mode == "flatfile-with-mariadb-backup" {
		if err := c.validateMaria(); err != nil {
			return err
		}
	}
	c.SetStorageMode(mode)

	// validate tracking patterns (global + per-user effective lists)
	globalTrack := c.GlobalTrack
	if len(globalTrack) == 0 {
		globalTrack = DefaultTrackEntries()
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

func (c *Config) applyDefaults() {
	if c.ServerURL == "" {
		c.ServerURL = DefaultServerURL
	}
	if c.Storage.Mode == "" {
		c.Storage.Mode = DefaultStorageMode
	}
	if c.Client.Hostname == "" {
		c.Client.Hostname = "auto"
	}
}

func (c *Config) StorageMode() string {
	return CanonicalStorageMode(c.Storage.Mode)
}

func (c *Config) SetStorageMode(mode string) {
	c.Storage.Mode = CanonicalStorageMode(mode)
}

func CanonicalStorageMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "flatfile":
		return "flatfile"
	case "mariadb":
		return "mariadb"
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
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return nil, err
	}
	c.path = path
	if c.Users == nil {
		c.Users = map[string]User{}
	}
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

func (c *Config) normalizeTracks() {
	c.GlobalTrack = normalizeTrackList(c.GlobalTrack)
	for name, u := range c.Users {
		u.Track = normalizeTrackList(u.Track)
		c.Users[name] = u
	}
}
