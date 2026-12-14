package request

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSafe(t *testing.T) {
	for m, want := range map[string]bool{"GET": true, "head": true, "OPTIONS": true, "POST": false, "put": false, "PATCH": false, "DELETE": false} {
		if Safe(m) != want {
			t.Errorf("Safe(%q) = %v", m, !want)
		}
	}
}

func TestDo(t *testing.T) {
	var got *http.Request
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, "/target", http.StatusTemporaryRedirect)
			return
		}
		b, _ := io.ReadAll(r.Body)
		got, body = r, string(b)
		_, _ = w.Write([]byte("ok " + r.Method))
	}))
	defer srv.Close()
	base := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)

	var out strings.Builder
	resp, err := Do(context.Background(), Request{
		Method: "post", URL: base + "/x", Body: []byte(`{"a":1}`),
		Header: http.Header{"X-Trace": {"1"}},
	}, "tok", &out)
	if err != nil || resp.StatusCode != 200 || out.String() != "ok POST" {
		t.Fatalf("Do = %+v, %v, %q", resp, err, out.String())
	}
	if got.Header.Get("Authorization") != "Bearer tok" || got.Header.Get("Content-Type") != "application/json" ||
		got.Header.Get("X-Trace") != "1" || body != `{"a":1}` {
		t.Fatalf("unexpected request: %v, body %q", got.Header, body)
	}

	// An unsafe call goes only to the confirmed URL.
	resp, err = Do(context.Background(), Request{Method: "DELETE", URL: base + "/moved"}, "tok", io.Discard)
	if err != nil || resp.StatusCode != http.StatusTemporaryRedirect {
		t.Fatalf("DELETE followed the redirect: %+v, %v", resp, err)
	}
	// A safe one follows it.
	resp, err = Do(context.Background(), Request{Method: "GET", URL: base + "/moved"}, "tok", io.Discard)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET did not follow the redirect: %+v, %v", resp, err)
	}

	if _, err := Do(context.Background(), Request{Method: "GET", URL: "http://api.example.com"}, "tok", io.Discard); err == nil {
		t.Fatal("plain http to a remote host must be refused")
	}
}
