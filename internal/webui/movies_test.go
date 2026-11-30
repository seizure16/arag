package webui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/16ur/arag/internal/library"
	"github.com/16ur/arag/internal/watched"
	"github.com/16ur/arag/internal/webdav"
)

type movieTestPlayer struct {
	mu       sync.Mutex
	contexts []context.Context
	paths    []string
}

func (p *movieTestPlayer) Open(ctx context.Context, u *url.URL) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.contexts = append(p.contexts, ctx)
	p.paths = append(p.paths, u.Path)
	return nil
}

// movieDAVFixture serves only DAV directory listings, never HTML.
func movieDAVFixture(t *testing.T) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	calls := new(atomic.Int64)
	directories := map[string][]string{
		"/dav/":              {"films/"},
		"/dav/films/":        {"Root.mp4", "Root.srt", "Nested/"},
		"/dav/films/Nested/": {"Feature.mkv", "Feature.srt"},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PROPFIND" || r.Header.Get("Depth") != "1" {
			t.Errorf("unexpected DAV request: %s %s depth=%q", r.Method, r.URL.Path, r.Header.Get("Depth"))
			http.Error(w, "DAV required", http.StatusMethodNotAllowed)
			return
		}
		children, ok := directories[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		calls.Add(1)
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusMultiStatus)
		fmt.Fprint(w, `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:">`)
		for _, name := range append([]string{""}, children...) {
			resource := ""
			if name == "" || strings.HasSuffix(name, "/") {
				resource = "<d:collection/>"
			}
			fmt.Fprintf(w, `<d:response><d:href>%s%s</d:href><d:propstat><d:prop><d:resourcetype>%s</d:resourcetype><d:getcontentlength>42</d:getcontentlength></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`, r.URL.Path, name, resource)
		}
		fmt.Fprint(w, `</d:multistatus>`)
	}))
	t.Cleanup(server.Close)
	return server, calls
}

func movieAPIRequest(t *testing.T, s *Server, method, path, body string, csrf bool, status int, target any) {
	t.Helper()
	req, err := http.NewRequest(method, s.URL()+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if csrf {
		req.Header.Set("X-Arag-CSRF", s.token)
	}
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != status {
		t.Fatalf("%s %s: status %d, want %d: %s", method, path, response.StatusCode, status, data)
	}
	if target != nil {
		if err := json.Unmarshal(data, target); err != nil {
			t.Fatal(err)
		}
	}
}

func movieConnectedServer(t *testing.T, remote, cacheDir, historyPath string, player *movieTestPlayer) *Server {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	history, err := watched.Open(historyPath)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	factory := func(ctx context.Context, _ library.Config) (library.Session, error) {
		client, err := webdav.NewClient(webdav.Config{BaseURL: remote + "/dav/"})
		if err != nil {
			return library.Session{}, err
		}
		entries, err := client.ReadDir(ctx, nil)
		if err != nil {
			return library.Session{}, err
		}
		return library.Session{Client: client, Player: player, Entries: entries, Root: client.BaseURL(), Scope: remote + "/dav/"}, nil
	}
	browser := library.New(ctx, factory, history)
	if err := browser.ConfigureMovies("films/", cacheDir); err != nil {
		cancel()
		t.Fatal(err)
	}
	server, err := New(browser)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("movie API server did not stop")
		}
		_ = server.Close()
	})
	movieAPIRequest(t, server, "POST", "/api/connect", `{"preset":"custom"}`, true, 200, nil)
	return server
}

func TestMoviesAPIMutationBoundary(t *testing.T) {
	server := testServer(t)
	for _, action := range []string{"scan", "play", "watched"} {
		t.Run(action, func(t *testing.T) {
			path := "/api/movies/" + action
			movieAPIRequest(t, server, "POST", path, `{}`, false, http.StatusForbidden, nil)
			movieAPIRequest(t, server, "GET", path, "", true, http.StatusMethodNotAllowed, nil)
		})
	}
}

