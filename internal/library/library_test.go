package library_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/16ur/arag/internal/library"
	"github.com/16ur/arag/internal/watched"
	"github.com/16ur/arag/internal/webdav"
)

type reader struct {
	calls   []*url.URL
	entries []webdav.Entry
	err     error
}

func (r *reader) ReadDir(_ context.Context, u *url.URL) ([]webdav.Entry, error) {
	r.calls = append(r.calls, u)
	return r.entries, r.err
}

type opener struct {
	contexts []context.Context
	urls     []*url.URL
	err      error
	closed   int
}

func (p *opener) Open(ctx context.Context, u *url.URL) error {
	p.contexts = append(p.contexts, ctx)
	p.urls = append(p.urls, u)
	return p.err
}
func (p *opener) Close() error { p.closed++; return nil }

type history struct {
	ids  map[string]bool
	err  error
	last string
}

func (h *history) IDs() []string {
	var ids []string
	for id, v := range h.ids {
		if v {
			ids = append(ids, id)
		}
	}
	return ids
}
func (h *history) Set(id string, v bool) error {
	h.last = id
	if h.err != nil {
		return h.err
	}
	h.ids[id] = v
	return nil
}
func entry(name string, dir bool) webdav.Entry {
	u, _ := url.Parse("https://alice:secret@example.test/private/" + name + "?token=hidden#fragment")
	return webdav.Entry{Name: name, URL: u, IsCollection: dir, Size: 42}
}
func connect(t *testing.T, b *library.Browser) library.Listing {
	t.Helper()
	l, e := b.Connect(context.Background(), library.Config{Preset: "custom"})
	if e != nil {
		t.Fatal(e)
	}
	return l
}
func item(t *testing.T, l library.Listing, name string) library.Item {
	t.Helper()
	for _, v := range l.Entries {
		if v.Name == name {
			return v
		}
	}
	t.Fatalf("missing %q in %+v", name, l)
	return library.Item{}
}
func snapshot(t *testing.T, b *library.Browser) library.Listing {
	t.Helper()
	l, ok := b.Snapshot()
	if !ok {
		t.Fatal("missing session")
	}
	return l
}

func TestConnectValidationAndSeedhost(t *testing.T) {
	for _, c := range []library.Config{{}, {Preset: "other"}, {Preset: "seedhost"}, {Preset: "seedhost", Username: "  "}, {Preset: "seedhost", Username: "."}, {Preset: "seedhost", Username: ".."}, {Preset: "seedhost", Username: "a/b"}, {Preset: "seedhost", Username: `a\b`}, {Preset: "seedhost", Username: "a?b"}, {Preset: "seedhost", Username: "a#b"}} {
		t.Run(c.Preset+"/"+c.Username, func(t *testing.T) {
			b := library.New(context.Background(), func(context.Context, library.Config) (library.Session, error) {
				t.Fatal("invalid config reached factory")
				return library.Session{}, nil
			}, nil)
			if _, err := b.Connect(context.Background(), c); err == nil {
				t.Fatal("expected validation error")
			}
			if _, ok := b.Snapshot(); ok {
				t.Fatal("invalid connection created session")
			}
		})
	}
	var got library.Config
	type key struct{}
	ctx := context.WithValue(context.Background(), key{}, "request")
	b := library.New(context.Background(), func(c context.Context, cfg library.Config) (library.Session, error) {
		if c.Value(key{}) != "request" {
			t.Error("factory lost request context")
		}
		got = cfg
		return library.Session{Client: &reader{}, Player: &opener{}}, nil
	}, nil)
	defer b.Close()
	if _, err := b.Connect(ctx, library.Config{Preset: "seedhost", Username: " alice smith ", Password: " untouched ", URL: "ignored"}); err != nil {
		t.Fatal(err)
	}
	if got.URL != "https://mud.seedhost.eu/alice%20smith/webdav" || got.Username != "alice smith" || got.Password != " untouched " {
		t.Fatalf("unexpected config: URL=%q username=%q", got.URL, got.Username)
	}
}

