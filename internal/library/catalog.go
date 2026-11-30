package library

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/16ur/arag/internal/tmdb"
	"github.com/16ur/arag/internal/watched"
	"github.com/16ur/arag/internal/webdav"
)

// Catalog is a snapshot of the local Movies collection and background progress.
type Catalog struct {
	Sync           SyncProgress           `json:"sync"`
	Identification IdentificationProgress `json:"identification"`
	TMDBConfigured bool                   `json:"tmdbConfigured"`
	Source         string                 `json:"source"`
	Scanning       bool                   `json:"scanning"`
	Scanned        int                    `json:"scanned"`
	Error          string                 `json:"error"`
	Updated        string                 `json:"updated"`
	Entries        []Item                 `json:"entries"`
}
type movieState struct {
	metadata                map[string]tmdb.Movie
	source, directory, file string
	root                    *url.URL
	entries                 []webdav.Entry
	progress                []webdav.Entry
	scanned                 int
	updated, problem        string
	cancel                  context.CancelFunc
	generation              uint64
}
type cachedMovie struct {
	Metadata *tmdb.Movie `json:"metadata,omitempty"`
	Path     string      `json:"path"`
	Name     string      `json:"name"`
	Size     int64       `json:"size"`
}
type cachedCatalog struct {
	Version int           `json:"version"`
	Updated string        `json:"updated"`
	Entries []cachedMovie `json:"entries"`
}

// ConfigureMovies sets a relative WebDAV source and a local persistence directory.
// Call it before connecting. An empty directory disables disk persistence.
func (b *Browser) ConfigureMovies(source, directory string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.session != nil {
		return errors.New("configure Movies before connecting")
	}
	source = strings.TrimSpace(source)
	u, err := url.Parse(source)
	if err != nil || u.IsAbs() || u.Host != "" || u.RawQuery != "" || u.Fragment != "" || strings.HasPrefix(source, "/") || strings.ContainsAny(source, "\\%") {
		return errors.New("Movies source must be a relative folder path")
	}
	for _, part := range strings.Split(source, "/") {
		if part == ".." || part == "." {
			return errors.New("Movies source must not contain traversal segments")
		}
	}
	if strings.Trim(source, "/") == "" {
		return errors.New("Movies source must not be empty")
	}
	b.movies.source = strings.TrimRight(source, "/") + "/"
	b.movies.directory = directory
	return nil
}

func (b *Browser) stopMoviesLocked() {
	b.stopSyncLocked()
	b.syncProgress = SyncProgress{}
	b.stopIdentificationLocked()
	b.identification.progress = IdentificationProgress{}
	if b.movies.cancel != nil {
		b.movies.cancel()
	}
	source, directory, generation := b.movies.source, b.movies.directory, b.movies.generation+1
	b.movies = movieState{source: source, directory: directory, generation: generation}
}
func (b *Browser) loadMoviesLocked() {
	m := &b.movies
	if m.source == "" {
		m.source = "films/"
	}
	if b.session.Root == nil {
		return
	}
	root := *b.session.Root
	if root.User != nil || root.RawQuery != "" || root.Fragment != "" || root.Host == "" || (root.Scheme != "http" && root.Scheme != "https") {
		return
	}
	root.Path = strings.TrimRight(root.Path, "/") + "/" + m.source
	root.RawPath = ""
	m.root = &root
	if m.directory == "" {
		return
	}
	digest := sha256.Sum256([]byte(b.session.Scope + "\x00" + m.source))
	m.file = filepath.Join(m.directory, hex.EncodeToString(digest[:])+".json")
	info, err := os.Stat(m.file)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil || info.Size() > 32<<20 {
		m.problem = "Could not load the saved catalog. Scan the library to rebuild it."
		return
	}
	contents, err := os.ReadFile(m.file)
	var cache cachedCatalog
	if err != nil || json.Unmarshal(contents, &cache) != nil || cache.Version != 1 || len(cache.Entries) > 100000 {
		m.problem = "Could not load the saved catalog. Scan the library to rebuild it."
		return
	}
	if _, err := time.Parse(time.RFC3339, cache.Updated); err != nil {
		m.problem = "Could not load the saved catalog. Scan the library to rebuild it."
		return
	}
	m.metadata = map[string]tmdb.Movie{}
	entries := []webdav.Entry{}
	for _, item := range cache.Entries {
		if item.Metadata != nil && validMetadata(*item.Metadata) {
			m.metadata[item.Path] = tmdb.CloneMovie(*item.Metadata)
		}
		if item.Path == "" || path.Clean(item.Path) != item.Path || strings.HasPrefix(item.Path, "/") || item.Path == ".." || strings.HasPrefix(item.Path, "../") || strings.ContainsAny(item.Path, "\\\x00") || item.Size < 0 || !watched.IsVideo(item.Name) {
			m.problem = "The saved catalog is invalid. Scan the library to rebuild it."
			return
		}
		u := root
		u.Path = root.Path + item.Path
		u.RawPath = ""
		entries = append(entries, webdav.Entry{Name: item.Name, URL: &u, Size: item.Size})
	}
	m.entries = entries
	m.updated = cache.Updated
}

