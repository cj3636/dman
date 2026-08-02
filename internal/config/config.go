package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"git.tyss.io/cj3636/dman/internal/pathutil"
	"git.tyss.io/cj3636/dman/internal/transfer"
	"gopkg.in/yaml.v3"
)

var (
	hostLabelPattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
)

const maxConfigSize = 1 << 20

// Duration is a positive, human-readable Go duration in YAML, such as "2m".
type Duration time.Duration

func (d Duration) Duration() time.Duration {
	return time.Duration(d)
}

func (d Duration) String() string {
	value := time.Duration(d)
	for _, unit := range []struct {
		duration time.Duration
		suffix   string
	}{
		{time.Hour, "h"},
		{time.Minute, "m"},
		{time.Second, "s"},
		{time.Millisecond, "ms"},
	} {
		if value >= unit.duration && value%unit.duration == 0 {
			return strconv.FormatInt(int64(value/unit.duration), 10) + unit.suffix
		}
	}
	return value.String()
}

func (d *Duration) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode {
		return errors.New("duration must be a string such as 2m")
	}
	parsed, err := time.ParseDuration(node.Value)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", node.Value, err)
	}
	if parsed <= 0 {
		return errors.New("duration must be greater than zero")
	}
	*d = Duration(parsed)
	return nil
}

func (d Duration) MarshalYAML() (any, error) {
	if d <= 0 {
		return nil, errors.New("duration must be greater than zero")
	}
	return d.String(), nil
}

type User struct {
	Home  string   `yaml:"home"`
	Paths []string `yaml:"paths"`
}

// NamedUser is the deterministic runtime form of a configured user.
type NamedUser struct {
	Name  string
	Home  string
	Paths []string
}

type Config struct {
	ServerURL        string          `yaml:"server_url"`
	Listen           string          `yaml:"listen"`
	DataDir          string          `yaml:"data_dir"`
	Token            string          `yaml:"token"`
	Timeout          Duration        `yaml:"timeout"`
	MaxFileSize      int64           `yaml:"max_file_size"`
	MaxOperationSize int64           `yaml:"max_operation_size"`
	Users            map[string]User `yaml:"users"`
}

// UserList returns configured users in stable name order and does not expose
// the configuration's mutable path slices.
func (c *Config) UserList() []NamedUser {
	if c == nil {
		return nil
	}
	names := make([]string, 0, len(c.Users))
	for name := range c.Users {
		names = append(names, name)
	}
	sort.Strings(names)

	users := make([]NamedUser, 0, len(names))
	for _, name := range names {
		user := c.Users[name]
		users = append(users, NamedUser{
			Name:  name,
			Home:  user.Home,
			Paths: append([]string(nil), user.Paths...),
		})
	}
	return users
}

// Load strictly decodes, defaults, normalizes, and validates one YAML document.
func Load(fileName string) (*Config, error) {
	contents, info, err := readStableConfigFile(fileName)
	if err != nil {
		return nil, err
	}

	decoder := yaml.NewDecoder(bytes.NewReader(contents))
	decoder.KnownFields(true)

	var cfg Config
	if err := decoder.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("decode config: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return nil, errors.New("decode config: multiple YAML documents are not allowed")
		}
		return nil, fmt.Errorf("decode config: trailing YAML document: %w", err)
	}

	presentFields, err := topLevelFields(contents)
	if err != nil {
		return nil, fmt.Errorf("inspect config fields: %w", err)
	}
	cfg.applyDefaults(presentFields)
	if err := cfg.validateStatic(); err != nil {
		return nil, err
	}
	if err := validateConfigFilePermissions(info, !strings.HasPrefix(cfg.Token, "env:")); err != nil {
		return nil, err
	}
	if err := cfg.validateUsers(false); err != nil {
		return nil, err
	}

	absoluteConfigPath, err := filepath.Abs(fileName)
	if err != nil {
		return nil, fmt.Errorf("resolve config path: %w", err)
	}
	if err := cfg.resolvePaths(filepath.Dir(absoluteConfigPath)); err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func readStableConfigFile(fileName string) ([]byte, os.FileInfo, error) {
	before, err := os.Lstat(fileName)
	if err != nil {
		return nil, nil, fmt.Errorf("inspect config: %w", err)
	}
	if before.Mode()&os.ModeSymlink != 0 {
		return nil, nil, errors.New("config file must not be a symbolic link")
	}
	if !before.Mode().IsRegular() {
		return nil, nil, errors.New("config file must be a regular file")
	}

	file, err := os.Open(fileName)
	if err != nil {
		return nil, nil, fmt.Errorf("open config: %w", err)
	}
	opened, statErr := file.Stat()
	if statErr != nil {
		return nil, nil, fmt.Errorf("inspect opened config: %w", errors.Join(statErr, file.Close()))
	}
	if !opened.Mode().IsRegular() || !os.SameFile(before, opened) {
		return nil, nil, errors.Join(errors.New("config file changed while it was being opened"), file.Close())
	}
	if err := validateConfigFilePermissions(opened, false); err != nil {
		return nil, nil, errors.Join(err, file.Close())
	}

	contents, readErr := io.ReadAll(io.LimitReader(file, maxConfigSize+1))
	closeErr := file.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return nil, nil, fmt.Errorf("read config: %w", err)
	}
	if len(contents) > maxConfigSize {
		return nil, nil, fmt.Errorf("config file exceeds %d bytes", maxConfigSize)
	}

	after, err := os.Lstat(fileName)
	if err != nil {
		return nil, nil, fmt.Errorf("reinspect config: %w", err)
	}
	if after.Mode()&os.ModeSymlink != 0 || !after.Mode().IsRegular() ||
		!os.SameFile(opened, after) || opened.Size() != after.Size() ||
		opened.Mode() != after.Mode() || !opened.ModTime().Equal(after.ModTime()) {
		return nil, nil, errors.New("config file changed while it was being read")
	}
	if err := validateConfigFilePermissions(after, false); err != nil {
		return nil, nil, err
	}
	return contents, after, nil
}

