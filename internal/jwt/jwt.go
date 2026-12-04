// Package jwt decodes the payload of a JWT for display. It does not verify
// the signature: it is only meant to inspect a token we just received.
package jwt

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Claims decodes the payload of the token.
func Claims(token string) (map[string]any, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errors.New("o token não é um JWT")
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return nil, fmt.Errorf("decodificar payload: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var claims map[string]any
	if err := dec.Decode(&claims); err != nil {
		return nil, fmt.Errorf("ler payload: %w", err)
	}
	return claims, nil
}

// ClientRoles are the roles granted on one client (resource_access).
type ClientRoles struct {
	Client string
	Roles  []string
}

// Info holds the claims that matter when debugging Keycloak permissions.
type Info struct {
	Client      string // azp
	Subject     string
	Username    string
	Issuer      string
	Audience    []string
	Scopes      []string
	RealmRoles  []string
	ClientRoles []ClientRoles // sorted by client
	IssuedAt    time.Time
	ExpiresAt   time.Time
}

// Parse extracts Info from the claims. Missing claims stay empty.
func Parse(claims map[string]any) Info {
	info := Info{
		Client:   str(claims["azp"]),
		Subject:  str(claims["sub"]),
		Username: str(claims["preferred_username"]),
		Issuer:   str(claims["iss"]),
		Audience: strs(claims["aud"]),
		Scopes:   strings.Fields(str(claims["scope"])),
	}
	if ra, ok := claims["realm_access"].(map[string]any); ok {
		info.RealmRoles = sorted(strs(ra["roles"]))
	}
	if res, ok := claims["resource_access"].(map[string]any); ok {
		for name, v := range res {
			if r, ok := v.(map[string]any); ok {
				info.ClientRoles = append(info.ClientRoles, ClientRoles{Client: name, Roles: sorted(strs(r["roles"]))})
			}
		}
		slices.SortFunc(info.ClientRoles, func(a, b ClientRoles) int { return strings.Compare(a.Client, b.Client) })
	}
	info.IssuedAt, _ = unix(claims["iat"])
	info.ExpiresAt, _ = unix(claims["exp"])
	return info
}

// Route is a role shaped like "<path>:<method>", e.g. "/orders/[id]/:get".
type Route struct {
	Path    string
	Methods []string
}

// Routes groups route-shaped roles by path. ok is false when any role is not
// route-shaped, so callers can fall back to a plain list.
func Routes(roles []string) (routes []Route, ok bool) {
	byPath := map[string][]string{}
	for _, r := range roles {
		i := strings.LastIndex(r, ":")
		if !strings.HasPrefix(r, "/") || i < 0 || i == len(r)-1 {
			return nil, false
		}
		byPath[r[:i]] = append(byPath[r[:i]], strings.ToLower(r[i+1:]))
	}
	for path, methods := range byPath {
		slices.SortFunc(methods, func(a, b string) int { return MethodOrder(a) - MethodOrder(b) })
		routes = append(routes, Route{Path: path, Methods: slices.Compact(methods)})
	}
	slices.SortFunc(routes, func(a, b Route) int { return strings.Compare(a.Path, b.Path) })
	return routes, len(routes) > 0
}

// IsDefault reports roles Keycloak grants to everyone, which add noise.
func IsDefault(role string) bool {
	return role == "offline_access" || role == "uma_authorization" || strings.HasPrefix(role, "default-roles-")
}

// Pretty returns the payload as indented JSON (keys sorted).
func Pretty(claims map[string]any) string {
	b, err := json.MarshalIndent(claims, "", "  ")
	if err != nil {
		return err.Error()
	}
	return string(b)
}

// MethodOrder sorts HTTP methods as GET, POST, PUT, PATCH, DELETE, others.
func MethodOrder(m string) int {
	if i := slices.Index([]string{"get", "post", "put", "patch", "delete"}, m); i >= 0 {
		return i
	}
	return 99
}

func str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	default:
		return fmt.Sprint(x)
	}
}

// strs accepts a string or a list of strings (e.g. "aud").
func strs(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		out := make([]string, 0, len(x))
		for _, i := range x {
			out = append(out, str(i))
		}
		return out
	}
	return nil
}

func sorted(s []string) []string {
	slices.Sort(s)
	return s
}

func unix(v any) (time.Time, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return time.Time{}, false
	}
	sec, err := n.Int64()
	if err != nil {
		return time.Time{}, false
	}
	return time.Unix(sec, 0), true
}
