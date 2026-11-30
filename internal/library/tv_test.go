package library

import (
	"context"
	"fmt"
	"github.com/16ur/arag/internal/tmdb"
	"github.com/16ur/arag/internal/watched"
	"net/url"
	"path"
	"path/filepath"
	"testing"
	"time"

	"github.com/16ur/arag/internal/webdav"
)

func TestTVCoordinates(t *testing.T) {
	for _, test := range []struct {
		name, relative, title string
		s, e                  int
	}{
		{"Example.Show.S01E03.mkv", "Example Show/Season 1/Example.Show.S01E03.mkv", "Example Show", 1, 3},
		{"Example.Show.2x04.mp4", "Example Show/Season 2/Example.Show.2x04.mp4", "Example Show", 2, 4},
		{"S00E01.mkv", "Example Show/Season 0/S00E01.mkv", "Example Show", 0, 1},
	} {
		title, s, e, ok := tvCoordinates(test.name, test.relative)
		if !ok || title != test.title || s != test.s || e != test.e {
			t.Fatalf("%s: %q %d %d %v", test.name, title, s, e, ok)
		}
	}
	if _, _, _, ok := tvCoordinates("unknown.mkv", "unknown.mkv"); ok {
		t.Fatal("recognized unknown")
	}
}

type tvReader struct{}