func topLevelFields(contents []byte) (map[string]struct{}, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(contents))
	var document yaml.Node
	if err := decoder.Decode(&document); err != nil {
		return nil, err
	}
	fields := map[string]struct{}{}
	if len(document.Content) == 0 {
		return fields, nil
	}
	root := document.Content[0]
	if root.Kind != yaml.MappingNode {
		return fields, errors.New("configuration document must be a mapping")
	}
	for index := 0; index+1 < len(root.Content); index += 2 {
		fields[root.Content[index].Value] = struct{}{}
	}
	return fields, nil
}

// Validate validates a fully defaulted and path-resolved configuration.
func (c *Config) Validate() error {
	if c == nil {
		return errors.New("config is nil")
	}
	if err := c.validateStatic(); err != nil {
		return err
	}
	if !filepath.IsAbs(c.DataDir) {
		return errors.New("data_dir must be absolute after configuration resolution")
	}
	return c.validateUsers(true)
}

func (c *Config) validateStatic() error {
	if err := validateServerURL(c.ServerURL); err != nil {
		return err
	}
	if err := validateListen(c.Listen); err != nil {
		return err
	}
	if strings.TrimSpace(c.DataDir) == "" {
		return errors.New("data_dir must not be empty")
	}
	if strings.TrimSpace(c.DataDir) != c.DataDir {
		return errors.New("data_dir must not have leading or trailing whitespace")
	}
	if strings.ContainsRune(c.DataDir, '\x00') {
		return errors.New("data_dir must not contain NUL")
	}
	if err := validateTokenReference(c.Token); err != nil {
		return fmt.Errorf("token: %w", err)
	}
	if c.Timeout <= 0 {
		return errors.New("timeout must be greater than zero")
	}
	if c.MaxFileSize <= 0 {
		return errors.New("max_file_size must be greater than zero")
	}
	if c.MaxFileSize > transfer.MaxCanonicalFileSize {
		return fmt.Errorf("max_file_size must not exceed canonical transfer limit %d", transfer.MaxCanonicalFileSize)
	}
	if c.MaxOperationSize <= 0 {
		return errors.New("max_operation_size must be greater than zero")
	}
	if c.MaxOperationSize < transfer.MinCanonicalOperationSize {
		return fmt.Errorf("max_operation_size must be at least %d bytes for a canonical transfer envelope", transfer.MinCanonicalOperationSize)
	}
	if c.MaxOperationSize == math.MaxInt64 {
		return errors.New("max_operation_size must be less than the maximum int64 value")
	}
	if c.MaxFileSize > c.MaxOperationSize {
		return errors.New("max_file_size must not exceed max_operation_size")
	}
	return nil
}

