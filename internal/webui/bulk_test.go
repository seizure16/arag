package webui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/16ur/arag/internal/library"
	"github.com/16ur/arag/internal/tmdb"
	"github.com/16ur/arag/internal/webdav"
)

func bulkWait(t *testing.T, s *Server) library.Catalog {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var c library.Catalog
		movieAPIRequest(t, s, "GET", "/api/movies", "", false, 200, &c)
		if !c.Identification.Running {
			return c
		}
		if time.Now().After(deadline) {
			t.Fatalf("bulk job timed out: %+v", c.Identification)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestBulkMutationBoundary(t *testing.T) {
	s := testServer(t)
	for _, action := range []string{"identify-missing", "identify-stop", "metadata/refresh"} {
		path := "/api/movies/" + action
		movieAPIRequest(t, s, "POST", path, `{}`, false, 403, nil)
		movieAPIRequest(t, s, "GET", path, "", true, 405, nil)
		req, err := http.NewRequest("POST", s.URL()+path, strings.NewReader(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Arag-CSRF", s.token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "https://untrusted.invalid")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 403 {
			t.Fatalf("foreign origin accepted: %d", res.StatusCode)
		}
	}
}

func TestRefreshMetadataEndpoint(t *testing.T) {
	remote, _ := movieDAVFixture(t)
	p := &metadataTestProvider{enabled: true}
	s := metadataConnectedServer(t, remote.URL, t.TempDir(), p)
	movieAPIRequest(t, s, "POST", "/api/movies/metadata/refresh", `{}`, true, 400, nil)
	c := metadataScan(t, s)
	root := metadataRoot(t, c)
	movieAPIRequest(t, s, "POST", "/api/movies/identify", fmt.Sprintf(`{"id":%q,"tmdbId":42}`, root.ID), true, 200, nil)
	movieAPIRequest(t, s, "POST", "/api/movies/metadata/refresh", `{}`, true, 200, nil)
	c = bulkWait(t, s)
	if !c.Identification.Refreshing || c.Identification.Total != 1 || c.Identification.Identified != 1 || c.Identification.Error != "" {
		t.Fatalf("refresh: %+v", c.Identification)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.queries) != 0 || !reflect.DeepEqual(p.details, []int{42, 42}) {
		t.Fatalf("refresh searched or changed ID: queries %v, details %v", p.queries, p.details)
	}
}

func TestBulkCompletionAndPersistence(t *testing.T) {
	remote, _ := movieDAVFixture(t)
	cache := t.TempDir()
	p := &metadataTestProvider{enabled: true}
	s := metadataConnectedServer(t, remote.URL, cache, p)
	movieAPIRequest(t, s, "POST", "/api/movies/identify-missing", `{}`, true, 400, nil)
	c := metadataScan(t, s)
	p.mu.Lock()
	calls := len(p.queries)
	p.mu.Unlock()
	if calls != 0 {
		t.Fatal("scan automatically searched")
	}
	root := metadataRoot(t, c)
	movieAPIRequest(t, s, "POST", "/api/movies/identify", fmt.Sprintf(`{"id":%q,"tmdbId":42}`, root.ID), true, 200, nil)
	movieAPIRequest(t, s, "POST", "/api/movies/identify-missing", `{}`, true, 200, nil)
	c = bulkWait(t, s)
	if c.Identification.Total != 1 || c.Identification.Processed != 1 || c.Identification.Identified != 1 || c.Identification.Error != "" {
		t.Fatalf("progress: %+v", c.Identification)
	}
	for _, item := range c.Entries {
		if item.Metadata == nil || !reflect.DeepEqual(*item.Metadata, metadataTestMovie()) {
			t.Fatalf("metadata: %+v", item)
		}
	}
	for range 3 {
		movieAPIRequest(t, s, "GET", "/api/movies", "", false, 200, nil)
	}
	p.mu.Lock()
	searches, details := len(p.queries), append([]int(nil), p.details...)
	p.mu.Unlock()
	if searches != 1 || len(details) != 2 || details[0] != 42 || details[1] != 42 {
		t.Fatalf("searches=%d details=%v", searches, details)
	}
	movieAPIRequest(t, s, "POST", "/api/disconnect", `{}`, true, 200, nil)
	reloaded := metadataConnectedServer(t, remote.URL, cache, p)
	movieAPIRequest(t, reloaded, "GET", "/api/movies", "", false, 200, &c)
	for _, item := range c.Entries {
		if item.Metadata == nil || !reflect.DeepEqual(*item.Metadata, metadataTestMovie()) {
			t.Fatal("association lost on reconnect")
		}
	}
}

func TestBulkUnavailableAndNetworkFailure(t *testing.T) {
	remote, _ := movieDAVFixture(t)
	t.Run("disabled", func(t *testing.T) {
		p := &metadataTestProvider{}
		s := metadataConnectedServer(t, remote.URL, t.TempDir(), p)
		metadataScan(t, s)
		movieAPIRequest(t, s, "POST", "/api/movies/identify-missing", `{}`, true, 400, nil)
		p.mu.Lock()
		defer p.mu.Unlock()
		if len(p.queries) != 0 || len(p.details) != 0 {
			t.Fatal("disabled provider called")
		}
	})
	t.Run("failure", func(t *testing.T) {
		p := &metadataTestProvider{enabled: true, fail: true}
		s := metadataConnectedServer(t, remote.URL, t.TempDir(), p)
		metadataScan(t, s)
		movieAPIRequest(t, s, "POST", "/api/movies/identify-missing", `{}`, true, 200, nil)
		c := bulkWait(t, s)
		if c.Identification.Error == "" || strings.Contains(c.Identification.Error, metadataTestSecret) {
			t.Fatalf("unsafe or missing error: %+v", c.Identification)
		}
		for range 5 {
			movieAPIRequest(t, s, "GET", "/api/movies", "", false, 200, nil)
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if len(p.queries) != 1 || len(p.details) != 0 {
			t.Fatalf("failure retried: %v %v", p.queries, p.details)
		}
	})
}

// bulkBlockingProvider exposes the job context without making any network calls.
type bulkBlockingProvider struct {
	metadataTestProvider
	entered chan context.Context
	release chan struct{}
}

func (p *bulkBlockingProvider) Search(ctx context.Context, query, year string) ([]tmdb.Movie, error) {
	p.mu.Lock()
	p.queries = append(p.queries, [2]string{query, year})
	p.mu.Unlock()
	select {
	case p.entered <- ctx:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case <-p.release:
		return []tmdb.Movie{metadataTestMovie(), {ID: 99, Title: "Not selected"}}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func bulkConnectedServer(t *testing.T, remote, cache string, p library.MetadataProvider) *Server {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	b := library.New(ctx, func(ctx context.Context, _ library.Config) (library.Session, error) {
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
	if err := b.ConfigureMovies("films/", cache); err != nil {
		cancel()
		t.Fatal(err)
	}
	b.ConfigureMetadata(p)
	s, err := New(b)
	if err != nil {
		cancel()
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
			t.Error("bulk server did not stop")
		}
		s.Close()
	})
	movieAPIRequest(t, s, "POST", "/api/connect", `{"preset":"custom"}`, true, 200, nil)
	return s
}

func bulkEntered(t *testing.T, p *bulkBlockingProvider) context.Context {
	t.Helper()
	select {
	case ctx := <-p.entered:
		return ctx
	case <-time.After(5 * time.Second):
		t.Fatal("provider not entered")
		return nil
	}
}

func TestBulkJobLifetimeAndCancellation(t *testing.T) {
	for _, action := range []string{"complete", "identify-stop", "scan", "disconnect", "identify", "unidentify"} {
		t.Run(action, func(t *testing.T) {
			remote, _ := movieDAVFixture(t)
			p := &bulkBlockingProvider{metadataTestProvider: metadataTestProvider{enabled: true}, entered: make(chan context.Context, 4), release: make(chan struct{})}
			s := bulkConnectedServer(t, remote.URL, t.TempDir(), p)
			root := metadataRoot(t, metadataScan(t, s))
			reqCtx, cancel := context.WithCancel(context.Background())
			defer cancel()
			req, err := http.NewRequestWithContext(reqCtx, "POST", s.URL()+"/api/movies/identify-missing", strings.NewReader(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("X-Arag-CSRF", s.token)
			req.Header.Set("Content-Type", "application/json")
			client := &http.Client{Timeout: 5 * time.Second}
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			var started library.Catalog
			err = json.NewDecoder(res.Body).Decode(&started)
			res.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != 200 || !started.Identification.Running {
				t.Fatalf("start: %d %+v", res.StatusCode, started)
			}
			jobCtx := bulkEntered(t, p)
			cancel()
			if jobCtx.Err() != nil {
				t.Fatal("request lifetime canceled job")
			}
			movieAPIRequest(t, s, "POST", "/api/movies/identify-missing", `{}`, true, 200, nil)
			for range 3 {
				movieAPIRequest(t, s, "GET", "/api/movies", "", false, 200, nil)
			}
			p.mu.Lock()
			calls := len(p.queries)
			p.mu.Unlock()
			if calls != 1 {
				t.Fatalf("duplicate job: %d searches", calls)
			}
			if action == "complete" {
				close(p.release)
				c := bulkWait(t, s)
				if c.Identification.Identified != 2 {
					t.Fatalf("completion: %+v", c.Identification)
				}
				p.mu.Lock()
				defer p.mu.Unlock()
				if len(p.details) != 2 || p.details[0] != 42 || p.details[1] != 42 {
					t.Fatalf("not first result details: %v", p.details)
				}
				return
			}
			path := "/api/movies/" + action
			body := `{}`
			if action == "disconnect" {
				path = "/api/disconnect"
			}
			if action == "identify" {
				body = fmt.Sprintf(`{"id":%q,"tmdbId":42}`, root.ID)
			}
			if action == "unidentify" {
				body = fmt.Sprintf(`{"id":%q}`, root.ID)
			}
			movieAPIRequest(t, s, "POST", path, body, true, 200, nil)
			select {
			case <-jobCtx.Done():
			case <-time.After(5 * time.Second):
				t.Fatal("mutation did not cancel job")
			}
			if action == "disconnect" {
				return
			}
			c := bulkWait(t, s)
			if action == "identify-stop" {
				var again library.Catalog
				movieAPIRequest(t, s, "POST", path, body, true, 200, &again)
				if !again.Identification.Stopped || again.Identification != c.Identification {
					t.Fatalf("stop not idempotent: %+v", again.Identification)
				}
			}
			if action == "identify" && metadataRoot(t, c).Metadata == nil {
				t.Fatal("manual association lost")
			}
			if action == "unidentify" && metadataRoot(t, c).Metadata != nil {
				t.Fatal("removed association restored")
			}
		})
	}
}
