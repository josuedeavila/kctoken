// Command seed fills (or, with -clean, empties) the demo store. Run it with
// XDG_CONFIG_HOME and KCTOKEN_KEYRING_SERVICE pointing to the demo profile.
package main

import (
	"flag"
	"log"
	"os"

	"github.com/josuedeavila/kctoken/internal/store"
)

func main() {
	clean := flag.Bool("clean", false, "remove every client and secret of the profile")
	flag.Parse()
	if os.Getenv("KCTOKEN_KEYRING_SERVICE") == "" || os.Getenv("XDG_CONFIG_HOME") == "" {
		log.Fatal("set XDG_CONFIG_HOME and KCTOKEN_KEYRING_SERVICE: refusing to touch the real profile")
	}
	path, err := store.DefaultPath()
	if err != nil {
		log.Fatal(err)
	}
	s, err := store.Open(path, store.Keyring{})
	if err != nil {
		log.Fatal(err)
	}
	if *clean {
		for _, c := range s.List() {
			if err := s.Delete(c.ID); err != nil {
				log.Fatal(err)
			}
		}
		return
	}
	for _, c := range []struct {
		client store.Client
		secret string
	}{
		{store.Client{Name: "orders", Env: "dev", ClientID: "demo-orders"}, "orders-secret"},
		{store.Client{Name: "orders", Env: "hml", ClientID: "demo-orders"}, "orders-secret"},
		{store.Client{Name: "catalog", Env: "dev", ClientID: "demo-catalog"}, "catalog-secret"},
	} {
		c.client.BaseURL, c.client.Realm = "http://localhost:8180", "demo"
		if _, err := s.Save(c.client, c.secret); err != nil {
			log.Fatal(err)
		}
	}
}
