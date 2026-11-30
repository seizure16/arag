package webui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/16ur/arag/internal/library"
	"github.com/16ur/arag/internal/tmdb"
	"github.com/16ur/arag/internal/webdav"
)

const metadataTestSecret = "private-provider-token-never-return"

type metadataTestProvider struct {
	mu      sync.Mutex
	enabled bool
	queries [][2]string
	details []int
	posters []string
	fail    bool
}

func (p *metadataTestProvider) Configured() bool { return p.enabled }
func metadataTestMovie() tmdb.Movie {
	return tmdb.Movie{ID: 42, Title: "Selected movie", Year: "2020", Overview: "A local fixture.", PosterPath: "/selected.jpg", Runtime: 134, Genres: []string{"Drama", "Thriller"}, Directors: []string{"Example Director"}, Cast: []string{"First Actor", "Second Actor"}, VoteAverage: 7.8, VoteCount: 1234}
}
func (p *metadataTestProvider) Search(_ context.Context, query, year string) ([]tmdb.Movie, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.queries = append(p.queries, [2]string{query, year})
	if p.fail {
		return nil, errors.New(metadataTestSecret)
	}
	return []tmdb.Movie{metadataTestMovie()}, nil
}
func (p *metadataTestProvider) Details(_ context.Context, id int) (tmdb.Movie, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.details = append(p.details, id)
	return metadataTestMovie(), nil
}
func (p *metadataTestProvider) Poster(_ context.Context, path string) ([]byte, string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.posters = append(p.posters, path)
	return []byte("fixture-image"), "image/jpeg", nil
}

// Build a real browser with a local DAV session and an entirely in-process provider.
func metadataConnectedServer(t *testing.T, remote, cache string, provider *metadataTestProvider) *Server {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	browser := library.New(ctx, func(ctx context.Context, _ library.Config) (library.Session, error) {
		client, err := webdav.NewClient(webdav.Config{BaseURL: remote + "/dav/"})
		if err != nil {
			return library.Session{}, err
		}
		entries, err := client.ReadDir(ctx, nil)
		if err != nil {
			return library.Session{}, err
		}
		return library.Session{Client: client, Player: new(movieTestPlayer), Entries: entries, Root: client.BaseURL(), Scope: remote + "/dav/"}, nil
	}, nil)
	if err := browser.ConfigureMovies("films/", cache); err != nil {
		cancel()
		t.Fatal(err)
	}
	browser.ConfigureMetadata(provider)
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
			t.Error("metadata server did not stop")
		}
		_ = server.Close()
	})
	movieAPIRequest(t, server, "POST", "/api/connect", `{"preset":"custom"}`, true, 200, nil)
	return server
}