func (c *Config) validateUsers(requireAbsoluteHome bool) error {
	if len(c.Users) == 0 {
		return errors.New("at least one user must be configured")
	}

	names := make([]string, 0, len(c.Users))
	for name := range c.Users {
		names = append(names, name)
	}
	sort.Strings(names)

	foldedNames := make(map[string]string, len(names))
	for _, name := range names {
		if err := pathutil.ValidateUser(name); err != nil {
			return fmt.Errorf("user %q has an unsafe name: %w", name, err)
		}
		folded := strings.ToLower(name)
		if previous, exists := foldedNames[folded]; exists {
			return fmt.Errorf("users %q and %q differ only by case", previous, name)
		}
		foldedNames[folded] = name

		user := c.Users[name]
		if strings.TrimSpace(user.Home) == "" {
			return fmt.Errorf("user %q home must not be empty", name)
		}
		if strings.TrimSpace(user.Home) != user.Home {
			return fmt.Errorf("user %q home must not have leading or trailing whitespace", name)
		}
		if strings.ContainsRune(user.Home, '\x00') {
			return fmt.Errorf("user %q home must not contain NUL", name)
		}
		if strings.HasPrefix(user.Home, "~") && user.Home != "~" && !strings.HasPrefix(user.Home, "~/") {
			return fmt.Errorf("user %q home uses unsupported tilde syntax", name)
		}
		if requireAbsoluteHome && !filepath.IsAbs(user.Home) {
			return fmt.Errorf("user %q home must be absolute", name)
		}
		if err := validatePaths(name, user.Paths); err != nil {
			return err
		}
	}
	return nil
}

func (c *Config) resolvePaths(configDir string) error {
	dataDir := filepath.FromSlash(c.DataDir)
	if !filepath.IsAbs(dataDir) {
		dataDir = filepath.Join(configDir, dataDir)
	}
	absoluteDataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return fmt.Errorf("resolve data_dir: %w", err)
	}
	c.DataDir = filepath.Clean(absoluteDataDir)

	currentHome, homeErr := os.UserHomeDir()
	for name, user := range c.Users {
		home := user.Home
		switch {
		case home == "~":
			if homeErr != nil || currentHome == "" {
				return fmt.Errorf("resolve user %q home: current home is unavailable", name)
			}
			home = currentHome
		case strings.HasPrefix(home, "~/"):
			if homeErr != nil || currentHome == "" {
				return fmt.Errorf("resolve user %q home: current home is unavailable", name)
			}
			home = filepath.Join(currentHome, filepath.FromSlash(strings.TrimPrefix(home, "~/")))
		default:
			home = filepath.FromSlash(home)
			if !filepath.IsAbs(home) {
				home = filepath.Join(configDir, home)
			}
		}

		absoluteHome, err := filepath.Abs(home)
		if err != nil {
			return fmt.Errorf("resolve user %q home: %w", name, err)
		}
		user.Home = filepath.Clean(absoluteHome)
		c.Users[name] = user
	}
	return nil
}

func validateServerURL(value string) error {
	if err := transfer.ValidateServerURL(value); err != nil {
		return fmt.Errorf("server_url: %w", err)
	}
	return nil
}

func validateListen(value string) error {
	if value == "" || strings.TrimSpace(value) != value {
		return errors.New("listen must be a nonempty host:port without surrounding whitespace")
	}
	host, port, err := net.SplitHostPort(value)
	if err != nil {
		return fmt.Errorf("listen must be a valid host:port: %w", err)
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return errors.New("listen port must be between 1 and 65535")
	}
	if host == "" || net.ParseIP(host) != nil {
		return nil
	}
	if len(host) > 253 {
		return errors.New("listen host is too long")
	}
	for _, label := range strings.Split(host, ".") {
		if !hostLabelPattern.MatchString(label) {
			return fmt.Errorf("listen host %q is invalid", host)
		}
	}
	return nil
}

func validatePaths(userName string, patterns []string) error {
	if len(patterns) == 0 {
		return fmt.Errorf("user %q must configure at least one path", userName)
	}
	seen := make(map[string]struct{}, len(patterns))
	hasInclude := false
	for index, raw := range patterns {
		if err := pathutil.ValidatePattern(raw); err != nil {
			return fmt.Errorf("user %q path %d: %w", userName, index, err)
		}
		if _, exists := seen[raw]; exists {
			return fmt.Errorf("user %q path %q is duplicated", userName, raw)
		}
		seen[raw] = struct{}{}
		if !pathutil.IsExclusion(raw) {
			hasInclude = true
		}
	}
	if !hasInclude {
		return fmt.Errorf("user %q paths must contain at least one inclusion", userName)
	}
	return nil
}
