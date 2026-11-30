// Package library coordinates browsing and external playback independently of UI.
package library

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/url"
	"sort"
	"strings"
	"sync"

	"github.com/16ur/arag/internal/player"
	"github.com/16ur/arag/internal/tmdb"
	"github.com/16ur/arag/internal/watched"
	"github.com/16ur/arag/internal/webdav"
)

// Reader lists a WebDAV directory.
type Reader interface {
	ReadDir(context.Context, *url.URL) ([]webdav.Entry, error)
}

// History stores opaque watched identifiers.
type History interface {
	IDs() []string
	Set(string, bool) error
}

// Session holds authenticated dependencies and the initially loaded root.
type Session struct {
	Username string
	Root     *url.URL
	Client   Reader
	Player   player.Player
	Entries  []webdav.Entry
	Scope    string
}

// Config contains credentials for one connection attempt.
type Config struct {
	URL      string `json:"url"`
	Username string `json:"username"`
	Password string `json:"password"`
	Preset   string `json:"preset"`
}

// Factory authenticates and loads a session without depending on presentation.
type Factory func(context.Context, Config) (Session, error)

// Item is a safe browser representation; remote URLs never cross this boundary.
type Item struct {
	Metadata  *tmdb.Movie `json:"metadata,omitempty"`
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	Directory bool        `json:"directory"`
	Video     bool        `json:"video"`
	Size      int64       `json:"size"`
	Watched   bool        `json:"watched"`
}

// Crumb describes an ancestor that can be revisited.
type Crumb struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Listing contains the current directory and its visible ancestors.
type Listing struct {
	Username    string  `json:"username"`
	Name        string  `json:"name"`
	Breadcrumbs []Crumb `json:"breadcrumbs"`
	Entries     []Item  `json:"entries"`
}

// Browser owns one serialized local browsing session.
type Browser struct {
	tv             *Browser
	tvMode         bool
	syncProgress   SyncProgress
	syncGeneration uint64
	syncWatch      func() bool
	identification identificationState
	provider       MetadataProvider
	posters        map[string]bool
	movies         movieState
	mu             sync.Mutex
	ctx            context.Context
	factory        Factory
	history        History
	session        *Session
	entries        []webdav.Entry
	known          map[string]webdav.Entry
	ids            map[string]string
	crumbs         []Crumb
	cancel         context.CancelFunc
}

// New creates a browser whose playback lifetime follows ctx, not HTTP requests.
func New(ctx context.Context, factory Factory, history History) *Browser {
	return &Browser{ctx: ctx, factory: factory, history: history}
}

// Connect replaces the active session only after authentication succeeds.
func (b *Browser) Connect(ctx context.Context, config Config) (Listing, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	config.Username = strings.TrimSpace(config.Username)
	config.URL = strings.TrimSpace(config.URL)
	if config.Preset == "seedhost" {
		if config.Username == "" || strings.ContainsAny(config.Username, "/\\?#") || config.Username == "." || config.Username == ".." {
			return Listing{}, errors.New("Enter a valid Seedhost username.")
		}
		config.URL = "https://mud.seedhost.eu/" + url.PathEscape(config.Username) + "/webdav"
	} else if config.Preset != "custom" {
		return Listing{}, errors.New("Select a valid server preset.")
	}
	session, err := b.factory(ctx, config)
	if err != nil {
		return Listing{}, err
	}
	if session.Client == nil || session.Player == nil {
		return Listing{}, errors.New("Connection service is unavailable.")
	}
	b.closeLocked()
	session.Username = config.Username
	b.session = &session
	b.known = make(map[string]webdav.Entry)
	b.ids = make(map[string]string)
	b.crumbs = []Crumb{{Name: "WebDAV"}}
	b.entries = session.Entries
	b.loadMoviesLocked()
	b.loadTVLocked()
	return b.listingLocked(), nil
}

// Snapshot returns current state without performing remote requests.
func (b *Browser) Snapshot() (Listing, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.session == nil {
		return Listing{}, false
	}
	return b.listingLocked(), true
}

