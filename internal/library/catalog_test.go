package library_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/16ur/arag/internal/library"
	"github.com/16ur/arag/internal/webdav"
)

type catalogReader func(context.Context, *url.URL) ([]webdav.Entry, error)

func (f catalogReader) ReadDir(c context.Context, u *url.URL) ([]webdav.Entry, error) { return f(c, u) }
func catalogEntry(p string, dir bool) webdav.Entry {
	u, _ := url.Parse("https://example.test/dav/" + p)
	return webdav.Entry{Name: filepath.Base(p), URL: u, IsCollection: dir, Size: 42}
}
func catalogBrowser(t *testing.T, r library.Reader, source, dir, scope string) (*library.Browser, *opener) {
	t.Helper()
	p := &opener{}
	root, _ := url.Parse("https://example.test/dav/")
	b := library.New(context.Background(), func(context.Context, library.Config) (library.Session, error) {
		return library.Session{Root: root, Client: r, Player: p, Scope: scope}, nil
	}, nil)
	t.Cleanup(b.Close)
	if err := b.ConfigureMovies(source, dir); err != nil {
		t.Fatal(err)
	}
	connect(t, b)
	return b, p
}
func catalogSnapshot(t *testing.T, b *library.Browser) library.Catalog {
	t.Helper()
	c, e := b.Movies()
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func catalogWait(t *testing.T, b *library.Browser) library.Catalog {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		c := catalogSnapshot(t, b)
		if !c.Scanning {
			return c
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("scan did not finish")
	return library.Catalog{}
}
func catalogScan(t *testing.T, b *library.Browser) library.Catalog {
	t.Helper()
	if _, e := b.ScanMovies(); e != nil {
		t.Fatal(e)
	}
	return catalogWait(t, b)
}

func TestCatalogSourceValidation(t *testing.T) {
	for _, source := range []string{"", " ", "/films", "//host/films", "https://host/films", "../films", "a/../b", "./films", "a/./b", "films?q=1", "films#x", `a\b`, "a%2fb"} {
		t.Run(source, func(t *testing.T) {
			b := library.New(context.Background(), nil, nil)
			defer b.Close()
			if e := b.ConfigureMovies(source, ""); e == nil {
				t.Fatalf("accepted %q", source)
			}
		})
	}
	b := library.New(context.Background(), nil, nil)
	defer b.Close()
	if _, e := b.Movies(); e == nil {
		t.Fatal("disconnected snapshot accepted")
	}
	if _, e := b.ScanMovies(); e == nil {
		t.Fatal("disconnected scan accepted")
	}
	b, _ = catalogBrowser(t, catalogReader(func(context.Context, *url.URL) ([]webdav.Entry, error) { return nil, nil }), " films/// ", "", "account")
	if c := catalogSnapshot(t, b); c.Source != "films/" {
		t.Fatalf("source: %q", c.Source)
	}
	if e := b.ConfigureMovies("other", ""); e == nil {
		t.Fatal("configured connected browser")
	}
}

func TestCatalogRecursiveProgressAndCycleDedup(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	calls := make(chan string, 10)
	r := catalogReader(func(ctx context.Context, u *url.URL) ([]webdav.Entry, error) {
		calls <- u.Path
		switch u.Path {
		case "/dav/films/":
			return []webdav.Entry{catalogEntry("films/z.MKV", false), catalogEntry("films/readme.txt", false), catalogEntry("films/sub/", true), catalogEntry("films/", true)}, nil
		case "/dav/films/sub/":
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return []webdav.Entry{catalogEntry("films/sub/a.mp4", false), catalogEntry("films/z.MKV", false), catalogEntry("films/", true)}, nil
		}
		return nil, errors.New("unexpected directory")
	})
	b, p := catalogBrowser(t, r, "films", "", "account")
	if _, e := b.ScanMovies(); e != nil {
		t.Fatal(e)
	}
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("nested scan not reached")
	}
	c := catalogSnapshot(t, b)
	if !c.Scanning || c.Scanned != 1 || len(c.Entries) != 1 {
		t.Fatalf("progress: %+v", c)
	}
	c.Entries[0].Name = "mutated"
	if catalogSnapshot(t, b).Entries[0].Name != "z.MKV" {
		t.Fatal("snapshot aliases state")
	}
	if _, e := b.ScanMovies(); e != nil {
		t.Fatal(e)
	}
	close(release)
	c = catalogWait(t, b)
	if c.Error != "" || c.Scanned != 2 || len(c.Entries) != 2 || c.Entries[0].Name != "a.mp4" || c.Entries[1].Name != "z.MKV" || c.Updated == "" {
		t.Fatalf("result: %+v", c)
	}
	if len(calls) != 2 {
		t.Fatalf("cycle caused %d reads", len(calls))
	}
	if e := b.PlayMovie(c.Entries[0].ID); e != nil {
		t.Fatal(e)
	}
	if len(p.urls) != 1 || p.urls[0].Path != "/dav/films/sub/a.mp4" {
		t.Fatal("wrong playback")
	}
}

func TestCatalogRejectsUnsafeEntries(t *testing.T) {
	for _, raw := range []string{"https://evil.test/dav/films/a.mp4", "http://example.test/dav/films/a.mp4", "https://user:password@example.test/dav/films/a.mp4", "https://example.test/dav/films/a.mp4?secret=x", "https://example.test/dav/films/a.mp4#x", "https://example.test/dav/other/a.mp4", "https://example.test/dav/films/../a.mp4", "https://example.test/dav/films2/a.mp4", "https://example.test/dav/films/%2e%2e/a.mp4", ""} {
		t.Run(raw, func(t *testing.T) {
			var u *url.URL
			if raw != "" {
				u, _ = url.Parse(raw)
			}
			b, _ := catalogBrowser(t, catalogReader(func(context.Context, *url.URL) ([]webdav.Entry, error) {
				return []webdav.Entry{{Name: "a.mp4", URL: u}}, nil
			}), "films", "", "account")
			c := catalogScan(t, b)
			if c.Error == "" || len(c.Entries) != 0 || c.Updated != "" {
				t.Fatalf("unsafe entry published: %+v", c)
			}
		})
	}
}

func TestCatalogFailedRefreshRetainsPriorAndInvalidatesRemovedHandle(t *testing.T) {
	var fail bool
	var empty bool
	b, p := catalogBrowser(t, catalogReader(func(context.Context, *url.URL) ([]webdav.Entry, error) {
		if fail {
			return nil, errors.New("password=secret")
		}
		if empty {
			return nil, nil
		}
		return []webdav.Entry{catalogEntry("films/a.mp4", false)}, nil
	}), "films", "", "account")
	first := catalogScan(t, b)
	fail = true
	c := catalogScan(t, b)
	if c.Error == "" || strings.Contains(c.Error, "secret") || c.Updated != first.Updated || !reflect.DeepEqual(c.Entries, first.Entries) {
		t.Fatalf("failed refresh lost prior state: %+v", c)
	}
	fail = false
	empty = true
	c = catalogScan(t, b)
	if len(c.Entries) != 0 {
		t.Fatal("removed movie retained")
	}
	if e := b.PlayMovie(first.Entries[0].ID); e == nil {
		t.Fatal("stale handle played")
	}
	if _, e := b.SetMovieWatched(first.Entries[0].ID, true); e == nil {
		t.Fatal("stale handle marked")
	}
	if len(p.urls) != 0 {
		t.Fatal("stale playback reached player")
	}
}

func TestCatalogReconnectCancelsOldScan(t *testing.T) {
	entered, release, returned := make(chan context.Context, 1), make(chan struct{}), make(chan struct{})
	b, p := catalogBrowser(t, catalogReader(func(ctx context.Context, u *url.URL) ([]webdav.Entry, error) {
		entered <- ctx
		<-release
		defer close(returned)
		return []webdav.Entry{catalogEntry("films/old.mp4", false)}, nil
	}), "films", "", "account")
	if _, e := b.ScanMovies(); e != nil {
		t.Fatal(e)
	}
	var ctx context.Context
	select {
	case ctx = <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("scan not entered")
	}
	connect(t, b)
	if ctx.Err() == nil {
		t.Fatal("reconnect did not cancel scan")
	}
	close(release)
	<-returned
	// A new scan is unnecessary: the obsolete worker must never publish into this session.
	for i := 0; i < 20; i++ {
		c := catalogSnapshot(t, b)
		if c.Scanning || len(c.Entries) != 0 || c.Updated != "" {
			t.Fatalf("old scan published: %+v", c)
		}
		time.Sleep(time.Millisecond)
	}
	if len(p.urls) != 0 {
		t.Fatal("scan triggered playback")
	}
}

func TestCatalogPersistenceReloadPermissionsAndIsolation(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "catalog")
	r := catalogReader(func(context.Context, *url.URL) ([]webdav.Entry, error) {
		return []webdav.Entry{catalogEntry("films/a.mp4", false)}, nil
	})
	b, _ := catalogBrowser(t, r, "films", dir, "alice:credential-secret")
	first := catalogScan(t, b)
	if first.Error != "" {
		t.Fatal(first.Error)
	}
	files, e := os.ReadDir(dir)
	if e != nil || len(files) != 1 {
		t.Fatalf("atomic save left temporary files: %v %v", files, e)
	}
	file := filepath.Join(dir, files[0].Name())
	data, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	if !json.Valid(data) {
		t.Fatal("invalid persisted JSON")
	}
	for _, secret := range []string{"https://", "example.test", "alice", "credential-secret", "/dav/"} {
		if strings.Contains(string(data), secret) || strings.Contains(files[0].Name(), secret) {
			t.Fatalf("persisted sensitive value %q", secret)
		}
	}
	for _, p := range []string{dir, file} {
		info, e := os.Stat(p)
		if e != nil {
			t.Fatal(e)
		}
		if info.Mode().Perm()&0077 != 0 {
			t.Fatalf("insecure permissions on %s: %v", p, info.Mode())
		}
	}
	noNetwork := catalogReader(func(context.Context, *url.URL) ([]webdav.Entry, error) {
		t.Error("reload made network request")
		return nil, nil
	})
	reload, player := catalogBrowser(t, noNetwork, "films", dir, "alice:credential-secret")
	c := catalogSnapshot(t, reload)
	if c.Updated != first.Updated || len(c.Entries) != 1 || c.Entries[0].Name != "a.mp4" {
		t.Fatalf("reload: %+v", c)
	}
	if c.Entries[0].ID == first.Entries[0].ID {
		t.Fatal("session reused handle")
	}
	if e := reload.PlayMovie(first.Entries[0].ID); e == nil {
		t.Fatal("old session handle played")
	}
	if len(player.urls) != 0 {
		t.Fatal("stale handle reached player")
	}
	for _, v := range []struct{ source, scope string }{{"films", "bob"}, {"other", "alice:credential-secret"}} {
		other, _ := catalogBrowser(t, noNetwork, v.source, dir, v.scope)
		if len(catalogSnapshot(t, other).Entries) != 0 {
			t.Fatal("catalog leaked across source/account")
		}
	}
	if e := os.WriteFile(file, []byte(`{"version":1,"updated":"bad","entries":[]}`), 0600); e != nil {
		t.Fatal(e)
	}
	bad, _ := catalogBrowser(t, noNetwork, "films", dir, "alice:credential-secret")
	if c := catalogSnapshot(t, bad); c.Error == "" || len(c.Entries) != 0 {
		t.Fatalf("corrupt cache accepted: %+v", c)
	}
}

func TestCatalogPersistenceFailureKeepsMemory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "not-directory")
	if e := os.WriteFile(dir, []byte("x"), 0600); e != nil {
		t.Fatal(e)
	}
	b, _ := catalogBrowser(t, catalogReader(func(context.Context, *url.URL) ([]webdav.Entry, error) {
		return []webdav.Entry{catalogEntry("films/a.mp4", false)}, nil
	}), "films", dir, "account")
	c := catalogScan(t, b)
	if c.Error == "" || len(c.Entries) != 1 || c.Updated == "" {
		t.Fatalf("save failure discarded memory: %+v", c)
	}
}
