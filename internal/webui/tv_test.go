package webui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/16ur/arag/internal/library"
)

func TestTVAPIMutationBoundary(t *testing.T) {
	s := testServer(t)
	for _, action := range []string{"scan", "sync", "sync-stop", "play", "watched", "season-watched", "search", "identify", "unidentify"} {
		movieAPIRequest(t, s, "POST", "/api/tv-shows/"+action, `{}`, false, http.StatusForbidden, nil)
		movieAPIRequest(t, s, "GET", "/api/tv-shows/"+action, "", true, http.StatusMethodNotAllowed, nil)
	}
}

func TestTVAPIReadOnlyIntegration(t *testing.T) {
	dirs := map[string][]string{
		"/dav/":                         {"series/"},
		"/dav/series/":                  {"Example/", "Unknown.mp4"},
		"/dav/series/Example/":          {"Season%201/", "Season%202/"},
		"/dav/series/Example/Season 1/": {"Example.S01E03.mkv", "Example.S01E04.mkv"},
		"/dav/series/Example/Season 2/": {"Example.2x01.mp4"},
	}
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PROPFIND" || r.Header.Get("Depth") != "1" {
			t.Errorf("unexpected remote mutation/request: %s", r.Method)
			w.WriteHeader(405)
			return
		}
		children, ok := dirs[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(207)
		fmt.Fprint(w, `<d:multistatus xmlns:d="DAV:">`)
		for _, name := range append([]string{""}, children...) {
			resource := ""
			if name == "" || strings.HasSuffix(name, "/") {
				resource = "<d:collection/>"
			}
			fmt.Fprintf(w, `<d:response><d:href>%s%s</d:href><d:propstat><d:prop><d:resourcetype>%s</d:resourcetype><d:getcontentlength>42</d:getcontentlength></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`, r.URL.EscapedPath(), name, resource)
		}
		fmt.Fprint(w, `</d:multistatus>`)
	}))
	defer remote.Close()
	p := new(movieTestPlayer)
	s := movieConnectedServer(t, remote.URL, t.TempDir(), filepath.Join(t.TempDir(), "watched.json"), p)
	var c library.TVCatalog
	movieAPIRequest(t, s, "POST", "/api/tv-shows/scan", `{}`, true, 200, &c)
	deadline := time.Now().Add(5 * time.Second)
	for {
		movieAPIRequest(t, s, "GET", "/api/tv-shows", "", false, 200, &c)
		if !c.Scanning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("TV scan timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(c.Shows) != 1 || len(c.Shows[0].Seasons) != 2 || len(c.Unrecognized) != 1 {
		t.Fatalf("unexpected grouped catalog: %+v", c)
	}
	id := c.Shows[0].Seasons[0].Episodes[0].ID
	movieAPIRequest(t, s, "POST", "/api/tv-shows/watched", fmt.Sprintf(`{"id":%q,"watched":true}`, id), true, 200, &c)
	if c.Shows[0].Watched != 1 || c.Shows[0].Total != 3 {
		t.Fatalf("incorrect progress: %+v", c.Shows[0])
	}
	showID := c.Shows[0].ID
	movieAPIRequest(t, s, "POST", "/api/tv-shows/season-watched", fmt.Sprintf(`{"id":%q,"season":1,"watched":true}`, showID), true, 200, &c)
	if c.Shows[0].Watched != 2 || c.Shows[0].Seasons[1].Episodes[0].Watched || c.Unrecognized[0].Watched {
		t.Fatalf("season action changed unrelated videos: %+v", c)
	}
	movieAPIRequest(t, s, "POST", "/api/tv-shows/season-watched", fmt.Sprintf(`{"id":%q,"season":1,"watched":false}`, showID), true, 200, &c)
	if c.Shows[0].Watched != 0 {
		t.Fatalf("season action did not clear watched status: %+v", c)
	}
	for _, body := range []string{
		fmt.Sprintf(`{"id":%q,"watched":true}`, showID),
		fmt.Sprintf(`{"id":%q,"season":null,"watched":true}`, showID),
		fmt.Sprintf(`{"id":%q,"season":-1,"watched":true}`, showID),
		fmt.Sprintf(`{"id":%q,"season":99,"watched":true}`, showID),
		`{"id":"unknown","season":1,"watched":true}`,
	} {
		movieAPIRequest(t, s, "POST", "/api/tv-shows/season-watched", body, true, 400, nil)
	}
	movieAPIRequest(t, s, "POST", "/api/tv-shows/play", fmt.Sprintf(`{"id":%q}`, id), true, 200, nil)
	movieAPIRequest(t, s, "POST", "/api/tv-shows/play", fmt.Sprintf(`{"id":%q}`, c.Unrecognized[0].ID), true, 200, nil)
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.paths) != 2 || !strings.HasSuffix(p.paths[1], "Unknown.mp4") {
		t.Fatalf("incorrect playback: %v", p.paths)
	}
}