// Browse loads a known folder or the configured root.
func (b *Browser) Browse(ctx context.Context, id string) (Listing, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.session == nil {
		return Listing{}, errors.New("Connect to a WebDAV server first.")
	}
	var target *url.URL
	crumb := Crumb{Name: "WebDAV"}
	if id != "" {
		entry, ok := b.known[id]
		if !ok || !entry.IsCollection {
			return Listing{}, errors.New("Folder is unavailable. Refresh and try again.")
		}
		target = entry.URL
		crumb = Crumb{ID: id, Name: entry.Name}
	}
	entries, err := b.session.Client.ReadDir(ctx, target)
	if err != nil {
		return Listing{}, err
	}
	index := -1
	for i, c := range b.crumbs {
		if c.ID == id {
			index = i
			break
		}
	}
	if index >= 0 {
		b.crumbs = b.crumbs[:index+1]
	} else {
		b.crumbs = append(b.crumbs, crumb)
	}
	b.entries = entries
	return b.listingLocked(), nil
}

// Play opens a currently listed video with an application-lifetime context.
func (b *Browser) Play(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, err := b.currentLocked(id)
	if err != nil {
		return err
	}
	if entry.IsCollection || !watched.IsVideo(entry.Name) {
		return errors.New("Only MKV and MP4 videos can be opened.")
	}
	ctx, cancel := context.WithCancel(b.ctx)
	if err := b.session.Player.Open(ctx, entry.URL); err != nil {
		cancel()
		return errors.New("Could not open IINA. Check that IINA is installed and try again.")
	}
	if b.cancel != nil {
		b.cancel()
	}
	b.cancel = cancel
	return nil
}

// SetWatched persists a manual mark without changing remote content.
func (b *Browser) SetWatched(id string, value bool) (Listing, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, err := b.currentLocked(id)
	if err != nil {
		return Listing{}, err
	}
	key, ok := watched.EntryID(b.session.Scope, entry)
	if !ok || b.history == nil {
		return Listing{}, errors.New("Watched history is unavailable for this item.")
	}
	if err := b.history.Set(key, value); err != nil {
		return Listing{}, errors.New("Could not save watched status.")
	}
	return b.listingLocked(), nil
}

// Close releases credentials and stops active playback proxy sessions.
func (b *Browser) Close() { b.mu.Lock(); defer b.mu.Unlock(); b.closeLocked() }
func (b *Browser) closeLocked() {
	b.stopMoviesLocked()
	if b.tv != nil {
		b.tv.mu.Lock()
		b.tv.closeTVLocked()
		b.tv.mu.Unlock()
	}
	b.posters = nil
	if b.cancel != nil {
		b.cancel()
		b.cancel = nil
	}
	if b.session != nil {
		if closer, ok := b.session.Player.(interface{ Close() error }); ok {
			_ = closer.Close()
		}
	}
	b.session = nil
	b.entries = nil
	b.known = nil
	b.ids = nil
	b.crumbs = nil
}
func (b *Browser) currentLocked(id string) (webdav.Entry, error) {
	if b.session != nil {
		for _, entry := range b.entries {
			if entry.URL != nil && b.ids[entry.URL.String()] == id && id != "" {
				return entry, nil
			}
		}
	}
	return webdav.Entry{}, errors.New("Item is no longer available in this folder.")
}
func (b *Browser) listingLocked() Listing {
	marks := map[string]bool{}
	if b.history != nil {
		for _, id := range b.history.IDs() {
			marks[id] = true
		}
	}
	result := Listing{Username: b.session.Username, Name: b.crumbs[len(b.crumbs)-1].Name, Breadcrumbs: append([]Crumb(nil), b.crumbs...), Entries: []Item{}}
	for _, e := range b.entries {
		if e.URL == nil {
			continue
		}
		key := e.URL.String()
		id := b.ids[key]
		if id == "" {
			token := [16]byte{}
			rand.Read(token[:])
			id = hex.EncodeToString(token[:])
			b.ids[key] = id
		}
		b.known[id] = e
		mark, _ := watched.EntryID(b.session.Scope, e)
		result.Entries = append(result.Entries, Item{ID: id, Name: e.Name, Directory: e.IsCollection, Video: !e.IsCollection && watched.IsVideo(e.Name), Size: max(0, e.Size), Watched: marks[mark]})
	}
	sort.SliceStable(result.Entries, func(i, j int) bool {
		a, c := result.Entries[i], result.Entries[j]
		if a.Directory != c.Directory {
			return a.Directory
		}
		return strings.ToLower(a.Name) < strings.ToLower(c.Name)
	})
	return result
}
