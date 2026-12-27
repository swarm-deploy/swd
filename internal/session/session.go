// Package session binds API requests to a specific saved login.
package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"

	"github.com/zalando/go-keyring"

	"github.com/swarm-deploy/swd/internal/assistant"
	"github.com/swarm-deploy/swd/internal/auth"
	"github.com/swarm-deploy/swd/internal/config"
)

// Manager opens independent sessions and rotates their keyring items.
type Manager struct {
	store     *config.Store
	transport http.RoundTripper
	browser   auth.Browser
}

// NewManager shares the transport, never an authenticated client, across profiles.
func NewManager(store *config.Store, t http.RoundTripper, b auth.Browser) *Manager {
	return &Manager{store, t, b}
}

// Session captures one connection even if the persistent default later changes.
type Session struct {
	// Name is the selected context.
	Name string
	// Profile is the startup snapshot.
	Profile config.Profile
	// API is restricted to this profile's installation.
	API   *assistant.Client
	http  *http.Client
	store *config.Store
}

const service = "swd"

func account(name string, p config.Profile) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(name+"\x00"+p.URL+"\x00"+p.Auth+"\x00"+p.Provider+"\x00"+p.Credential)))
}

var errKeyring = errors.New("cannot access the OS credential store; check that it is available and unlocked")

func remove(name string, p config.Profile) error {
	if p.Credential == "" {
		return nil
	}
	err := keyring.Delete(service, account(name, p))
	if err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return errKeyring
	}
	return nil
}

// Login verifies access before replacing the saved connection.
func (m *Manager) Login(ctx context.Context, name string, p config.Profile, readSecret auth.ReadSecret) error {
	if err := config.ValidateName(name); err != nil {
		return err
	}
	root, err := p.InstallationURL()
	if err != nil {
		return err
	}
	p.URL = root.String()
	token, err := auth.Login(ctx, m.transport, m.browser, p, readSecret)
	if err != nil {
		return err
	}
	client, err := auth.Client(m.transport, p, token)
	if err != nil {
		return err
	}
	if _, err = assistant.NewClient(p.URL, client).List(ctx); err != nil {
		return diagnostic(name, p, err)
	}
	p.LastChat = ""
	p.Credential = ""
	p.LoginID = ""
	if p.Auth == "none" {
		p.LoginID = rand.Text()
	} else if err := stageCredential(name, &p, token); err != nil {
		return err
	}
	var old config.Profile
	err = m.store.Update(ctx, func(c *config.Config) error {
		old = c.Contexts[name]
		if len(c.Contexts) == 0 {
			c.Current = name
		}
		c.Contexts[name] = p
		return nil
	})
	if err != nil {
		return errors.Join(err, remove(name, p))
	}
	if remove(name, old) != nil {
		return errors.New("signed in, but could not delete the previous keyring item")
	}
	return nil
}

func stageCredential(name string, p *config.Profile, token string) error {
	p.Credential = rand.Text()
	key := account(name, *p)
	if keyring.Set(service, key, token) != nil {
		return errKeyring
	}
	// Do not retire a working login until the staged item is readable.
	stored, err := keyring.Get(service, key)
	if err != nil || stored != token {
		_ = remove(name, *p)
		return errKeyring
	}
	return nil
}

// Logout clears local credentials and chat state, keeping connection settings.
func (m *Manager) Logout(ctx context.Context, name string) error {
	return m.store.Update(ctx, func(c *config.Config) error {
		name, p, err := c.Resolve(name)
		if err != nil {
			return err
		}
		if err = remove(name, p); err != nil {
			return err
		}
		p.LastChat = ""
		p.Credential = ""
		if p.Auth == "none" {
			p.LoginID = rand.Text()
		}
		c.Contexts[name] = p
		return nil
	})
}

// Diagnostic attaches a contextual login hint to authentication failures.
func (s *Session) Diagnostic(err error) error {
	return diagnostic(s.Name, s.Profile, err)
}

func diagnostic(name string, p config.Profile, err error) error {
	if errors.Is(err, auth.ErrUnauthorized) {
		if p.Auth == "none" {
			return fmt.Errorf("%w for context %s (--auth none). Check server or proxy access", auth.ErrUnauthorized, name)
		}
		return fmt.Errorf("%w; run swd login --context %s", auth.ErrUnauthorized, name)
	}
	return err
}

// Open resolves a context without changing the saved default.
func (m *Manager) Open(name string) (*Session, error) {
	c, err := m.store.Read()
	if err != nil {
		return nil, err
	}
	name, p, err := c.Resolve(name)
	if err != nil {
		return nil, err
	}
	token, err := loadCredential(name, p)
	if err != nil {
		return nil, err
	}
	client, err := auth.Client(m.transport, p, token)
	if err != nil {
		return nil, err
	}
	return &Session{
		Name:    name,
		Profile: p,
		API:     assistant.NewClient(p.URL, client),
		http:    client,
		store:   m.store,
	}, nil
}

func loadCredential(name string, p config.Profile) (string, error) {
	if p.Auth == "none" {
		return "", nil
	}
	if p.Credential == "" {
		return "", diagnostic(name, p, auth.ErrUnauthorized)
	}
	token, err := keyring.Get(service, account(name, p))
	if errors.Is(err, keyring.ErrNotFound) {
		return "", diagnostic(name, p, auth.ErrUnauthorized)
	}
	if err != nil || token == "" {
		return "", errKeyring
	}
	return token, nil
}

// Remember merges just the chat ID, ignoring responses from a replaced login.
func (s *Session) Remember(ctx context.Context, id string) error {
	if !assistant.ValidID(id) {
		return errors.New("invalid conversation ID")
	}
	return s.store.Update(ctx, func(c *config.Config) error {
		p, ok := c.Contexts[s.Name]
		if ok && p.LoginID == s.Profile.LoginID && account(s.Name, p) == account(s.Name, s.Profile) {
			p.LastChat = id
			c.Contexts[s.Name] = p
		}
		return nil
	})
}

// Run records the accepted chat as soon as the server assigns an ID.
func (s *Session) Run(ctx context.Context, t assistant.Turn, stop <-chan struct{}, observe func(assistant.Reply)) (assistant.Reply, error) {
	var saved bool
	var saveErr error
	remember := func(r assistant.Reply) {
		if !saved && assistant.ValidID(r.ID) {
			saved = true
			saveErr = s.Remember(ctx, r.ID)
		}
	}
	reply, err := s.API.Run(ctx, t, stop, func(r assistant.Reply) { remember(r); observe(r) })
	remember(reply)
	return reply, errors.Join(err, saveErr)
}
