package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/erga-sh/erga/internal/code"
	"github.com/erga-sh/erga/internal/lock"
)

const (
	configFile              = "config.json"
	unknownConfigKeyMessage = "unknown configuration key"
)

// ErrUnknownConfigKey reports an unsupported key supplied by a caller.
var ErrUnknownConfigKey = errors.New(unknownConfigKeyMessage)

const (
	userName  = "user.name"
	userEmail = "user.email"
	codePath  = "code.path"
)

// Config reads the explicitly configured settings. A missing file represents
// an empty configuration.
func (r *Repository) Config(ctx context.Context) (map[string]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path := filepath.Join(r.dir, configFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	config, err := parseConfig(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return config, nil
}

// GetConfig reads a setting. An unset user identity falls back first to Git
// and then to the operating system user. The bool reports whether a value was
// found, including an explicitly configured empty string.
func (r *Repository) GetConfig(ctx context.Context, key string) (string, bool, error) {
	if err := ValidateConfigKey(key); err != nil {
		return "", false, err
	}
	config, err := r.Config(ctx)
	if err != nil {
		return "", false, err
	}
	value, found := config[key]
	if found || key == codePath {
		return value, found, nil
	}

	value, found, err = code.IdentityConfig(ctx, r.root, config[codePath], key)
	if err != nil && !errors.Is(err, code.ErrGitUnavailable) {
		return "", false, fmt.Errorf("read git configuration for %s: %w", key, err)
	}
	if found {
		return value, true, nil
	}

	value, err = osIdentity(key)
	return value, err == nil, err
}

// SetConfig stores a setting while holding the repository lock. It replaces
// the file after the new contents have been written and closed.
func (r *Repository) SetConfig(ctx context.Context, key, value string) error {
	if err := ValidateConfigKey(key); err != nil {
		return err
	}
	if !utf8.ValidString(value) {
		return fmt.Errorf("%q must be UTF-8", key)
	}
	return r.Locked(ctx, func(ctx context.Context) error {
		config, err := r.Config(ctx)
		if err != nil {
			return err
		}
		config[key] = value
		if err := r.writeConfig(config); err != nil {
			return fmt.Errorf("write config: %w", err)
		}
		return nil
	})
}

func parseConfig(data []byte) (map[string]string, error) {
	if !utf8.Valid(data) {
		return nil, errors.New("invalid JSON: expected UTF-8")
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) {
			return nil, fmt.Errorf("invalid JSON: %w", err)
		}
		return nil, errors.New("config must be a JSON object")
	}
	if raw == nil {
		return nil, errors.New("config must be a JSON object")
	}
	values := make(map[string]string, len(raw))
	for _, key := range slices.Sorted(maps.Keys(raw)) {
		if !knownConfigKey(key) {
			return nil, fmt.Errorf("%s %q", unknownConfigKeyMessage, key)
		}
		var value *string
		if err := json.Unmarshal(raw[key], &value); err != nil || value == nil {
			return nil, fmt.Errorf("%q must be a string", key)
		}
		values[key] = *value
	}
	return values, nil
}

// ValidateConfigKey reports whether key is supported, without opening a repository.
func ValidateConfigKey(key string) error {
	if !knownConfigKey(key) {
		return fmt.Errorf("%w %q", ErrUnknownConfigKey, key)
	}
	return nil
}

func knownConfigKey(key string) bool {
	switch key {
	case userName, userEmail, codePath:
		return true
	default:
		return false
	}
}

func (r *Repository) writeConfig(config map[string]string) error {
	tmp, err := os.CreateTemp(r.dir, "config.json.tmp-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	encoder := json.NewEncoder(tmp)
	encoder.SetIndent("", "  ")
	writeErr := encoder.Encode(config)
	if err := errors.Join(writeErr, tmp.Close()); err != nil {
		return err
	}
	return lock.Retry(func() error { return os.Rename(tmp.Name(), filepath.Join(r.dir, configFile)) })
}

func osIdentity(key string) (string, error) {
	current, err := user.Current()
	if err != nil {
		return "", fmt.Errorf("read operating system user: %w", err)
	}
	if key == userName {
		if current.Name != "" {
			return current.Name, nil
		}
		return current.Username, nil
	}
	username := current.Username
	if _, name, ok := strings.Cut(username, "\\"); ok {
		username = name
	}
	host, err := os.Hostname()
	if err != nil {
		return "", fmt.Errorf("read hostname: %w", err)
	}
	return username + "@" + host, nil
}