func TestListingOpaqueStableSortedAndDetached(t *testing.T) {
	entries := []webdav.Entry{entry("z.MKV", false), entry("Alpha", true), entry("b.mp4", false), {Name: "missing URL"}, entry("notes.txt", false)}
	b := library.New(context.Background(), func(context.Context, library.Config) (library.Session, error) {
		return library.Session{Client: &reader{}, Player: &opener{}, Entries: entries}, nil
	}, nil)
	defer b.Close()
	l := connect(t, b)
	if len(l.Entries) != 4 || l.Name != "WebDAV" || len(l.Breadcrumbs) != 1 || l.Breadcrumbs[0].ID != "" {
		t.Fatalf("unexpected listing: %+v", l)
	}
	if got := []string{l.Entries[0].Name, l.Entries[1].Name, l.Entries[2].Name, l.Entries[3].Name}; !reflect.DeepEqual(got, []string{"Alpha", "b.mp4", "notes.txt", "z.MKV"}) {
		t.Fatal(got)
	}
	seen := map[string]bool{}
	for _, v := range l.Entries {
		raw, err := hex.DecodeString(v.ID)
		if err != nil || len(raw) != 16 || seen[v.ID] {
			t.Fatalf("invalid opaque ID %q", v.ID)
		}
		seen[v.ID] = true
		if v.Size != 42 {
			t.Fatal("size lost")
		}
	}
	if !item(t, l, "z.MKV").Video || item(t, l, "notes.txt").Video {
		t.Fatal("video classification")
	}
	data, _ := json.Marshal(l)
	for _, secret := range []string{"https:", "example.test", "secret", "private", "hidden", "fragment"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("listing exposed %q", secret)
		}
	}
	if !reflect.DeepEqual(l, snapshot(t, b)) {
		t.Fatal("IDs changed on snapshot")
	}
	l.Entries[0].Name = "mutated"
	l.Breadcrumbs[0].Name = "mutated"
	if snapshot(t, b).Breadcrumbs[0].Name != "WebDAV" || snapshot(t, b).Entries[0].Name != "Alpha" {
		t.Fatal("snapshot aliases internal state")
	}
}

func TestBrowseAncestorsRootAndErrorsPreserveState(t *testing.T) {
	r := &reader{}
	folder := entry("folder", true)
	child := entry("child", true)
	video := entry("movie.mp4", false)
	b := library.New(context.Background(), func(context.Context, library.Config) (library.Session, error) {
		return library.Session{Client: r, Player: &opener{}, Entries: []webdav.Entry{folder, video}}, nil
	}, nil)
	defer b.Close()
	if _, err := b.Browse(context.Background(), ""); err == nil {
		t.Fatal("browse disconnected")
	}
	root := connect(t, b)
	folderID := item(t, root, "folder").ID
	for _, id := range []string{"unknown", item(t, root, "movie.mp4").ID} {
		if _, err := b.Browse(context.Background(), id); err == nil {
			t.Fatal("invalid folder accepted")
		}
	}
	if len(r.calls) != 0 {
		t.Fatal("invalid folder made request")
	}
	r.entries = []webdav.Entry{child}
	l, err := b.Browse(context.Background(), folderID)
	if err != nil {
		t.Fatal(err)
	}
	if r.calls[0] != folder.URL || len(l.Breadcrumbs) != 2 {
		t.Fatal("wrong folder target")
	}
	childID := item(t, l, "child").ID
	r.entries = nil
	l, err = b.Browse(context.Background(), childID)
	if err != nil || len(l.Breadcrumbs) != 3 {
		t.Fatalf("child browse: %+v %v", l, err)
	}
	before := snapshot(t, b)
	r.err = errors.New("offline")
	for _, id := range []string{"", folderID} {
		if _, err := b.Browse(context.Background(), id); !errors.Is(err, r.err) {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(before, snapshot(t, b)) {
			t.Fatal("failed browse changed state")
		}
	}
	r.err = nil
	r.entries = []webdav.Entry{child}
	l, err = b.Browse(context.Background(), folderID)
	if err != nil || len(l.Breadcrumbs) != 2 || item(t, l, "child").ID != childID {
		t.Fatal("ancestor navigation failed")
	}
	r.entries = []webdav.Entry{folder}
	l, err = b.Browse(context.Background(), "")
	if err != nil || len(l.Breadcrumbs) != 1 || r.calls[len(r.calls)-1] != nil || item(t, l, "folder").ID != folderID {
		t.Fatal("root navigation failed")
	}
}

func TestWatchedCompatibilityAndFailures(t *testing.T) {
	video, folder, text := entry("movie.mp4", false), entry("folder", true), entry("notes.txt", false)
	key, _ := watched.EntryID("scope", video)
	h := &history{ids: map[string]bool{key: true}}
	b := library.New(context.Background(), func(context.Context, library.Config) (library.Session, error) {
		return library.Session{Client: &reader{}, Player: &opener{}, Entries: []webdav.Entry{video, folder, text}, Scope: "scope"}, nil
	}, h)
	defer b.Close()
	l := connect(t, b)
	id := item(t, l, video.Name).ID
	if !item(t, l, video.Name).Watched || id == key {
		t.Fatal("history compatibility or separation failed")
	}
	l, err := b.SetWatched(id, false)
	if err != nil || item(t, l, video.Name).Watched || h.last != key {
		t.Fatal("unmark failed")
	}
	folderID := item(t, l, folder.Name).ID
	l, err = b.SetWatched(folderID, true)
	folderKey, _ := watched.EntryID("scope", folder)
	if err != nil || !item(t, l, folder.Name).Watched || h.last != folderKey {
		t.Fatal("directory mark failed")
	}
	before := snapshot(t, b)
	h.err = errors.New("secret storage failure")
	if _, err = b.SetWatched(id, true); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("history error not sanitized")
	}
	if !reflect.DeepEqual(before, snapshot(t, b)) {
		t.Fatal("failed save changed state")
	}
	for _, bad := range []string{"", "unknown", item(t, l, text.Name).ID} {
		if _, err := b.SetWatched(bad, true); err == nil {
			t.Fatal("invalid mark accepted")
		}
	}
}

