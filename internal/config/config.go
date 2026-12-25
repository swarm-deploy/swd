// Package config stores non-secret connection settings and conversation pointers.
package config

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/sys/unix"
)

// Profile describes one named installation.
type Profile struct {
	// URL is the normalized installation URL including its path prefix.
	URL string `yaml:"url"`
	// Auth selects the authentication mode.
	Auth string `yaml:"auth"`
	// Provider selects the login protocol.
	Provider string `yaml:"provider"`
	// Credential identifies a generation of this profile's OS keyring item.
	Credential string `yaml:"credential,omitempty"`
	// LastChat is local to this login.
	LastChat string `yaml:"last_chat,omitempty"`
}

// Config is a snapshot of the local settings.
type Config struct {
	// Current is the persistent default context.
	Current string `yaml:"current"`
	// Contexts maps display names to connections.
	Contexts map[string]Profile `yaml:"contexts"`
}

// Names returns context names in display order.
func (c Config) Names() []string {
	names := make([]string, 0, len(c.Contexts))
	for name := range c.Contexts {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// Resolve uses only an explicit name or the saved default.
func (c Config) Resolve(name string) (string, Profile, error) {
	if name == "" {
		name = c.Current
	}
	if name == "" {
		return "", Profile{}, errors.New("no context selected; use swd context use NAME or swd login --context NAME")
	}
	p, ok := c.Contexts[name]
	if !ok {
		return "", Profile{}, errors.New("unknown context; check swd context list")
	}
	return name, p, nil
}

var validName = regexp.MustCompile(`^[\pL\pN_][\pL\pN_.-]*$`)

// ValidateName rejects ambiguous context names.
func ValidateName(name string) error {
	if !validName.MatchString(name) {
		return errors.New("use --context NAME with letters, digits, underscores, dots or hyphens")
	}
	return nil
}

// Normalize validates the installation root before it can receive credentials.
func Normalize(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		strings.ContainsAny(raw, "?#\\") || strings.ContainsAny(u.Path, "\r\n\t\\") {
		return "", errors.New("expected an absolute HTTPS installation URL without user info, query or fragment")
	}
	u.Host = strings.TrimSuffix(strings.ToLower(u.Host), ":443")
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = strings.TrimRight(u.RawPath, "/")
	return u.String(), nil
}

// Store serializes read-modify-write transactions across CLI processes.
type Store struct{ path string }

// NewStore locates config.yaml under XDG_CONFIG_HOME or ~/.config.
func NewStore() (*Store, error) {
	root := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(root) {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, errors.New("cannot locate home directory")
		}
		root = filepath.Join(home, ".config")
	}
	return &Store{path: filepath.Join(root, "swd", "config.yaml")}, nil
}

// Read returns an independent snapshot. Writers publish by atomic rename.
func (s *Store) Read() (Config, error) {
	c := Config{Contexts: map[string]Profile{}}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return Config{}, errors.New("cannot read swd config")
	}
	invalid := errors.New("invalid swd config.yaml")
	if yaml.Unmarshal(data, &c) != nil || c.Contexts == nil {
		return Config{}, invalid
	}
	if c.Current != "" {
		if _, ok := c.Contexts[c.Current]; !ok {
			return Config{}, invalid
		}
	}
	for name, p := range c.Contexts {
		normalized, err := Normalize(p.URL)
		if ValidateName(name) != nil || err != nil || normalized != p.URL ||
			!validName.MatchString(p.Auth) || !validName.MatchString(p.Provider) {
			return Config{}, invalid
		}
	}
	return c, nil
}

// Update locks a stable sibling file and edits the latest snapshot.
func (s *Store) Update(ctx context.Context, edit func(*Config) error) error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return errors.New("cannot create swd config directory")
	}
	lock, err := os.OpenFile(s.path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return errors.New("cannot open swd config lock")
	}
	defer func() { _ = lock.Close() }()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			return errors.New("cannot lock swd config")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
	c, err := s.Read()
	if err != nil {
		return err
	}
	if err = edit(&c); err != nil {
		return err
	}
	data, err := yaml.Marshal(c)
	if err != nil {
		return errors.New("cannot encode swd config")
	}
	f, err := os.CreateTemp(dir, "config-*")
	if err != nil {
		return errors.New("cannot create temporary swd config")
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil || os.Rename(f.Name(), s.path) != nil {
		return errors.New("cannot save swd config")
	}
	return nil
}