// Movies returns the cached collection without starting any network request.
func (b *Browser) Movies() (Catalog, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.session == nil {
		return Catalog{}, errors.New("Connect to a WebDAV server first.")
	}
	return b.moviesLocked(), nil
}
func (b *Browser) moviesLocked() Catalog {
	m := &b.movies
	entries := m.entries
	if m.updated == "" && m.cancel != nil {
		entries = m.progress
	}
	marks := map[string]bool{}
	if b.history != nil {
		for _, id := range b.history.IDs() {
			marks[id] = true
		}
	}
	result := Catalog{Sync: b.syncProgress, Identification: b.identification.progress, TMDBConfigured: b.metadataConfiguredLocked(), Source: m.source, Scanning: m.cancel != nil, Scanned: m.scanned, Error: m.problem, Updated: m.updated, Entries: []Item{}}
	for _, entry := range entries {
		id := b.movieIDLocked(entry)
		mark, _ := watched.EntryID(b.session.Scope, entry)
		result.Entries = append(result.Entries, Item{Metadata: b.metadataLocked(entry.URL), ID: id, Name: entry.Name, Video: true, Size: max(0, entry.Size), Watched: marks[mark]})
	}
	sort.SliceStable(result.Entries, func(i, j int) bool {
		return strings.ToLower(result.Entries[i].Name) < strings.ToLower(result.Entries[j].Name)
	})
	return result
}
func (b *Browser) movieIDLocked(entry webdav.Entry) string {
	if id := b.ids[entry.URL.String()]; id != "" {
		return id
	}
	// Hash a session-random folder handle together with the URL to avoid exposing it.
	if b.ids["movies-session"] == "" {
		b.ids["movies-session"] = rand.Text()
	}
	digest := sha256.Sum256([]byte(b.ids["movies-session"] + "\x00" + entry.URL.String()))
	id := hex.EncodeToString(digest[:])
	b.ids[entry.URL.String()] = id
	return id
}

// ScanMovies starts a cancellable, bounded depth-one traversal in the background.
func (b *Browser) ScanMovies() (Catalog, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.session == nil {
		return Catalog{}, errors.New("Connect to a WebDAV server first.")
	}
	b.stopSyncLocked()
	return b.scanMoviesLocked()
}

