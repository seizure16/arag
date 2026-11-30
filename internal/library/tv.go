package library

import (
	"context"
	"errors"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/16ur/arag/internal/tmdb"
	"github.com/16ur/arag/internal/watched"
	"github.com/16ur/arag/internal/webdav"
)

// TVCatalog contains grouped series and videos without recognized episode numbers.
type TVCatalog struct {
	Catalog
	Shows        []TVShow `json:"shows"`
	Unrecognized []Item   `json:"unrecognized"`
}

// TVShow is a series with its locally available episodes and watch totals.
type TVShow struct {
	ID       string      `json:"id"`
	Name     string      `json:"name"`
	Metadata *tmdb.Movie `json:"metadata,omitempty"`
	Seasons  []TVSeason  `json:"seasons"`
	Total    int         `json:"total"`
	Watched  int         `json:"watched"`
}

// TVSeason groups episodes by season number, including season zero specials.
type TVSeason struct {
	Number   int         `json:"number"`
	Episodes []TVEpisode `json:"episodes"`
}

// TVEpisode is a playable catalog item with parsed episode coordinates.
type TVEpisode struct {
	Item
	Season  int `json:"season"`
	Episode int `json:"episode"`
}

type tvProvider interface {
	MetadataProvider
	SearchTV(context.Context, string, string) ([]tmdb.Movie, error)
	TVDetails(context.Context, int) (tmdb.Movie, error)
}
type tvAdapter struct{ tvProvider }

func (p tvAdapter) Search(ctx context.Context, q, y string) ([]tmdb.Movie, error) {
	if loc := episodePattern.FindStringIndex(q); loc != nil {
		q = strings.Trim(q[:loc[0]], " ._-")
	}
	return p.SearchTV(ctx, q, y)
}
func (p tvAdapter) Details(ctx context.Context, id int) (tmdb.Movie, error) {
	return p.TVDetails(ctx, id)
}

// ConfigureTVShows sets the relative TV source before connecting.
func (b *Browser) ConfigureTVShows(source, directory string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.session != nil {
		return errors.New("configure TV shows before connecting")
	}
	if b.tv == nil {
		b.tv = New(b.ctx, nil, b.history)
	}
	return b.tv.ConfigureMovies(source, directory)
}
func (b *Browser) loadTVLocked() {
	if b.tv == nil {
		b.tv = New(b.ctx, nil, b.history)
		_ = b.tv.ConfigureMovies("series", "")
	}
	t := b.tv
	t.tvMode = true
	t.mu.Lock()
	defer t.mu.Unlock()
	if p, ok := b.provider.(tvProvider); ok {
		t.provider = tvAdapter{p}
	} else {
		t.provider = nil
	}
	session := *b.session
	t.session = &session
	t.ids = map[string]string{}
	t.known = map[string]webdav.Entry{}
	t.loadMoviesLocked()
}
func (b *Browser) closeTVLocked() {
	b.stopMoviesLocked()
	if b.cancel != nil {
		b.cancel()
		b.cancel = nil
	}
	b.session = nil
	b.ids = nil
	b.known = nil
	b.posters = nil
}
func (b *Browser) tvChild() (*Browser, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.session == nil || b.tv == nil {
		return nil, errors.New("Connect to a WebDAV server first.")
	}
	return b.tv, nil
}

