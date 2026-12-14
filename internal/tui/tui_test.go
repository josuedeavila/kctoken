package tui

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/josuedeavila/kctoken/internal/store"
)

type memSecrets struct {
	mu sync.Mutex
	m  map[string]string
}

func (s *memSecrets) Get(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[id]
	if !ok {
		return "", store.ErrSecretNotFound
	}
	return v, nil
}

func (s *memSecrets) Set(id, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[id] = v
	return nil
}

func (s *memSecrets) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.m[id]; !ok {
		return store.ErrSecretNotFound
	}
	delete(s.m, id)
	return nil
}

type fakeClipboard struct {
	mu      sync.Mutex
	value   string
	copies  int
	cleared []time.Duration
}

func (f *fakeClipboard) copy(s string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.value, f.copies = s, f.copies+1
	return nil
}

func (f *fakeClipboard) scheduleClear(_ string, d time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cleared = append(f.cleared, d)
	return nil
}

func (f *fakeClipboard) snapshot() (string, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.value, f.copies
}

// fakeKeycloak issues a new JWT on every call and counts the calls.
func fakeKeycloak(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("client_secret") != "s3cr3t" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized_client"}`))
			return
		}
		n := calls.Add(1)
		payload := fmt.Sprintf(`{"azp":%q,"exp":%d,"realm_access":{"roles":["role-a"]},"n":%d}`,
			r.Form.Get("client_id"), time.Now().Add(30*time.Minute).Unix(), n)
		jwt := "eyJhbGciOiJSUzI1NiJ9." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".sig"
		_, _ = fmt.Fprintf(w, `{"access_token":%q,"token_type":"Bearer","expires_in":1800}`, jwt)
	}))
	t.Cleanup(srv.Close)
	return strings.Replace(srv.URL, "127.0.0.1", "localhost", 1), &calls
}

// setup builds the TUI over an in-memory keyring; seed runs before the model
// is created.
func setup(t *testing.T, seed func(*store.Store)) (*store.Store, *memSecrets, *fakeClipboard, *teatest.TestModel) {
	t.Helper()
	secrets := &memSecrets{m: map[string]string{}}
	s, err := store.Open(filepath.Join(t.TempDir(), "clients.json"), secrets)
	if err != nil {
		t.Fatal(err)
	}
	if seed != nil {
		seed(s)
	}
	clipboard := &fakeClipboard{}
	m := New(s, Options{ClearAfter: 45 * time.Second, Copy: clipboard.copy, ScheduleClear: clipboard.scheduleClear})
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(100, 40))
	return s, secrets, clipboard, tm
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for: %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func press(tm *teatest.TestModel, keys ...string) {
	for _, k := range keys {
		switch k {
		case "enter":
			tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
		case "esc":
			tm.Send(tea.KeyPressMsg{Code: tea.KeyEscape})
		case "tab":
			tm.Send(tea.KeyPressMsg{Code: tea.KeyTab})
		case "backspace":
			tm.Send(tea.KeyPressMsg{Code: tea.KeyBackspace})
		default:
			tm.Type(k)
		}
		time.Sleep(30 * time.Millisecond)
	}
}

// fillForm types every field of the client form, in order.
func fillForm(tm *teatest.TestModel, fields ...string) {
	for _, f := range fields {
		if f != "" {
			press(tm, f)
		}
		press(tm, "enter")
	}
}

func TestAddCopyCacheAndFresh(t *testing.T) {
	baseURL, calls := fakeKeycloak(t)
	s, _, clipboard, tm := setup(t, nil)

	press(tm, "a")
	fillForm(tm, "core", "prd", baseURL, "demo", "demo-orders", "", "s3cr3t")
	press(tm, "y")
	eventually(t, "client saved", func() bool { return len(s.List()) == 1 })
	if c := s.List()[0]; c.Env != "prd" || c.ClientID != "demo-orders" {
		t.Fatalf("unexpected client: %+v", c)
	}

	press(tm, "enter")
	eventually(t, "first copy", func() bool { _, n := clipboard.snapshot(); return n == 1 })
	first, _ := clipboard.snapshot()

	press(tm, "enter") // served from the cache
	eventually(t, "second copy", func() bool { _, n := clipboard.snapshot(); return n == 2 })
	if v, _ := clipboard.snapshot(); v != first || calls.Load() != 1 {
		t.Fatalf("second copy should reuse the cache (keycloak calls = %d)", calls.Load())
	}

	press(tm, "f") // forces a new token
	eventually(t, "fresh copy", func() bool { _, n := clipboard.snapshot(); return n == 3 })
	if v, _ := clipboard.snapshot(); v == first || calls.Load() != 2 {
		t.Fatalf("f should request a new token (keycloak calls = %d)", calls.Load())
	}
	if len(clipboard.cleared) != 3 || clipboard.cleared[0] != 45*time.Second {
		t.Fatalf("clear not scheduled on every copy: %v", clipboard.cleared)
	}

	_ = tm.Quit()
	final := tm.FinalModel(t).(Model)
	if !strings.Contains(final.status, "copiado (novo") || !strings.Contains(final.status, "limpo em 45s") {
		t.Fatalf("unexpected status: %q", final.status)
	}
}

