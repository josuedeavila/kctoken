// Package store persists Keycloak client definitions.
//
// Non-sensitive metadata lives in a JSON file (0600) under the user config
// directory; client secrets live in the OS keyring (Secret Service on Linux,
// Keychain on macOS, Credential Manager on Windows) and never touch the disk
// in plain text.
package store

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Client is a Keycloak confidential client. The secret is kept apart.
type Client struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Env      string `json:"env,omitempty"`
	BaseURL  string `json:"base_url"`
	Realm    string `json:"realm"`
	ClientID string `json:"client_id"`
	Scope    string `json:"scope,omitempty"`
}

// Secrets stores client secrets by client ID.
type Secrets interface {
	Get(id string) (string, error)
	Set(id, secret string) error
	Delete(id string) error
}

// ErrSecretNotFound is returned by Secrets.Get when there is no secret.
var ErrSecretNotFound = errors.New("secret not found")

// Store keeps clients in a JSON file and their secrets in Secrets.
// It is safe for concurrent use.
type Store struct {
	path    string
	secrets Secrets

	mu      sync.RWMutex
	clients []Client
}

// DefaultPath returns <user config dir>/kctoken/clients.json.
func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve config dir: %w", err)
	}
	return filepath.Join(dir, "kctoken", "clients.json"), nil
}

// Open loads the store at path. A missing file means an empty store.
func Open(path string, secrets Secrets) (*Store, error) {
	s := &Store{path: path, secrets: secrets}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if err := json.Unmarshal(data, &s.clients); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return s, nil
}

// List returns the clients sorted by environment, then name.
func (s *Store) List() []Client {
	s.mu.RLock()
	out := slices.Clone(s.clients)
	s.mu.RUnlock()
	slices.SortFunc(out, func(a, b Client) int {
		return cmp.Or(
			strings.Compare(strings.ToLower(a.Env), strings.ToLower(b.Env)),
			strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
		)
	})
	return out
}

// Ref is how a client is referred to on the command line: its name, or
// <env>/<name> when another client shares the name.
func (s *Store) Ref(c Client) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.refLocked(c)
}

func (s *Store) refLocked(c Client) string {
	n := 0
	for _, x := range s.clients {
		if strings.EqualFold(x.Name, c.Name) {
			n++
		}
	}
	if n > 1 && c.Env != "" {
		return c.Env + "/" + c.Name
	}
	return c.Name
}

// Find returns the client by name or by <env>/<name> (case-insensitive).
func (s *Store) Find(ref string) (Client, error) {
	ref = strings.TrimSpace(ref)
	s.mu.RLock()
	defer s.mu.RUnlock()
	match := func(env, name string, withEnv bool) []Client {
		var found []Client
		for _, c := range s.clients {
			if strings.EqualFold(c.Name, name) && (!withEnv || strings.EqualFold(c.Env, env)) {
				found = append(found, c)
			}
		}
		return found
	}

	found := match("", ref, false)
	if len(found) == 0 {
		if env, name, ok := strings.Cut(ref, "/"); ok {
			found = match(env, name, true)
		}
	}
	switch len(found) {
	case 0:
		return Client{}, fmt.Errorf("client %q não encontrado (veja kctoken list)", ref)
	case 1:
		return found[0], nil
	default:
		return Client{}, fmt.Errorf("há %d clients chamados %q; use <ambiente>/<nome>", len(found), ref)
	}
}

// Secret returns the secret of the client.
func (s *Store) Secret(id string) (string, error) {
	return s.secrets.Get(id)
}

// ErrDuplicate is returned when another client has the same name and
// environment: neither could be told apart on the command line.
var ErrDuplicate = errors.New("já existe um client com esse nome e ambiente")

// Check reports whether c can be saved without clashing with another client.
func (s *Store) Check(c Client) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.check(c)
}

func (s *Store) check(c Client) error {
	for _, x := range s.clients {
		if x.ID != c.ID && strings.EqualFold(x.Name, c.Name) && strings.EqualFold(x.Env, c.Env) {
			return fmt.Errorf("%w (%s)", ErrDuplicate, s.refLocked(x))
		}
	}
	return nil
}

// Save creates (empty ID) or updates a client. An empty secret on update
// keeps the current one.
func (s *Store) Save(c Client, secret string) (Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(c); err != nil {
		return Client{}, err
	}
	idx := slices.IndexFunc(s.clients, func(x Client) bool { return x.ID == c.ID })
	if c.ID == "" || idx < 0 {
		if secret == "" {
			return Client{}, errors.New("secret is required for a new client")
		}
		id, err := newID()
		if err != nil {
			return Client{}, err
		}
		c.ID = id
	}

	if secret != "" {
		if err := s.secrets.Set(c.ID, secret); err != nil {
			return Client{}, fmt.Errorf("store secret in keyring: %w", err)
		}
	}
	// URL, realm, client or secret may have changed: drop the cached token.
	s.DropToken(c.ID)

	next := slices.Clone(s.clients)
	if idx >= 0 {
		next[idx] = c
	} else {
		next = append(next, c)
	}
	if err := s.write(next); err != nil {
		return Client{}, err
	}
	s.clients = next
	return c, nil
}

// Delete removes the client and its secret.
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.secrets.Delete(id); err != nil && !errors.Is(err, ErrSecretNotFound) {
		return fmt.Errorf("delete secret from keyring: %w", err)
	}
	s.DropToken(id)
	next := slices.DeleteFunc(slices.Clone(s.clients), func(x Client) bool { return x.ID == id })
	if err := s.write(next); err != nil {
		return err
	}
	s.clients = next
	return nil
}

// CachedToken is an access token kept in the keyring until it expires.
type CachedToken struct {
	AccessToken string    `json:"access_token"`
	ExpiresAt   time.Time `json:"expires_at"`
}

func tokenKey(id string) string { return id + ":token" }

// Token returns the cached token if it is valid for at least minValidity.
func (s *Store) Token(id string, minValidity time.Duration) (CachedToken, bool) {
	raw, err := s.secrets.Get(tokenKey(id))
	if err != nil {
		return CachedToken{}, false
	}
	var t CachedToken
	if json.Unmarshal([]byte(raw), &t) != nil || t.AccessToken == "" ||
		time.Until(t.ExpiresAt) < minValidity {
		return CachedToken{}, false
	}
	return t, true
}

// CacheToken keeps the token in the keyring. Failures are not fatal: the
// cache is only an optimization (e.g. Windows limits the item size).
func (s *Store) CacheToken(id string, t CachedToken) {
	if raw, err := json.Marshal(t); err == nil {
		_ = s.secrets.Set(tokenKey(id), string(raw))
	}
}

// DropToken removes the cached token, if any.
func (s *Store) DropToken(id string) {
	_ = s.secrets.Delete(tokenKey(id))
}

// write replaces the file atomically with 0600 permissions.
func (s *Store) write(clients []Client) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	data, err := json.MarshalIndent(clients, "", "  ")
	if err != nil {
		return fmt.Errorf("encode clients: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".clients-*.json")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmp.Name(), s.path); err != nil {
		return fmt.Errorf("replace %s: %w", s.path, err)
	}
	return nil
}

func newID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate id: %w", err)
	}
	return hex.EncodeToString(b), nil
}