var episodePattern = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:s([0-9]{1,3})e([0-9]{1,3})|([0-9]{1,3})x([0-9]{1,3}))(?:[^0-9]|$)`)
var seasonFolder = regexp.MustCompile(`(?i)^(?:season[ ._-]*|s)[0-9]+$`)

func tvCoordinates(name, relative string) (string, int, int, bool) {
	match := episodePattern.FindStringSubmatchIndex(name)
	if match == nil {
		return "", 0, 0, false
	}
	values := episodePattern.FindStringSubmatch(name)
	a, c := values[1], values[2]
	if a == "" {
		a, c = values[3], values[4]
	}
	season, _ := strconv.Atoi(a)
	episode, _ := strconv.Atoi(c)
	if episode == 0 {
		return "", 0, 0, false
	}
	title := strings.Trim(name[:match[0]], " ._-[]()")
	if title == "" {
		parts := strings.Split(path.Dir(relative), "/")
		for i := len(parts) - 1; i >= 0; i-- {
			if parts[i] != "." && !seasonFolder.MatchString(parts[i]) {
				title = parts[i]
				break
			}
		}
	}
	title = strings.TrimSpace(strings.NewReplacer(".", " ", "_", " ").Replace(title))
	if title == "" {
		return "", 0, 0, false
	}
	return title, season, episode, true
}
func (t *Browser) tvCatalogLocked() TVCatalog {
	catalog := t.moviesLocked()
	result := TVCatalog{Catalog: catalog, Shows: []TVShow{}, Unrecognized: []Item{}}
	groups := map[string]*TVShow{}
	urls := map[string]string{}
	for _, entry := range append(append([]webdav.Entry{}, t.movies.entries...), t.movies.progress...) {
		urls[t.movieIDLocked(entry)] = entry.URL.Path
	}
	for _, item := range catalog.Entries {
		relative := strings.TrimPrefix(urls[item.ID], t.movies.root.Path)
		name, s, e, ok := tvCoordinates(item.Name, relative)
		if !ok {
			result.Unrecognized = append(result.Unrecognized, item)
			continue
		}
		key := strings.ToLower(name)
		show := groups[key]
		if show == nil {
			show = &TVShow{ID: item.ID, Name: name, Seasons: []TVSeason{}}
			groups[key] = show
		}
		if item.Metadata != nil {
			show.Metadata = item.Metadata
		}
		show.Total++
		if item.Watched {
			show.Watched++
		}
		index := -1
		for i := range show.Seasons {
			if show.Seasons[i].Number == s {
				index = i
				break
			}
		}
		if index < 0 {
			show.Seasons = append(show.Seasons, TVSeason{Number: s, Episodes: []TVEpisode{}})
			index = len(show.Seasons) - 1
		}
		show.Seasons[index].Episodes = append(show.Seasons[index].Episodes, TVEpisode{Item: item, Season: s, Episode: e})
	}
	for _, show := range groups {
		sort.Slice(show.Seasons, func(i, j int) bool { return show.Seasons[i].Number < show.Seasons[j].Number })
		for i := range show.Seasons {
			episodes := show.Seasons[i].Episodes
			sort.SliceStable(episodes, func(i, j int) bool { return episodes[i].Episode < episodes[j].Episode })
		}
		result.Shows = append(result.Shows, *show)
	}
	sort.Slice(result.Shows, func(i, j int) bool {
		return strings.ToLower(result.Shows[i].Name) < strings.ToLower(result.Shows[j].Name)
	})
	return result
}

// TVShows returns a local snapshot without network requests.
func (b *Browser) TVShows() (TVCatalog, error) {
	t, err := b.tvChild()
	if err != nil {
		return TVCatalog{}, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.session == nil {
		return TVCatalog{}, ErrMetadataStale
	}
	return t.tvCatalogLocked(), nil
}

// ScanTVShows starts the bounded background TV traversal.
func (b *Browser) ScanTVShows() (TVCatalog, error) {
	t, err := b.tvChild()
	if err != nil {
		return TVCatalog{}, err
	}
	if _, err = t.ScanMovies(); err != nil {
		return TVCatalog{}, err
	}
	return b.TVShows()
}

// PlayEpisode opens a recognized or unrecognized TV video.
func (b *Browser) PlayEpisode(id string) error {
	t, err := b.tvChild()
	if err != nil {
		return err
	}
	return t.PlayMovie(id)
}

// SetEpisodeWatched persists a local manual watch mark.
func (b *Browser) SetEpisodeWatched(id string, value bool) (TVCatalog, error) {
	t, err := b.tvChild()
	if err != nil {
		return TVCatalog{}, err
	}
	if _, err = t.SetMovieWatched(id, value); err != nil {
		return TVCatalog{}, err
	}
	return b.TVShows()
}

// SetSeasonWatched updates only the locally present episodes of a show's season,
// including season zero specials. Stores supporting bulk updates persist once.
func (b *Browser) SetSeasonWatched(showID string, season int, value bool) (TVCatalog, error) {
	t, err := b.tvChild()
	if err != nil {
		return TVCatalog{}, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.session == nil {
		return TVCatalog{}, ErrMetadataStale
	}
	var episodes []TVEpisode
	for _, show := range t.tvCatalogLocked().Shows {
		if show.ID == showID {
			for _, s := range show.Seasons {
				if s.Number == season {
					episodes = s.Episodes
				}
			}
		}
	}
	if len(episodes) == 0 {
		return TVCatalog{}, errors.New("Show or season is unavailable.")
	}
	if t.history == nil {
		return TVCatalog{}, errors.New("Watched history is unavailable for this item.")
	}
	keys := make([]string, 0, len(episodes))
	for _, episode := range episodes {
		entry, err := t.movieLocked(episode.ID)
		if err != nil {
			return TVCatalog{}, err
		}
		key, ok := watched.EntryID(t.session.Scope, entry)
		if !ok {
			return TVCatalog{}, errors.New("Watched history is unavailable for this item.")
		}
		keys = append(keys, key)
	}
	if bulk, ok := t.history.(interface{ SetMany([]string, bool) error }); ok {
		err = bulk.SetMany(keys, value)
	} else {
		for _, key := range keys {
			if err = t.history.Set(key, value); err != nil {
				break
			}
		}
	}
	if err != nil {
		return TVCatalog{}, errors.New("Could not save watched status.")
	}
	return t.tvCatalogLocked(), nil
}

// SearchTVShows searches series metadata, guessing the grouped series name.
func (b *Browser) SearchTVShows(ctx context.Context, id, query, year string) (SearchResult, error) {
	t, err := b.tvChild()
	if err != nil {
		return SearchResult{}, err
	}
	if strings.TrimSpace(query) == "" {
		t.mu.Lock()
		for _, show := range t.tvCatalogLocked().Shows {
			if show.ID == id {
				query, year = tmdb.Guess(show.Name)
				break
			}
		}
		t.mu.Unlock()
	}
	return t.SearchMovies(ctx, id, query, year)
}

// IdentifyTVShow associates all episodes in a series with authoritative TV metadata.
func (b *Browser) IdentifyTVShow(ctx context.Context, id string, tmdbID int) (TVCatalog, error) {
	t, err := b.tvChild()
	if err != nil {
		return TVCatalog{}, err
	}
	t.mu.Lock()
	session := t.session
	t.mu.Unlock()
	if _, err = t.IdentifyMovie(ctx, id, tmdbID); err != nil {
		return TVCatalog{}, err
	}
	return b.propagateTVMetadata(t, id, session)
}

// UnidentifyTVShow removes a series association without remote writes.
func (b *Browser) UnidentifyTVShow(id string) (TVCatalog, error) {
	t, err := b.tvChild()
	if err != nil {
		return TVCatalog{}, err
	}
	t.mu.Lock()
	session := t.session
	t.mu.Unlock()
	if _, err = t.UnidentifyMovie(id); err != nil {
		return TVCatalog{}, err
	}
	return b.propagateTVMetadata(t, id, session)
}
func (b *Browser) propagateTVMetadata(t *Browser, id string, session *Session) (TVCatalog, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.session != session {
		return TVCatalog{}, ErrMetadataStale
	}
	entry, err := t.movieLocked(id)
	if err != nil {
		return TVCatalog{}, err
	}
	metadata := t.metadataLocked(entry.URL)
	key := strings.TrimPrefix(entry.URL.Path, t.movies.root.Path)
	if err := t.persistTVGroupLocked(key, metadata, false); err != nil {
		return TVCatalog{}, err
	}
	return t.tvCatalogLocked(), nil
}

// SyncTVShows scans TV files and identifies missing metadata in the background.
func (b *Browser) SyncTVShows() (TVCatalog, error) {
	t, err := b.tvChild()
	if err != nil {
		return TVCatalog{}, err
	}
	if _, err = t.SyncMovies(); err != nil {
		return TVCatalog{}, err
	}
	return b.TVShows()
}

// StopTVSync cancels obsolete TV scans and metadata work, retaining saved results.
func (b *Browser) StopTVSync() (TVCatalog, error) {
	t, err := b.tvChild()
	if err != nil {
		return TVCatalog{}, err
	}
	if _, err = t.StopSync(); err != nil {
		return TVCatalog{}, err
	}
	return b.TVShows()
}

// tvGroup uses relative episode paths so grouping survives opaque handle changes.
type tvGroup struct {
	name string
	keys []string
}

func (b *Browser) tvGroupsLocked() []tvGroup {
	groups := []tvGroup{}
	indices := map[string]int{}
	for _, entry := range b.movies.entries {
		key := strings.TrimPrefix(entry.URL.Path, b.movies.root.Path)
		name, _, _, ok := tvCoordinates(entry.Name, key)
		if !ok {
			continue
		}
		normalized := strings.ToLower(name)
		index, exists := indices[normalized]
		if !exists {
			index = len(groups)
			indices[normalized] = index
			groups = append(groups, tvGroup{name: name})
		}
		groups[index].keys = append(groups[index].keys, key)
	}
	return groups
}
func (b *Browser) persistIdentificationMetadataLocked(key string, movie *tmdb.Movie) error {
	if !b.tvMode {
		return b.persistMetadataLocked(key, movie)
	}
	return b.persistTVGroupLocked(key, movie, true)
}
func (b *Browser) persistTVGroupLocked(key string, movie *tmdb.Movie, preserve bool) error {
	keys := []string{key}
	for _, group := range b.tvGroupsLocked() {
		found := false
		for _, k := range group.keys {
			if k == key {
				found = true
				break
			}
		}
		if found {
			keys = group.keys
			break
		}
	}
	next := map[string]tmdb.Movie{}
	for k, v := range b.movies.metadata {
		next[k] = tmdb.CloneMovie(v)
	}
	for _, k := range keys {
		if preserve {
			if _, exists := next[k]; exists {
				continue
			}
		}
		if movie == nil {
			delete(next, k)
		} else {
			next[k] = tmdb.CloneMovie(*movie)
		}
	}
	m := &b.movies
	if saveMovies(m.file, m.root, m.entries, m.updated, next) != nil {
		return ErrMetadataSave
	}
	m.metadata = next
	return nil
}

// retainTVMetadata carries a saved series association onto newly discovered files.
func retainTVMetadata(rootPath string, oldEntries, newEntries []webdav.Entry, old map[string]tmdb.Movie, next map[string]tmdb.Movie) {
	associations := map[string]tmdb.Movie{}
	for _, entry := range oldEntries {
		key := strings.TrimPrefix(entry.URL.Path, rootPath)
		name, _, _, ok := tvCoordinates(entry.Name, key)
		if m, exists := old[key]; ok && exists {
			associations[strings.ToLower(name)] = m
		}
	}
	for _, entry := range newEntries {
		key := strings.TrimPrefix(entry.URL.Path, rootPath)
		if _, exists := next[key]; exists {
			continue
		}
		name, _, _, ok := tvCoordinates(entry.Name, key)
		if m, exists := associations[strings.ToLower(name)]; ok && exists {
			next[key] = tmdb.CloneMovie(m)
		}
	}
}