func (tvReader) ReadDir(_ context.Context, u *url.URL) ([]webdav.Entry, error) {
	if u.Path != "/dav/tv/" {
		return nil, nil
	}
	names := []string{"Show.S01E03.mkv", "Show.2x04.mp4", "unknown.mkv"}
	entries := []webdav.Entry{}
	for _, name := range names {
		v := *u
		v.Path += name
		entries = append(entries, webdav.Entry{Name: name, URL: &v})
	}
	return entries, nil
}
func TestTVScanGroupingAndLifecycle(t *testing.T) {
	root, _ := url.Parse("https://example.test/dav/")
	b := New(context.Background(), nil, nil)
	defer b.Close()
	if err := b.ConfigureTVShows("tv", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	b.session = &Session{Root: root, Scope: "test", Client: tvReader{}}
	b.loadTVLocked()
	b.mu.Unlock()
	if _, err := b.ScanTVShows(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	var catalog TVCatalog
	for time.Now().Before(deadline) {
		catalog, _ = b.TVShows()
		if !catalog.Scanning {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if catalog.Scanning || len(catalog.Shows) != 1 || len(catalog.Unrecognized) != 1 || catalog.Shows[0].Total != 2 || len(catalog.Shows[0].Seasons) != 2 {
		t.Fatalf("catalog: %+v", catalog)
	}
	if err := b.ConfigureTVShows("other", ""); err == nil {
		t.Fatal("reconfigured connected library")
	}
	b.Close()
	if _, err := b.TVShows(); err == nil {
		t.Fatal("disconnected TV available")
	}
}

type groupedTVProvider struct {
	searches int
	query    string
}

func (p *groupedTVProvider) Configured() bool { return true }
func (p *groupedTVProvider) Search(_ context.Context, q, y string) ([]tmdb.Movie, error) {
	p.searches++
	p.query = q
	return []tmdb.Movie{{ID: 7, Title: "Example Show"}}, nil
}
func (p *groupedTVProvider) Details(context.Context, int) (tmdb.Movie, error) {
	return tmdb.Movie{ID: 7, Title: "Example Show"}, nil
}
func (p *groupedTVProvider) Poster(context.Context, string) ([]byte, string, error) {
	return nil, "", nil
}
func TestTVGroupedIdentificationAndRetention(t *testing.T) {
	root, _ := url.Parse("https://example.test/series/")
	makeEntry := func(relative string) webdav.Entry {
		u := *root
		u.Path += relative
		return webdav.Entry{Name: path.Base(relative), URL: &u}
	}
	entries := []webdav.Entry{makeEntry("Example Show/Season 1/S01E03.mkv"), makeEntry("Example Show/Season 2/S02E01.mkv")}
	p := &groupedTVProvider{}
	b := New(context.Background(), nil, nil)
	defer b.Close()
	b.tvMode = true
	b.provider = p
	b.session = &Session{Scope: "test"}
	b.ids = map[string]string{}
	b.movies.root = root
	b.movies.entries = entries
	b.movies.updated = time.Now().UTC().Format(time.RFC3339)
	if _, err := b.StartIdentification(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		b.mu.Lock()
		running := b.identification.progress.Running
		b.mu.Unlock()
		if !running {
			break
		}
		time.Sleep(time.Millisecond)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.identification.progress.Running || p.searches != 1 || p.query != "Example Show" || len(b.movies.metadata) != 2 {
		t.Fatalf("searches=%d query=%q progress=%+v metadata=%+v", p.searches, p.query, b.identification.progress, b.movies.metadata)
	}
	replacement := []webdav.Entry{makeEntry("Example Show/Season 3/S03E01.mkv")}
	retained := map[string]tmdb.Movie{}
	retainTVMetadata(root.Path, entries, replacement, b.movies.metadata, retained)
	if retained["Example Show/Season 3/S03E01.mkv"].ID != 7 {
		t.Fatal("lost association after representative removed")
	}
	b.movies.metadata["Example Show/Season 1/S01E03.mkv"] = tmdb.Movie{ID: 99, Title: "Manual"}
	if err := b.persistTVGroupLocked("Example Show/Season 2/S02E01.mkv", &tmdb.Movie{ID: 8, Title: "Automatic"}, true); err != nil {
		t.Fatal(err)
	}
	if b.movies.metadata["Example Show/Season 1/S01E03.mkv"].ID != 99 {
		t.Fatal("overwrote manual match")
	}
}

func TestSetSeasonWatched(t *testing.T) {
	for _, bulk := range []bool{false, true} {
		t.Run(fmt.Sprint(bulk), func(t *testing.T) {
			var h History = &seasonHistory{ids: map[string]bool{}}
			file := filepath.Join(t.TempDir(), "watched.json")
			if bulk {
				var err error
				h, err = watched.Open(file)
				if err != nil {
					t.Fatal(err)
				}
			}
			b := New(context.Background(), nil, h)
			defer b.Close()
			root, _ := url.Parse("https://example.test/tv/")
			child := New(context.Background(), nil, h)
			b.session = &Session{Scope: "test"}
			b.tv = child
			child.session = &Session{Scope: "test"}
			child.ids = map[string]string{}
			child.movies.root = root
			for _, name := range []string{"Show.S00E01.mkv", "Show.S01E01.mkv", "Show.S01E03.mkv", "Show.S02E01.mkv", "Other.S01E01.mkv", "unknown.mkv"} {
				u := *root
				u.Path += name
				child.movies.entries = append(child.movies.entries, webdav.Entry{Name: name, URL: &u})
			}
			catalog, err := b.TVShows()
			if err != nil {
				t.Fatal(err)
			}
			id := catalog.Shows[1].ID
			for _, invalid := range []struct {
				id     string
				season int
			}{{"", 1}, {"invalid", 1}, {id, -1}, {id, 3}, {catalog.Unrecognized[0].ID, 1}} {
				if _, err := b.SetSeasonWatched(invalid.id, invalid.season, true); err == nil {
					t.Fatalf("accepted %+v", invalid)
				}
			}
			if len(h.IDs()) != 0 {
				t.Fatal("invalid request changed history")
			}
			catalog, err = b.SetSeasonWatched(id, 1, true)
			if err != nil {
				t.Fatal(err)
			}
			if catalog.Shows[1].Watched != 2 || catalog.Shows[0].Watched != 0 || len(h.IDs()) != 2 {
				t.Fatalf("isolation: %+v", catalog)
			}
			if bulk {
				reopened, err := watched.Open(file)
				if err != nil || len(reopened.IDs()) != 2 {
					t.Fatal("season not persisted")
				}
			}
			catalog, err = b.SetSeasonWatched(id, 0, true)
			if err != nil || catalog.Shows[1].Watched != 3 {
				t.Fatalf("specials: %v %+v", err, catalog)
			}
			catalog, err = b.SetSeasonWatched(id, 1, false)
			if err != nil || catalog.Shows[1].Watched != 1 {
				t.Fatalf("unwatch: %v %+v", err, catalog)
			}
			b.Close()
			if _, err := b.SetSeasonWatched(id, 1, true); err == nil {
				t.Fatal("accepted disconnected session")
			}
		})
	}
}

type seasonHistory struct{ ids map[string]bool }

func (h *seasonHistory) IDs() []string {
	var ids []string
	for id, v := range h.ids {
		if v {
			ids = append(ids, id)
		}
	}
	return ids
}
func (h *seasonHistory) Set(id string, value bool) error { h.ids[id] = value; return nil }
