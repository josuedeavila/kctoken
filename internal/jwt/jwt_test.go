package jwt

import (
	"encoding/base64"
	"slices"
	"strings"
	"testing"
	"time"
)

// Fictional token shaped like a Keycloak client_credentials token.
const samplePayload = `{"azp":"demo-orders","iat":1764780000,"exp":1764781800,
"aud":["orders-api","account"],"scope":"email group-attributes profile",
"realm_access":{"roles":["offline_access","default-roles-demo","uma_authorization"]},
"resource_access":{"orders-api":{"roles":["/orders/[order_id]/:put","/orders/[order_id]/:get","/invoices/:get"]},
"account":{"roles":["view-profile"]}}}`

func sampleToken() string {
	return "eyJhbGciOiJSUzI1NiJ9." + base64.RawURLEncoding.EncodeToString([]byte(samplePayload)) + ".sig"
}

func TestParse(t *testing.T) {
	claims, err := Claims(sampleToken())
	if err != nil {
		t.Fatal(err)
	}
	info := Parse(claims)
	if info.Client != "demo-orders" ||
		!slices.Equal(info.Audience, []string{"orders-api", "account"}) ||
		!slices.Equal(info.Scopes, []string{"email", "group-attributes", "profile"}) ||
		!slices.Equal(info.RealmRoles, []string{"default-roles-demo", "offline_access", "uma_authorization"}) ||
		len(info.ClientRoles) != 2 || info.ClientRoles[0].Client != "account" ||
		info.ExpiresAt.Sub(info.IssuedAt) != 30*time.Minute {
		t.Fatalf("unexpected info: %+v", info)
	}
	if !strings.Contains(Pretty(claims), `"exp": 1764781800`) {
		t.Fatalf("numbers must keep their form: %s", Pretty(claims))
	}
	if _, err := Claims("not-a-jwt"); err == nil {
		t.Fatal("expected error for non-JWT")
	}
}

func TestRoutes(t *testing.T) {
	routes, ok := Routes([]string{"/orders/[order_id]/:put", "/orders/[order_id]/:get", "/invoices/:get"})
	if !ok || len(routes) != 2 ||
		routes[0].Path != "/invoices/" ||
		routes[1].Path != "/orders/[order_id]/" || !slices.Equal(routes[1].Methods, []string{"get", "put"}) {
		t.Fatalf("unexpected routes: %+v", routes)
	}
	if _, ok := Routes([]string{"/invoices/:get", "view-profile"}); ok {
		t.Fatal("mixed roles must not be treated as routes")
	}
}