func metadataScan(t *testing.T, server *Server) library.Catalog {
	t.Helper()
	movieAPIRequest(t, server, "POST", "/api/movies/scan", `{}`, true, 200, nil)
	deadline := time.Now().Add(5 * time.Second)
	for {
		var catalog library.Catalog
		movieAPIRequest(t, server, "GET", "/api/movies", "", false, 200, &catalog)
		if !catalog.Scanning && len(catalog.Entries) == 2 {
			return catalog
		}
		if time.Now().After(deadline) {
			t.Fatalf("metadata scan did not complete: %+v", catalog)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func metadataRoot(t *testing.T, catalog library.Catalog) library.Item {
	t.Helper()
	for _, item := range catalog.Entries {
		if item.Name == "Root.mp4" {
			return item
		}
	}
	t.Fatal("Root.mp4 missing from catalog")
	return library.Item{}
}

func metadataRaw(t *testing.T, server *Server, path string) (int, string, string) {
	t.Helper()
	response, err := http.Get(server.URL() + path)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), metadataTestSecret) {
		t.Fatal("provider secret leaked in HTTP response")
	}
	return response.StatusCode, response.Header.Get("Content-Type"), string(data)
}

func TestMetadataAPIIntegration(t *testing.T) {
	remote, _ := movieDAVFixture(t)
	cache := t.TempDir()
	provider := &metadataTestProvider{enabled: true}
	server := metadataConnectedServer(t, remote.URL, cache, provider)
	catalog := metadataScan(t, server)
	if !catalog.TMDBConfigured {
		t.Fatal("configured provider not advertised")
	}
	item := metadataRoot(t, catalog)
	var search struct {
		Query   string       `json:"query"`
		Year    string       `json:"year"`
		Results []tmdb.Movie `json:"results"`
	}
	movieAPIRequest(t, server, "POST", "/api/movies/search", fmt.Sprintf(`{"id":%q}`, item.ID), true, 200, &search)
	if search.Query != "Root" || search.Year != "" || len(search.Results) != 1 || !reflect.DeepEqual(search.Results[0], metadataTestMovie()) {
		t.Fatalf("default search: %+v", search)
	}
	movieAPIRequest(t, server, "POST", "/api/movies/search", fmt.Sprintf(`{"id":%q,"query":"Explicit title","year":"2020"}`, item.ID), true, 200, &search)
	if search.Query != "Explicit title" || search.Year != "2020" {
		t.Fatalf("explicit search: %+v", search)
	}
	provider.mu.Lock()
	queries := append([][2]string(nil), provider.queries...)
	provider.mu.Unlock()
	if len(queries) != 2 || queries[0] != [2]string{"Root", ""} || queries[1] != [2]string{"Explicit title", "2020"} {
		t.Fatalf("provider searches: %v", queries)
	}
	status, contentType, body := metadataRaw(t, server, "/api/poster?path="+url.QueryEscape("/selected.jpg"))
	if status != 200 || contentType != "image/jpeg" || body != "fixture-image" {
		t.Fatalf("poster: %d %q %q", status, contentType, body)
	}
	status, _, _ = metadataRaw(t, server, "/api/poster?path="+url.QueryEscape("/unknown.jpg"))
	if status < 400 {
		t.Fatal("unknown poster path accepted")
	}
	provider.mu.Lock()
	if len(provider.posters) != 1 || provider.posters[0] != "/selected.jpg" {
		t.Errorf("unexpected poster calls: %v", provider.posters)
	}
	provider.mu.Unlock()
	movieAPIRequest(t, server, "POST", "/api/movies/identify", fmt.Sprintf(`{"id":%q,"tmdbId":42}`, item.ID), true, 200, &catalog)
	assertMetadata := func(c library.Catalog) {
		t.Helper()
		got := metadataRoot(t, c).Metadata
		if got == nil || !reflect.DeepEqual(*got, metadataTestMovie()) {
			t.Fatalf("association: %+v", got)
		}
	}
	assertMetadata(catalog)
	provider.mu.Lock()
	if len(provider.details) != 1 || provider.details[0] != 42 {
		t.Errorf("details calls: %v", provider.details)
	}
	provider.mu.Unlock()
	movieAPIRequest(t, server, "POST", "/api/disconnect", `{}`, true, 200, nil)
	reloaded := metadataConnectedServer(t, remote.URL, cache, provider)
	movieAPIRequest(t, reloaded, "GET", "/api/movies", "", false, 200, &catalog)
	assertMetadata(catalog)
	status, _, _ = metadataRaw(t, reloaded, "/api/poster?path="+url.QueryEscape("/selected.jpg"))
	if status != 200 {
		t.Fatal("persisted association poster unavailable")
	}
	assertMetadata(metadataScan(t, reloaded))
	item = metadataRoot(t, catalog)
	catalog = library.Catalog{}
	movieAPIRequest(t, reloaded, "POST", "/api/movies/unidentify", fmt.Sprintf(`{"id":%q}`, item.ID), true, 200, &catalog)
	if metadataRoot(t, catalog).Metadata != nil {
		t.Fatal("association not removed")
	}
	movieAPIRequest(t, reloaded, "POST", "/api/disconnect", `{}`, true, 200, nil)
	final := metadataConnectedServer(t, remote.URL, cache, provider)
	catalog = library.Catalog{}
	movieAPIRequest(t, final, "GET", "/api/movies", "", false, 200, &catalog)
	if metadataRoot(t, catalog).Metadata != nil {
		t.Fatal("removed association restored on reconnect")
	}
}

func TestMetadataAPIMutationBoundary(t *testing.T) {
	server := testServer(t)
	for _, action := range []string{"search", "identify", "unidentify"} {
		t.Run(action, func(t *testing.T) {
			path := "/api/movies/" + action
			movieAPIRequest(t, server, "POST", path, `{}`, false, http.StatusForbidden, nil)
			movieAPIRequest(t, server, "GET", path, "", true, http.StatusMethodNotAllowed, nil)
		})
	}
}

func TestMetadataAPIProviderDisabled(t *testing.T) {
	remote, _ := movieDAVFixture(t)
	provider := &metadataTestProvider{}
	server := metadataConnectedServer(t, remote.URL, t.TempDir(), provider)
	catalog := metadataScan(t, server)
	if catalog.TMDBConfigured {
		t.Fatal("disabled provider advertised as configured")
	}
	item := metadataRoot(t, catalog)
	movieAPIRequest(t, server, "POST", "/api/movies/search", fmt.Sprintf(`{"id":%q}`, item.ID), true, 400, nil)
	movieAPIRequest(t, server, "POST", "/api/movies/identify", fmt.Sprintf(`{"id":%q,"tmdbId":42}`, item.ID), true, 400, nil)
	provider.mu.Lock()
	defer provider.mu.Unlock()
	if len(provider.queries) != 0 || len(provider.details) != 0 {
		t.Fatal("disabled provider was called")
	}
}

func TestMetadataAPIProviderErrorRedaction(t *testing.T) {
	remote, _ := movieDAVFixture(t)
	provider := &metadataTestProvider{enabled: true, fail: true}
	server := metadataConnectedServer(t, remote.URL, t.TempDir(), provider)
	item := metadataRoot(t, metadataScan(t, server))
	var response map[string]any
	movieAPIRequest(t, server, "POST", "/api/movies/search", fmt.Sprintf(`{"id":%q}`, item.ID), true, 400, &response)
	if strings.Contains(fmt.Sprint(response), metadataTestSecret) {
		t.Fatal("provider token leaked in search error")
	}
}
