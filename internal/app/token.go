// Package app holds the use cases shared by the TUI and the CLI.
package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/josuedeavila/kctoken/internal/keycloak"
	"github.com/josuedeavila/kctoken/internal/store"
)

// minValidity is how long a cached token must still be valid to be reused.
const minValidity = 60 * time.Second

// Token is an access token ready to use.
type Token struct {
	AccessToken string
	ExpiresAt   time.Time // zero when the server did not say
	Cached      bool
}

// GetToken returns a cached token still valid for a minute, or requests a new
// one. fresh skips the cache.
func GetToken(ctx context.Context, s *store.Store, c store.Client, fresh bool) (Token, error) {
	if !fresh {
		if t, ok := s.Token(c.ID, minValidity); ok {
			return Token{AccessToken: t.AccessToken, ExpiresAt: t.ExpiresAt, Cached: true}, nil
		}
	}

	secret, err := s.Secret(c.ID)
	if errors.Is(err, store.ErrSecretNotFound) {
		return Token{}, errors.New("secret não encontrado no keyring; edite o client e informe o secret")
	}
	if err != nil {
		return Token{}, fmt.Errorf("ler secret do keyring: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	kt, err := keycloak.FetchToken(ctx, keycloak.Request{
		BaseURL: c.BaseURL, Realm: c.Realm, ClientID: c.ClientID, ClientSecret: secret, Scope: c.Scope,
	})
	if err != nil {
		return Token{}, err
	}

	t := Token{AccessToken: kt.AccessToken}
	if kt.ExpiresIn > 0 {
		t.ExpiresAt = time.Now().Add(time.Duration(kt.ExpiresIn) * time.Second)
		s.CacheToken(c.ID, store.CachedToken{AccessToken: t.AccessToken, ExpiresAt: t.ExpiresAt})
	}
	return t, nil
}

// Describe says where the token came from and when it expires, e.g.
// "novo · expira em 30m0s (14:05:00)".
func (t Token) Describe() string {
	origin := "novo"
	if t.Cached {
		origin = "do cache"
	}
	if t.ExpiresAt.IsZero() {
		return origin
	}
	left := time.Until(t.ExpiresAt).Round(time.Second)
	return fmt.Sprintf("%s · expira em %s (%s)", origin, left, t.ExpiresAt.Format("15:04:05"))
}
