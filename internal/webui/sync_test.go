package webui

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/16ur/arag/internal/library"
)

func syncWait(t *testing.T, s *Server) library.Catalog {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var c library.Catalog
		movieAPIRequest(t, s, "GET", "/api/movies", "", false, 200, &c)
		if c.Sync.ID != 0 && !c.Sync.Running {
			return c
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("sync did not finish within five seconds")
	return library.Catalog{}
}

// The proxy keeps the shared DAV fixture while allowing a new remote file,
// a failed scan, or a blocked scan without using any external service.
func syncDAV(t *testing.T) (*httptest.Server, *atomic.Bool, *atomic.Int64, *atomic.Int32, chan context.Context) {
	t.Helper()
	base, _ := movieDAVFixture(t)
	added, calls, mode := new(atomic.Bool), new(atomic.Int64), new(atomic.Int32)
	entered := make(chan context.Context, 4)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		calls.Add(1)
		if r.URL.Path == "/dav/films/" {
			switch mode.Load() {
			case 1:
				http.Error(w, metadataTestSecret, 500)
				return
			case 2:
				select {
				case entered <- r.Context():
				case <-r.Context().Done():
				}
				select {
				case <-r.Context().Done():
				case <-time.After(5 * time.Second):
				}
				return
			}
		}
		req, err := http.NewRequestWithContext(r.Context(), r.Method, base.URL+r.URL.Path, nil)
		if err != nil {
			t.Error(err)
			return
		}
		req.Header = r.Header.Clone()
		res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
		if err != nil {
			return
		}
		defer res.Body.Close()
		var body strings.Builder
		_, _ = io.Copy(&body, res.Body)
		data := body.String()
		if added.Load() && r.URL.Path == "/dav/films/" {
			data = strings.Replace(data, "</d:multistatus>", `<d:response><d:href>/dav/films/New.2024.mkv</d:href><d:propstat><d:prop><d:resourcetype/><d:getcontentlength>42</d:getcontentlength></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`, 1)
		}
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(res.StatusCode)
		fmt.Fprint(w, data)
	}))
	t.Cleanup(s.Close)
	return s, added, calls, mode, entered
}

func TestSyncCompletionAndPersistence(t *testing.T) {
	remote, added, calls, _, _ := syncDAV(t)
	p := &metadataTestProvider{enabled: true}
	cache := t.TempDir()
	s := metadataConnectedServer(t, remote.URL, cache, p)
	c := metadataScan(t, s)
	if c.Sync.ID != 0 || c.Sync.Phase != "" {
		t.Fatalf("legacy scan started sync: %+v", c.Sync)
	}
	root := metadataRoot(t, c)
	movieAPIRequest(t, s, "POST", "/api/movies/identify", fmt.Sprintf(`{"id":%q,"tmdbId":42}`, root.ID), true, 200, nil)
	added.Store(true)
	movieAPIRequest(t, s, "POST", "/api/movies/sync", `{}`, true, 200, nil)
	c = syncWait(t, s)
	if c.Sync.Phase != "completed" || c.Sync.Error != "" || len(c.Entries) != 3 {
		t.Fatalf("sync: %+v", c)
	}
	for _, item := range c.Entries {
		if item.Metadata == nil || !reflect.DeepEqual(*item.Metadata, metadataTestMovie()) {
			t.Fatalf("missing or changed match: %+v", item)
		}
	}
	before := calls.Load()
	for range 3 {
		movieAPIRequest(t, s, "GET", "/api/movies", "", false, 200, nil)
	}
	if calls.Load() != before {
		t.Fatal("snapshot performed DAV requests")
	}
	p.mu.Lock()
	queries, details := len(p.queries), append([]int(nil), p.details...)
	p.mu.Unlock()
	if queries != 2 || len(details) != 3 {
		t.Fatalf("missing-only queries=%d details=%v", queries, details)
	}
	for _, id := range details {
		if id != 42 {
			t.Fatalf("wrong result selected: %v", details)
		}
	}
	movieAPIRequest(t, s, "POST", "/api/disconnect", `{}`, true, 200, nil)
	reloaded := metadataConnectedServer(t, remote.URL, cache, p)
	c = library.Catalog{}
	movieAPIRequest(t, reloaded, "GET", "/api/movies", "", false, 200, &c)
	if len(c.Entries) != 3 {
		t.Fatalf("entries not persisted: %+v", c)
	}
	for _, item := range c.Entries {
		if item.Metadata == nil || !reflect.DeepEqual(*item.Metadata, metadataTestMovie()) {
			t.Fatalf("association not persisted: %+v", item)
		}
	}
}

