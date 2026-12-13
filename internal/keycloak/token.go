// Package keycloak requests tokens with the client_credentials grant.
package keycloak

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
	"time"
)

// Token is the subset of the token endpoint response we use.
type Token struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"`
}

// Request identifies the client asking for a token.
type Request struct {
	BaseURL      string
	Realm        string
	ClientID     string
	ClientSecret string
	Scope        string
}

var httpClient = &http.Client{Timeout: 15 * time.Second}

// UserAgent names the tool and where it lives, so whoever reads the
// Keycloak access logs can tell these requests apart from unknown traffic.
var UserAgent = "kctoken/" + version() + " (+https://github.com/josuedeavila/kctoken)"

func version() string {
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return "dev"
}

// ValidateBaseURL accepts https URLs, and http only for loopback hosts.
func ValidateBaseURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return errors.New("invalid URL, e.g. https://auth.example.com")
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		host := u.Hostname()
		if host == "localhost" {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
		return errors.New("use https (http is allowed only for localhost)")
	default:
		return errors.New("URL must start with https://")
	}
}

// TokenURL builds the realm token endpoint. For Keycloak < 17 include /auth
// in the base URL.
func TokenURL(baseURL, realm string) string {
	return strings.TrimRight(strings.TrimSpace(baseURL), "/") +
		"/realms/" + url.PathEscape(realm) + "/protocol/openid-connect/token"
}

// FetchToken requests an access token with client_credentials.
func FetchToken(ctx context.Context, r Request) (Token, error) {
	if err := ValidateBaseURL(r.BaseURL); err != nil {
		return Token{}, err
	}
	form := url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {r.ClientID},
		"client_secret": {r.ClientSecret},
	}
	if r.Scope != "" {
		form.Set("scope", r.Scope)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, TokenURL(r.BaseURL, r.Realm), strings.NewReader(form.Encode()))
	if err != nil {
		return Token{}, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", UserAgent)

	resp, err := httpClient.Do(req)
	if err != nil {
		return Token{}, fmt.Errorf("request token: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Token{}, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		var kcErr struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		if json.Unmarshal(body, &kcErr) == nil && kcErr.Error != "" {
			if kcErr.Description != "" {
				return Token{}, fmt.Errorf("keycloak %d: %s (%s)", resp.StatusCode, kcErr.Error, kcErr.Description)
			}
			return Token{}, fmt.Errorf("keycloak %d: %s", resp.StatusCode, kcErr.Error)
		}
		return Token{}, fmt.Errorf("keycloak returned HTTP %d", resp.StatusCode)
	}

	var tok Token
	if err := json.Unmarshal(body, &tok); err != nil {
		return Token{}, fmt.Errorf("parse token response: %w", err)
	}
	if tok.AccessToken == "" {
		return Token{}, errors.New("response has no access_token")
	}
	return tok, nil
}
