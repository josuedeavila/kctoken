package store

import (
	"errors"
	"os"

	"github.com/zalando/go-keyring"
)

// Keyring stores secrets in the OS keyring, under the service "kctoken" or
// the one in KCTOKEN_KEYRING_SERVICE (separate profiles, demos).
type Keyring struct{}

func service() string {
	if s := os.Getenv("KCTOKEN_KEYRING_SERVICE"); s != "" {
		return s
	}
	return "kctoken"
}

func (Keyring) Get(id string) (string, error) {
	s, err := keyring.Get(service(), id)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrSecretNotFound
	}
	return s, err
}

func (Keyring) Set(id, secret string) error {
	return keyring.Set(service(), id, secret)
}

func (Keyring) Delete(id string) error {
	err := keyring.Delete(service(), id)
	if errors.Is(err, keyring.ErrNotFound) {
		return ErrSecretNotFound
	}
	return err
}
