package config

import "time"

const (
	DefaultServerURL                 = "http://127.0.0.1:7099"
	DefaultListen                    = "127.0.0.1:7099"
	DefaultDataDir                   = "data"
	DefaultToken                     = "env:DMAN_TOKEN"
	DefaultTimeout          Duration = Duration(2 * time.Minute)
	DefaultMaxFileSize      int64    = 256 << 20
	DefaultMaxOperationSize int64    = 1 << 30
)

func DefaultConfig() *Config {
	return &Config{
		ServerURL:        DefaultServerURL,
		Listen:           DefaultListen,
		DataDir:          DefaultDataDir,
		Token:            DefaultToken,
		Timeout:          DefaultTimeout,
		MaxFileSize:      DefaultMaxFileSize,
		MaxOperationSize: DefaultMaxOperationSize,
		Users:            map[string]User{},
	}
}

func (c *Config) applyDefaults(present map[string]struct{}) {
	defaults := DefaultConfig()
	if _, exists := present["server_url"]; !exists {
		c.ServerURL = defaults.ServerURL
	}
	if _, exists := present["listen"]; !exists {
		c.Listen = defaults.Listen
	}
	if _, exists := present["data_dir"]; !exists {
		c.DataDir = defaults.DataDir
	}
	if _, exists := present["token"]; !exists {
		c.Token = defaults.Token
	}
	if _, exists := present["timeout"]; !exists {
		c.Timeout = defaults.Timeout
	}
	if _, exists := present["max_file_size"]; !exists {
		c.MaxFileSize = defaults.MaxFileSize
	}
	if _, exists := present["max_operation_size"]; !exists {
		c.MaxOperationSize = defaults.MaxOperationSize
	}
}