func TestSyncDisabledAndFailures(t *testing.T) {
	for _, scenario := range []string{"disabled", "scan-failure", "provider-failure"} {
		t.Run(scenario, func(t *testing.T) {
			remote, _, _, mode, _ := syncDAV(t)
			p := &metadataTestProvider{enabled: scenario != "disabled", fail: scenario == "provider-failure"}
			s := metadataConnectedServer(t, remote.URL, t.TempDir(), p)
			if scenario == "scan-failure" {
				mode.Store(1)
			}
			movieAPIRequest(t, s, "POST", "/api/movies/sync", `{}`, true, 200, nil)
			c := syncWait(t, s)
			if scenario == "disabled" {
				if c.Sync.Phase != "completed" || len(c.Entries) != 2 {
					t.Fatalf("scan-only sync: %+v", c)
				}
			} else if c.Sync.Phase != "error" || c.Sync.Error == "" {
				t.Fatalf("expected safe error: %+v", c.Sync)
			}
			if strings.Contains(fmt.Sprint(c), metadataTestSecret) {
				t.Fatal("secret leaked in snapshot")
			}
			if scenario != "provider-failure" {
				p.mu.Lock()
				defer p.mu.Unlock()
				if len(p.queries) != 0 || len(p.details) != 0 {
					t.Fatal("unexpected identification")
				}
			}
		})
	}
}

func TestSyncLifetimeStopAndRepeat(t *testing.T) {
	for _, phase := range []string{"scanning", "identifying"} {
		t.Run(phase, func(t *testing.T) {
			remote, _, calls, mode, entered := syncDAV(t)
			p := &bulkBlockingProvider{metadataTestProvider: metadataTestProvider{enabled: true}, entered: make(chan context.Context, 4), release: make(chan struct{})}
			s := bulkConnectedServer(t, remote.URL, t.TempDir(), p)
			if phase == "scanning" {
				mode.Store(2)
			}
			var start library.Catalog
			movieAPIRequest(t, s, "POST", "/api/movies/sync", `{}`, true, 200, &start)
			var job context.Context
			if phase == "identifying" {
				job = bulkEntered(t, p)
			} else {
				select {
				case job = <-entered:
				case <-time.After(5 * time.Second):
					t.Fatal("scan not entered")
				}
			}
			// The initiating HTTP response is already closed; work must remain alive.
			if job.Err() != nil {
				t.Fatal("HTTP lifetime canceled sync")
			}
			before := calls.Load()
			var repeat library.Catalog
			movieAPIRequest(t, s, "POST", "/api/movies/sync", `{}`, true, 200, &repeat)
			if repeat.Sync.ID != start.Sync.ID || !repeat.Sync.Running || repeat.Sync.Phase != phase {
				t.Fatalf("restarted sync: %+v", repeat.Sync)
			}
			for range 3 {
				movieAPIRequest(t, s, "GET", "/api/movies", "", false, 200, nil)
			}
			if calls.Load() != before {
				t.Fatal("repeat or snapshot restarted scan")
			}
			movieAPIRequest(t, s, "POST", "/api/movies/sync-stop", `{}`, true, 200, nil)
			select {
			case <-job.Done():
			case <-time.After(5 * time.Second):
				t.Fatal("stop did not cancel work")
			}
			close(p.release)
			c := syncWait(t, s)
			if c.Sync.Phase != "stopped" {
				t.Fatalf("stop: %+v", c.Sync)
			}
			movieAPIRequest(t, s, "POST", "/api/movies/sync-stop", `{}`, true, 200, &repeat)
			if repeat.Sync != c.Sync {
				t.Fatal("stop not idempotent")
			}
			p.mu.Lock()
			defer p.mu.Unlock()
			if len(p.details) != 0 {
				t.Fatal("details callback after cancellation")
			}
		})
	}
}

func TestSyncMutationBoundary(t *testing.T) {
	s := testServer(t)
	for _, action := range []string{"sync", "sync-stop"} {
		path := "/api/movies/" + action
		movieAPIRequest(t, s, "POST", path, `{}`, false, 403, nil)
		movieAPIRequest(t, s, "GET", path, "", true, 405, nil)
		for _, foreign := range []bool{false, true} {
			req, err := http.NewRequest("POST", s.URL()+path, strings.NewReader(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("X-Arag-CSRF", s.token)
			req.Header.Set("Content-Type", "text/plain")
			want := 415
			if foreign {
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Origin", "https://untrusted.invalid")
				want = 403
			}
			res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if res.StatusCode != want {
				t.Fatalf("%s boundary: got %d want %d", action, res.StatusCode, want)
			}
		}
	}
}
