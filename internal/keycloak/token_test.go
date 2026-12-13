package keycloak

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestValidateBaseURL(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://auth.example.com":      true,
		"https://auth.example.com/auth": true,
		"http://localhost:8080":         true,
		"http://127.0.0.1:8080":         true,
		"http://auth.example.com":       false,
		"auth.example.com":              false,
		"":                              false,
	} {
		if err := ValidateBaseURL(raw); (err == nil) != ok {
			t.Errorf("ValidateBaseURL(%q) err = %v, want ok=%v", raw, err, ok)
		}
	}
}

func TestFetchToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/realms/demo/protocol/openid-connect/token" {
			http.NotFound(w, r)
			return
		}
		if !strings.HasPrefix(r.UserAgent(), "kctoken/") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "client_credentials" || r.Form.Get("client_id") != "svc" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.Form.Get("client_secret") != "good" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized_client","error_description":"Invalid client credentials"}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"tok-123","token_type":"Bearer","expires_in":300}`))
	}))
	defer srv.Close()
	base := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1) + "/"

	tok, err := FetchToken(context.Background(), Request{BaseURL: base, Realm: "demo", ClientID: "svc", ClientSecret: "good"})
	if err != nil {
		t.Fatal(err)
	}
	if tok.AccessToken != "tok-123" || tok.ExpiresIn != 300 {
		t.Fatalf("unexpected token: %+v", tok)
	}

	_, err = FetchToken(context.Background(), Request{BaseURL: base, Realm: "demo", ClientID: "svc", ClientSecret: "bad"})
	if err == nil || !strings.Contains(err.Error(), "Invalid client credentials") {
		t.Fatalf("err = %v, want keycloak description", err)
	}
	if strings.Contains(err.Error(), "bad") {
		t.Fatal("error leaks the secret")
	}
}
