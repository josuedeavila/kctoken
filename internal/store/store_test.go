package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type memSecrets map[string]string

func (m memSecrets) Get(id string) (string, error) {
	s, ok := m[id]
	if !ok {
		return "", ErrSecretNotFound
	}
	return s, nil
}
func (m memSecrets) Set(id, s string) error { m[id] = s; return nil }
func (m memSecrets) Delete(id string) error {
	if _, ok := m[id]; !ok {
		return ErrSecretNotFound
	}
	delete(m, id)
	return nil
}

func TestStoreLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kctoken", "clients.json")
	secrets := memSecrets{}
	s, err := Open(path, secrets)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.Save(Client{Name: "x"}, ""); err == nil {
		t.Fatal("expected error for new client without secret")
	}

	c, err := s.Save(Client{Name: "b-client", BaseURL: "https://kc.example.com", Realm: "demo", ClientID: "svc"}, "s3cr3t")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(Client{Name: "A-client", ClientID: "other"}, "other-secret"); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("file perm = %o, want 600", perm)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), "s3cr3t") {
		t.Fatal("secret written to the metadata file")
	}

	// Edit without secret keeps the current one.
	c.Realm = "demo2"
	if _, err := s.Save(c, ""); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Secret(c.ID); got != "s3cr3t" {
		t.Fatalf("secret = %q, want kept", got)
	}

	reopened, err := Open(path, secrets)
	if err != nil {
		t.Fatal(err)
	}
	list := reopened.List()
	if len(list) != 2 || list[0].Name != "A-client" || list[1].Realm != "demo2" {
		t.Fatalf("unexpected list after reopen: %+v", list)
	}

	if err := reopened.Delete(c.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := secrets[c.ID]; ok {
		t.Fatal("secret not deleted")
	}
	if len(reopened.List()) != 1 {
		t.Fatal("client not deleted")
	}
}

func TestFind(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "clients.json"), memSecrets{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []Client{{Name: "gateway"}, {Name: "core", Env: "prd"}, {Name: "CORE", Env: "hml"}} {
		if _, err := s.Save(c, "x"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Save(Client{Name: "Core", Env: "PRD"}, "x"); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate name/env: err = %v, want ErrDuplicate", err)
	}
	if c, err := s.Find("GATEWAY"); err != nil || c.Name != "gateway" {
		t.Fatalf("Find = %+v, %v", c, err)
	}
	if _, err := s.Find("core"); err == nil {
		t.Fatal("expected ambiguity error")
	}
	if c, err := s.Find("hml/core"); err != nil || c.Env != "hml" {
		t.Fatalf("Find env/name = %+v, %v", c, err)
	}
	if _, err := s.Find("missing"); err == nil {
		t.Fatal("expected not found")
	}
	list := s.List()
	if list[0].Name != "gateway" || list[1].Env != "hml" || s.Ref(list[1]) != "hml/CORE" || s.Ref(list[0]) != "gateway" {
		t.Fatalf("unexpected order/refs: %+v", list)
	}
}

func TestTokenCache(t *testing.T) {
	secrets := memSecrets{}
	s, err := Open(filepath.Join(t.TempDir(), "clients.json"), secrets)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Save(Client{Name: "core"}, "x")
	if err != nil {
		t.Fatal(err)
	}

	s.CacheToken(c.ID, CachedToken{AccessToken: "tok", ExpiresAt: time.Now().Add(10 * time.Minute)})
	if got, ok := s.Token(c.ID, time.Minute); !ok || got.AccessToken != "tok" {
		t.Fatalf("Token = %+v, %v", got, ok)
	}
	if _, ok := s.Token(c.ID, 11*time.Minute); ok {
		t.Fatal("token close to expiry must not be reused")
	}

	// Editing the client invalidates the cache.
	if _, err := s.Save(c, ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Token(c.ID, 0); ok {
		t.Fatal("cache survived an edit")
	}

	s.CacheToken(c.ID, CachedToken{AccessToken: "tok", ExpiresAt: time.Now().Add(time.Hour)})
	if err := s.Delete(c.ID); err != nil {
		t.Fatal(err)
	}
	if len(secrets) != 0 {
		t.Fatalf("keyring entries left after delete: %v", secrets)
	}
}