func TestPlaybackLifetimeReplacementAndFailures(t *testing.T) {
	app, cancelApp := context.WithCancel(context.Background())
	defer cancelApp()
	request, cancelRequest := context.WithCancel(context.Background())
	defer cancelRequest()
	p := &opener{}
	r := &reader{}
	video := entry("movie.mp4", false)
	folder := entry("folder", true)
	session := library.Session{Client: r, Player: p, Entries: []webdav.Entry{video, folder, entry("notes.txt", false)}}
	var factoryErr error
	b := library.New(app, func(context.Context, library.Config) (library.Session, error) { return session, factoryErr }, nil)
	defer b.Close()
	if err := b.Play("unknown"); err == nil {
		t.Fatal("played while disconnected")
	}
	l, err := b.Connect(request, library.Config{Preset: "custom"})
	if err != nil {
		t.Fatal(err)
	}
	id := item(t, l, video.Name).ID
	for _, bad := range []string{"", "unknown", item(t, l, folder.Name).ID, item(t, l, "notes.txt").ID} {
		if err := b.Play(bad); err == nil {
			t.Fatal("invalid play accepted")
		}
	}
	if len(p.contexts) != 0 {
		t.Fatal("invalid play called player")
	}
	if err := b.Play(id); err != nil {
		t.Fatal(err)
	}
	first := p.contexts[0]
	cancelRequest()
	if first.Err() != nil || p.urls[0] != video.URL {
		t.Fatal("playback tied to request or wrong URL")
	}
	p.err = errors.New("secret player details")
	if err := b.Play(id); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("player error not sanitized")
	}
	if first.Err() != nil || p.contexts[1].Err() == nil {
		t.Fatal("failed play did not preserve old/cancel new context")
	}
	factoryErr = errors.New("authentication failed")
	before := snapshot(t, b)
	if _, err := b.Connect(context.Background(), library.Config{Preset: "custom"}); err == nil {
		t.Fatal("failed connect accepted")
	}
	if first.Err() != nil || p.closed != 0 || !reflect.DeepEqual(before, snapshot(t, b)) {
		t.Fatal("failed connect replaced session")
	}
	factoryErr = nil
	for _, invalid := range []library.Session{{Client: r}, {Player: &opener{}}} {
		session = invalid
		if _, err := b.Connect(context.Background(), library.Config{Preset: "custom"}); err == nil {
			t.Fatal("incomplete session accepted")
		}
		if first.Err() != nil || !reflect.DeepEqual(before, snapshot(t, b)) {
			t.Fatal("incomplete session replaced old session")
		}
	}
	p.err = nil
	if err := b.Play(id); err != nil {
		t.Fatal(err)
	}
	second := p.contexts[2]
	if first.Err() == nil || second.Err() != nil {
		t.Fatal("successful play did not replace lifetime")
	}
	r.entries = nil
	if _, err := b.Browse(context.Background(), item(t, l, folder.Name).ID); err != nil {
		t.Fatal(err)
	}
	if err := b.Play(id); err == nil {
		t.Fatal("played stale video")
	}
	if _, err := b.SetWatched(id, true); err == nil {
		t.Fatal("marked stale video")
	}
	next := &opener{}
	session = library.Session{Client: r, Player: next, Entries: []webdav.Entry{video}}
	fresh := connect(t, b)
	if second.Err() == nil || p.closed != 1 {
		t.Fatal("replacement did not close playback")
	}
	if item(t, fresh, video.Name).ID == id {
		t.Fatal("replacement reused opaque ID")
	}
	if err := b.Play(id); err == nil {
		t.Fatal("old session ID accepted")
	}
	if err := b.Play(item(t, fresh, video.Name).ID); err != nil {
		t.Fatal(err)
	}
	cancelApp()
	if next.contexts[0].Err() == nil {
		t.Fatal("playback outlived application")
	}
	b.Close()
	b.Close()
	if next.closed != 1 {
		t.Fatal("close not idempotent")
	}
	if _, ok := b.Snapshot(); ok {
		t.Fatal("session survived close")
	}
	if err := b.Play(id); err == nil {
		t.Fatal("play after close")
	}
}

func TestDisconnectCancelsLivePlaybackAndMissingHistory(t *testing.T) {
	p := &opener{}
	video := entry("movie.mkv", false)
	b := library.New(context.Background(), func(context.Context, library.Config) (library.Session, error) {
		return library.Session{Client: &reader{}, Player: p, Entries: []webdav.Entry{video}}, nil
	}, nil)
	l := connect(t, b)
	id := item(t, l, video.Name).ID
	if _, err := b.SetWatched(id, true); err == nil {
		t.Fatal("nil history accepted")
	}
	if err := b.Play(id); err != nil {
		t.Fatal(err)
	}
	b.Close()
	if p.contexts[0].Err() == nil || p.closed != 1 {
		t.Fatal("disconnect did not release playback")
	}
}
