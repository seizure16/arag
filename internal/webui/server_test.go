package webui

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/16ur/arag/internal/library"
)

func testServer(t *testing.T) *Server {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s, err := New(library.New(ctx, nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("server did not stop")
		}
		_ = s.Close()
	})
	return s
}

func TestSessionAndEmbeddedAssets(t *testing.T) {
	s := testServer(t)
	for _, path := range []string{"/", "/style.css", "/app.js", "/api/session"} {
		response, err := http.Get(s.URL() + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(response.Body)
		response.Body.Close()
		if response.StatusCode != 200 || len(body) == 0 {
			t.Fatalf("%s: status %d", path, response.StatusCode)
		}
		if response.Header.Get("Content-Security-Policy") == "" || response.Header.Get("Cache-Control") != "no-store" {
			t.Error("missing security headers")
		}
		if path == "/api/session" {
			var state struct {
				Connected bool
				CSRF      string
			}
			if err := json.Unmarshal(body, &state); err != nil {
				t.Fatal(err)
			}
			if state.Connected || len(state.CSRF) != 64 {
				t.Fatalf("unexpected state: %+v", state)
			}
		}
	}
}

func TestPortConfiguration(t *testing.T) {
	for _, port := range []int{-1, 65536} {
		if server, err := NewOnPort(library.New(context.Background(), nil, nil), port); err == nil {
			server.Close()
			t.Fatalf("accepted invalid port %d", port)
		}
	}
	browser := library.New(context.Background(), nil, nil)
	server, err := NewOnPort(browser, 0)
	if err != nil {
		t.Fatal(err)
	}
	address := server.URL()
	port := server.listener.Addr().(*net.TCPAddr).Port
	server.Close()
	server, err = NewOnPort(browser, port)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if server.URL() != address {
		t.Fatalf("fixed address = %s, want %s", server.URL(), address)
	}
	if duplicate, err := NewOnPort(browser, port); err == nil {
		duplicate.Close()
		t.Fatal("accepted occupied port")
	}
}

func TestRequestBoundary(t *testing.T) {
	s := testServer(t)
	for _, tc := range []struct {
		name, method, path, origin, site, host, token, body, content string
		status                                                       int
	}{
		{name: "foreign origin", method: "GET", path: "/api/session", origin: "https://evil.example", status: 403},
		{name: "opaque origin", method: "GET", path: "/api/session", origin: "null", status: 403},
		{name: "cross site", method: "GET", path: "/api/session", site: "cross-site", status: 403},
		{name: "rebound host", method: "GET", path: "/api/session", host: "evil.example", status: 403},
		{name: "missing csrf", method: "POST", path: "/api/disconnect", content: "application/json", body: "{}", status: 403},
		{name: "get mutation", method: "GET", path: "/api/disconnect", status: 405},
		{name: "wrong content", method: "POST", path: "/api/disconnect", token: s.token, body: "{}", content: "text/plain", status: 415},
		{name: "unknown fields", method: "POST", path: "/api/disconnect", token: s.token, body: `{"url":"secret"}`, content: "application/json", status: 400},
		{name: "trailing body", method: "POST", path: "/api/disconnect", token: s.token, body: "{} {}", content: "application/json", status: 400},
		{name: "oversized", method: "POST", path: "/api/browse", token: s.token, body: `{"id":"` + strings.Repeat("a", 17000) + `"}`, content: "application/json", status: 400},
		{name: "valid", method: "POST", path: "/api/disconnect", origin: s.URL(), token: s.token, body: "{}", content: "application/json", status: 200},
		{name: "unknown asset", method: "GET", path: "/server.go", status: 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := http.NewRequest(tc.method, s.URL()+tc.path, strings.NewReader(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			r.Header.Set("Origin", tc.origin)
			r.Header.Set("Sec-Fetch-Site", tc.site)
			r.Header.Set("X-Arag-CSRF", tc.token)
			r.Header.Set("Content-Type", tc.content)
			if tc.host != "" {
				r.Host = tc.host
			}
			response, err := http.DefaultClient.Do(r)
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
			if response.StatusCode != tc.status {
				t.Fatalf("status %d, want %d", response.StatusCode, tc.status)
			}
		})
	}
}
