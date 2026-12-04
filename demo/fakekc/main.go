// Command fakekc is a fake Keycloak token endpoint for the demo. It issues
// unsigned JWTs with fictional roles; never use it for anything else.
package main

import (
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"
	"time"
)

// Fictional clients: client_id -> secret and resource roles.
var clients = map[string]struct {
	secret string
	roles  map[string][]string
}{
	"demo-orders": {"orders-secret", map[string][]string{
		"orders-api": {"/orders/:get", "/orders/[order_id]/:get", "/orders/[order_id]/:patch",
			"/orders/[order_id]/invoices/:post", "/shipments/:get", "/shipments/[shipment_id]/labels/:post"},
		"account": {"view-profile"},
	}},
	"demo-catalog": {"catalog-secret", map[string][]string{
		"catalog-api": {"/products/:get", "/products/:post", "/products/[product_id]/:put",
			"/products/[product_id]/:delete", "/categories/:get"},
	}},
	"demo-reports": {"reports-secret", map[string][]string{
		"reports-api": {"reports:read", "reports:export", "dashboards:read"},
	}},
}

func main() {
	http.HandleFunc("POST /realms/demo/protocol/openid-connect/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		c, ok := clients[r.Form.Get("client_id")]
		w.Header().Set("Content-Type", "application/json")
		if !ok || r.Form.Get("client_secret") != c.secret {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized_client","error_description":"Invalid client or Invalid client credentials"}`))
			return
		}
		now := time.Now()
		resource := map[string]any{}
		for name, roles := range c.roles {
			resource[name] = map[string]any{"roles": roles}
		}
		payload, _ := json.Marshal(map[string]any{
			"iss": "http://localhost:8180/realms/demo", "azp": r.Form.Get("client_id"),
			"sub": "00000000-0000-4000-8000-000000000001", "typ": "Bearer",
			"preferred_username": "service-account-" + r.Form.Get("client_id"),
			"iat": now.Unix(), "exp": now.Add(30 * time.Minute).Unix(),
			"scope": "profile email", "aud": []string{"account"},
			"realm_access":    map[string]any{"roles": []string{"default-roles-demo", "offline_access", "uma_authorization"}},
			"resource_access": resource,
		})
		enc := base64.RawURLEncoding.EncodeToString
		jwt := enc([]byte(`{"alg":"none","typ":"JWT"}`)) + "." + enc(payload) + ".ZGVtbw"
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": jwt, "token_type": "Bearer", "expires_in": 1800})
	})
	log.Fatal(http.ListenAndServe("127.0.0.1:8180", nil))
}
