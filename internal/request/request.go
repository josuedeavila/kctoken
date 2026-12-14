// Package request calls an API with a client's access token.
package request

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/josuedeavila/kctoken/internal/keycloak"
)

// Safe reports whether the method only reads (the RFC 9110 safe methods).
// Any other method may change data and needs confirmation.
func Safe(method string) bool {
	switch strings.ToUpper(method) {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	return false
}

// Request is an API call. The Authorization header is set from the token.
type Request struct {
	Method string
	URL    string
	Header http.Header
	Body   []byte
}

// Validate checks the method and the URL before any token is requested.
func (r Request) Validate() error {
	if r.Method == "" || strings.ContainsAny(r.Method, " \t\r\n") {
		return fmt.Errorf("método inválido %q", r.Method)
	}
	if err := keycloak.ValidateBaseURL(r.URL); err != nil {
		return fmt.Errorf("URL inválida: %w", err)
	}
	return nil
}

// Response is the status of a finished call; the body went to the writer.
type Response struct {
	StatusCode int
	Status     string
}

var httpClient = &http.Client{Timeout: 60 * time.Second}

// Do sends the request with the bearer token and copies the response body
// to out. Unsafe methods do not follow redirects: the confirmed URL is the
// only one that receives the call.
func Do(ctx context.Context, r Request, token string, out io.Writer) (Response, error) {
	if err := r.Validate(); err != nil {
		return Response{}, err
	}
	method := strings.ToUpper(r.Method)
	var body io.Reader
	if r.Body != nil {
		body = bytes.NewReader(r.Body)
	}
	req, err := http.NewRequestWithContext(ctx, method, r.URL, body)
	if err != nil {
		return Response{}, fmt.Errorf("montar requisição: %w", err)
	}
	for k, vs := range r.Header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	if r.Body != nil && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", keycloak.UserAgent)

	client := httpClient
	if !Safe(method) {
		c := *httpClient
		c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		client = &c
	}
	resp, err := client.Do(req)
	if err != nil {
		return Response{}, err
	}
	defer resp.Body.Close()
	if _, err := io.Copy(out, resp.Body); err != nil {
		return Response{}, fmt.Errorf("ler resposta: %w", err)
	}
	return Response{StatusCode: resp.StatusCode, Status: resp.Status}, nil
}

// ParseHeader splits "Name: value".
func ParseHeader(h string) (string, string, error) {
	name, value, ok := strings.Cut(h, ":")
	name = strings.TrimSpace(name)
	if !ok || name == "" {
		return "", "", errors.New(`header deve ser "Nome: valor"`)
	}
	return name, strings.TrimSpace(value), nil
}