// movieAPICatalog mirrors the public JSON rather than exposing DAV URLs.
type movieAPICatalog struct {
	Scanning bool `json:"scanning"`
	Entries  []struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Watched bool   `json:"watched"`
	} `json:"entries"`
}

func TestMoviesAPIIntegration(t *testing.T) {
	remote, calls := movieDAVFixture(t)
	cacheDir := t.TempDir()
	historyPath := filepath.Join(t.TempDir(), "watched.json")
	player := new(movieTestPlayer)
	server := movieConnectedServer(t, remote.URL, cacheDir, historyPath, player)
	before := calls.Load()
	var catalog movieAPICatalog
	movieAPIRequest(t, server, "GET", "/api/movies", "", false, 200, &catalog)
	if calls.Load() != before {
		t.Fatal("snapshot started a remote request")
	}
	movieAPIRequest(t, server, "POST", "/api/movies/scan", `{}`, true, 200, &catalog)
	deadline := time.Now().Add(5 * time.Second)
	for {
		movieAPIRequest(t, server, "GET", "/api/movies", "", false, 200, &catalog)
		if !catalog.Scanning && len(catalog.Entries) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("scan did not complete: %+v", catalog)
		}
		time.Sleep(10 * time.Millisecond)
	}
	ids := map[string]string{}
	for _, entry := range catalog.Entries {
		if entry.ID == "" {
			t.Fatal("empty movie ID")
		}
		ids[entry.Name] = entry.ID
	}
	if ids["Root.mp4"] == "" || ids["Feature.mkv"] == "" || len(ids) != 2 {
		t.Fatalf("expected flattened videos only: %+v", catalog)
	}
	afterScan := calls.Load()
	for range 3 {
		movieAPIRequest(t, server, "GET", "/api/movies", "", false, 200, &catalog)
	}
	if calls.Load() != afterScan {
		t.Fatal("snapshot polling rescanned DAV")
	}
	id := ids["Feature.mkv"]
	movieAPIRequest(t, server, "POST", "/api/movies/watched", fmt.Sprintf(`{"id":%q,"watched":true}`, id), true, 200, &catalog)
	marked := false
	for _, entry := range catalog.Entries {
		if entry.ID == id {
			marked = entry.Watched
		}
	}
	if !marked {
		t.Fatal("watched response did not include updated mark")
	}
	movieAPIRequest(t, server, "POST", "/api/movies/play", fmt.Sprintf(`{"id":%q}`, id), true, 200, nil)
	player.mu.Lock()
	if len(player.contexts) != 1 || player.paths[0] != "/dav/films/Nested/Feature.mkv" {
		player.mu.Unlock()
		t.Fatal("play did not resolve nested movie")
	}
	playbackContext := player.contexts[0]
	player.mu.Unlock()
	if playbackContext.Err() != nil {
		t.Fatal("playback lifetime ended with HTTP request")
	}
	movieAPIRequest(t, server, "POST", "/api/disconnect", `{}`, true, 200, nil)
	select {
	case <-playbackContext.Done():
	case <-time.After(time.Second):
		t.Fatal("disconnect did not cancel playback")
	}
	reloadBefore := calls.Load()
	reloaded := movieConnectedServer(t, remote.URL, cacheDir, historyPath, new(movieTestPlayer))
	if calls.Load() != reloadBefore+1 {
		t.Fatal("reconnect made requests beyond initial root listing")
	}
	movieAPIRequest(t, reloaded, "GET", "/api/movies", "", false, 200, &catalog)
	if len(catalog.Entries) != 2 || catalog.Scanning {
		t.Fatalf("persisted catalog not restored: %+v", catalog)
	}
	marked = false
	for _, entry := range catalog.Entries {
		if entry.Name == "Feature.mkv" {
			marked = entry.Watched
		}
	}
	if !marked {
		t.Fatal("persisted watched mark not restored")
	}
	if calls.Load() != reloadBefore+1 {
		t.Fatal("persisted catalog snapshot scanned remote directories")
	}
}