func TestInspect(t *testing.T) {
	baseURL, _ := fakeKeycloak(t)
	_, _, _, tm := setup(t, func(s *store.Store) {
		if _, err := s.Save(store.Client{Name: "events", BaseURL: baseURL, Realm: "demo", ClientID: "demo-events"}, "s3cr3t"); err != nil {
			t.Fatal(err)
		}
	})

	press(tm, "i")
	time.Sleep(300 * time.Millisecond)
	press(tm, "tab") // payload tab
	_ = tm.Quit()
	final := tm.FinalModel(t).(Model)
	if final.screen != screenInspect || final.insp == nil {
		t.Fatalf("screen = %v, status = %q", final.screen, final.status)
	}
	summary := final.insp.summary(80)
	for _, want := range []string{"demo-events", "ROLES DO REALM", "role-a"} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary misses %q:\n%s", want, summary)
		}
	}
	if final.insp.tab != tabPayload || !strings.Contains(final.viewport.View(), "azp") {
		t.Errorf("tab did not switch to the payload:\n%s", final.viewport.View())
	}
}

func TestCloneKeepsSecret(t *testing.T) {
	baseURL, _ := fakeKeycloak(t)
	var src store.Client
	s, secrets, _, tm := setup(t, func(s *store.Store) {
		var err error
		src, err = s.Save(store.Client{Name: "core", Env: "prd", BaseURL: baseURL, Realm: "demo", ClientID: "demo-orders"}, "s3cr3t")
		if err != nil {
			t.Fatal(err)
		}
	})

	press(tm, "c", "enter")                                 // keep the name
	press(tm, "backspace", "backspace", "backspace", "hml") // prd -> hml
	fillForm(tm, "", "", "", "", "", "")                    // keep the rest, empty secret
	press(tm, "y")
	eventually(t, "clone saved", func() bool { return len(s.List()) == 2 })
	_ = tm.Quit()

	clone, err := s.Find("hml/core")
	if err != nil {
		t.Fatal(err)
	}
	if clone.ID == src.ID || clone.ClientID != "demo-orders" {
		t.Fatalf("unexpected clone: %+v", clone)
	}
	if got, _ := secrets.Get(clone.ID); got != "s3cr3t" {
		t.Fatalf("clone secret = %q, want the source secret", got)
	}
}

func TestSaveAsksConfirmation(t *testing.T) {
	baseURL, _ := fakeKeycloak(t)
	s, secrets, _, tm := setup(t, nil)

	press(tm, "a")
	fillForm(tm, "core", "prd", baseURL, "demo", "demo-orders", "", "s3cr3t")
	press(tm, "n") // back to the form, nothing written
	time.Sleep(100 * time.Millisecond)
	if len(s.List()) != 0 || len(secrets.m) != 0 {
		t.Fatalf("written before confirmation: %+v", s.List())
	}

	fillForm(tm, "", "", "", "", "", "", "") // the form kept every value
	press(tm, "y")
	eventually(t, "client saved", func() bool { return len(s.List()) == 1 })
	c := s.List()[0]
	if got, _ := secrets.Get(c.ID); got != "s3cr3t" || c.Env != "prd" {
		t.Fatalf("unexpected client %+v, secret %q", c, got)
	}
	_ = tm.Quit()
}

func TestEditWithoutChangesWritesNothing(t *testing.T) {
	var c store.Client
	s, _, _, tm := setup(t, func(s *store.Store) {
		var err error
		if c, err = s.Save(store.Client{Name: "core", BaseURL: "https://kc.example.com", Realm: "demo", ClientID: "x"}, "s3cr3t"); err != nil {
			t.Fatal(err)
		}
		s.CacheToken(c.ID, store.CachedToken{AccessToken: "tok", ExpiresAt: time.Now().Add(time.Hour)})
	})

	press(tm, "e")
	fillForm(tm, "", "", "", "", "", "", "")
	_ = tm.Quit()
	final := tm.FinalModel(t).(Model)
	if final.screen != screenList || final.status != "Nada alterado." {
		t.Fatalf("screen = %v, status = %q", final.screen, final.status)
	}
	if _, ok := s.Token(c.ID, 0); !ok {
		t.Fatal("cached token dropped by an edit that changed nothing")
	}
}

func TestDuplicateRejected(t *testing.T) {
	s, _, _, tm := setup(t, func(s *store.Store) {
		if _, err := s.Save(store.Client{Name: "core", Env: "prd"}, "x"); err != nil {
			t.Fatal(err)
		}
	})

	press(tm, "a")
	fillForm(tm, "CORE", "PRD", "https://kc.example.com", "demo", "y", "", "s3cr3t")
	_ = tm.Quit()
	final := tm.FinalModel(t).(Model)
	if final.screen != screenForm || !final.statusErr || !strings.Contains(final.status, "já existe") {
		t.Fatalf("screen = %v, status = %q", final.screen, final.status)
	}
	if len(s.List()) != 1 {
		t.Fatal("duplicate saved")
	}
}

func TestSaveDialogShowsChanges(t *testing.T) {
	orig := store.Client{ID: "1", Name: "core", Env: "prd", BaseURL: "https://a", Realm: "demo", ClientID: "x"}
	edited := orig
	edited.BaseURL = "https://b"
	m := Model{formMode: formEdit, target: &orig, pending: &pendingSave{client: edited, secretNote: "mantido"}}
	got := m.saveDialog()
	for _, want := range []string{`Salvar as alterações em "core"?`, "https://a → https://b", "mantido"} {
		if !strings.Contains(got, want) {
			t.Errorf("dialog misses %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "prd →") {
		t.Errorf("unchanged field shown as changed:\n%s", got)
	}
}