func (b *Browser) scanMoviesLocked() (Catalog, error) {
	m := &b.movies
	if m.cancel != nil {
		return b.moviesLocked(), nil
	}
	if m.root == nil {
		m.problem = "The Movies source is unavailable. Reconnect and try again."
		return b.moviesLocked(), nil
	}
	b.stopIdentificationLocked()
	ctx, cancel := context.WithCancel(b.ctx)
	m.cancel = cancel
	m.problem = ""
	m.scanned = 0
	m.progress = nil
	m.generation++
	generation := m.generation
	root := *m.root
	reader := b.session.Client
	go b.scanMovies(ctx, reader, root, generation)
	return b.moviesLocked(), nil
}
func safeMovieEntry(root *url.URL, e webdav.Entry) bool {
	u := e.URL
	return u != nil && u.Scheme == root.Scheme && strings.EqualFold(u.Host, root.Host) && u.User == nil && u.RawQuery == "" && u.Fragment == "" && !strings.ContainsAny(u.Path, "\\\x00") && strings.HasPrefix(path.Clean(u.Path)+"/", root.Path) && path.Clean(u.Path) == strings.TrimRight(u.Path, "/")
}
func (b *Browser) scanMovies(ctx context.Context, reader Reader, root url.URL, generation uint64) {
	defer func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.movies.generation == generation && ctx.Err() != nil && b.movies.cancel != nil {
			b.movies.cancel = nil
			b.movies.progress = nil
			if b.syncProgress.Running {
				b.finishSyncLocked("stopped", "")
			}
		}
	}()
	queue := []*url.URL{&root}
	seen := map[string]bool{}
	files := map[string]webdav.Entry{}
	result := []webdav.Entry{}
	scanned := 0
	problem := ""
	for len(queue) > 0 {
		if ctx.Err() != nil {
			return
		}
		directory := queue[0]
		queue = queue[1:]
		key := strings.TrimRight(directory.Path, "/")
		if seen[key] {
			continue
		}
		seen[key] = true
		if len(seen) > 10000 {
			problem = "The library exceeds the scan folder limit."
			break
		}
		entries, err := reader.ReadDir(ctx, directory)
		if err != nil {
			problem = "Could not scan the Movies source. Check its path and connection, then retry."
			break
		}
		scanned++
		for _, entry := range entries {
			if !safeMovieEntry(&root, entry) {
				problem = "The server returned an invalid Movies entry. Scan stopped."
				break
			}
			if entry.IsCollection {
				copy := *entry.URL
				copy.Path = strings.TrimRight(copy.Path, "/") + "/"
				copy.RawPath = ""
				queue = append(queue, &copy)
			} else if watched.IsVideo(entry.Name) {
				key := entry.URL.String()
				if _, ok := files[key]; !ok {
					entry.Size = max(0, entry.Size)
					files[key] = entry
					result = append(result, entry)
				}
			}
			if len(files) > 100000 || len(queue) > 20000 {
				problem = "The library exceeds the scan item limit."
				break
			}
		}
		b.mu.Lock()
		if b.movies.generation != generation || b.session == nil || ctx.Err() != nil {
			b.mu.Unlock()
			return
		}
		b.movies.scanned = scanned
		b.movies.progress = append([]webdav.Entry(nil), result...)
		b.mu.Unlock()
		if problem != "" {
			break
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.movies.generation != generation || b.session == nil || ctx.Err() != nil {
		return
	}
	m := &b.movies
	m.cancel()
	m.cancel = nil
	m.scanned = scanned
	if problem != "" {
		m.problem = problem
		m.progress = nil
		b.scanSyncCompleteLocked()
		return
	}
	updated := time.Now().UTC().Format(time.RFC3339)
	retained := map[string]tmdb.Movie{}
	for _, entry := range result {
		key := strings.TrimPrefix(entry.URL.Path, root.Path)
		if movie, ok := m.metadata[key]; ok {
			retained[key] = tmdb.CloneMovie(movie)
		}
	}
	if b.tvMode {
		retainTVMetadata(root.Path, m.entries, result, m.metadata, retained)
	}
	if err := saveMovies(m.file, &root, result, updated, retained); err != nil {
		m.problem = "Could not save the catalog locally. The collection is available until disconnect."
	}
	m.metadata = retained
	m.entries = result
	m.progress = nil
	m.updated = updated
	b.scanSyncCompleteLocked()
}
func saveMovies(file string, root *url.URL, entries []webdav.Entry, updated string, metadata ...map[string]tmdb.Movie) error {
	if file == "" {
		return nil
	}
	cache := cachedCatalog{Version: 1, Updated: updated, Entries: []cachedMovie{}}
	for _, entry := range entries {
		item := cachedMovie{Path: strings.TrimPrefix(entry.URL.Path, root.Path), Name: entry.Name, Size: entry.Size}
		if len(metadata) > 0 {
			if movie, ok := metadata[0][item.Path]; ok {
				movie = tmdb.CloneMovie(movie)
				item.Metadata = &movie
			}
		}
		cache.Entries = append(cache.Entries, item)
	}
	contents, err := json.Marshal(cache)
	if err != nil {
		return err
	}
	if len(contents) > 32<<20 {
		return errors.New("catalog exceeds the local cache size limit")
	}
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(file), ".movies-*")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	if _, err = temporary.Write(contents); err != nil {
		temporary.Close()
		return err
	}
	if err = temporary.Sync(); err != nil {
		temporary.Close()
		return err
	}
	if err = temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), file)
}
func (b *Browser) movieLocked(id string) (webdav.Entry, error) {
	if b.session != nil {
		for _, entry := range b.movies.entries {
			if b.movieIDLocked(entry) == id && id != "" {
				return entry, nil
			}
		}
		if b.movies.updated == "" {
			for _, entry := range b.movies.progress {
				if b.movieIDLocked(entry) == id && id != "" {
					return entry, nil
				}
			}
		}
	}
	return webdav.Entry{}, errors.New("Item is no longer available in this folder.")
}

// PlayMovie opens a catalogued video using the same external-player lifecycle.
func (b *Browser) PlayMovie(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, err := b.movieLocked(id)
	if err != nil {
		return err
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

// SetMovieWatched updates manual status without writing to the WebDAV server.
func (b *Browser) SetMovieWatched(id string, value bool) (Catalog, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, err := b.movieLocked(id)
	if err != nil {
		return Catalog{}, err
	}
	key, ok := watched.EntryID(b.session.Scope, entry)
	if !ok || b.history == nil {
		return Catalog{}, errors.New("Watched history is unavailable for this item.")
	}
	if err := b.history.Set(key, value); err != nil {
		return Catalog{}, errors.New("Could not save watched status.")
	}
	return b.moviesLocked(), nil
}
