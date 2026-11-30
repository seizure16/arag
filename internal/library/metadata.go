package library

import (
	"context"
	"errors"
	"math"
	"net/url"
	"regexp"
	"strings"

	"github.com/16ur/arag/internal/tmdb"
)

// MetadataProvider supplies movie records and bounded poster images.
type MetadataProvider interface {
	Configured() bool
	Search(context.Context, string, string) ([]tmdb.Movie, error)
	Details(context.Context, int) (tmdb.Movie, error)
	Poster(context.Context, string) ([]byte, string, error)
}

// Metadata errors are safe to expose to clients; provider errors are never forwarded.
var (
	ErrMetadataUnavailable = errors.New("TMDB is unavailable. Check ARAG_TMDB_TOKEN and your connection, then retry.")
	ErrMetadataInvalid     = errors.New("Invalid movie metadata request.")
	ErrMetadataScan        = errors.New("Complete a library scan before changing movie metadata.")
	ErrMetadataStale       = errors.New("The library changed. Please try again.")
	ErrMetadataSave        = errors.New("Could not save movie metadata.")
)

// SearchResult contains the effective search and its candidate matches.
type SearchResult struct {
	Query   string       `json:"query"`
	Year    string       `json:"year"`
	Results []tmdb.Movie `json:"results"`
}

// ConfigureMetadata sets the provider before connecting; it survives disconnects.
func (b *Browser) ConfigureMetadata(provider MetadataProvider) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.session == nil {
		b.provider = provider
	}
}
func (b *Browser) metadataConfiguredLocked() bool {
	return b.provider != nil && b.provider.Configured()
}

// MetadataConfigured reports whether a provider is available.
func (b *Browser) MetadataConfigured() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.metadataConfiguredLocked()
}

var metadataYear = regexp.MustCompile(`^[0-9]{4}$`)

func validYear(s string) bool { return s == "" || metadataYear.MatchString(s) }
func validMetadata(m tmdb.Movie) bool {
	return m.ID > 0 && strings.TrimSpace(m.Title) != "" && len(m.Title) <= 500 && len(m.Overview) <= 20000 && validYear(m.Year) && (m.PosterPath == "" || tmdb.ValidPosterPath(m.PosterPath)) &&
		m.Runtime >= 0 && m.Runtime <= 1440 && !math.IsNaN(m.VoteAverage) && !math.IsInf(m.VoteAverage, 0) && m.VoteAverage >= 0 && m.VoteAverage <= 10 && m.VoteCount >= 0 && m.VoteCount <= 1e9 &&
		validMetadataNames(m.Genres, 10) && validMetadataNames(m.Directors, 4) && validMetadataNames(m.Cast, 4)
}

func validMetadataNames(names []string, limit int) bool {
	if len(names) > limit {
		return false
	}
	for _, name := range names {
		if name == "" || strings.TrimSpace(name) != name || len(name) > 200 {
			return false
		}
	}
	return true
}
func (b *Browser) metadataLocked(u *url.URL) *tmdb.Movie {
	if b.movies.root == nil {
		return nil
	}
	m, ok := b.movies.metadata[strings.TrimPrefix(u.Path, b.movies.root.Path)]
	if !ok {
		return nil
	}
	m = tmdb.CloneMovie(m)
	return &m
}

// SearchMovies searches only for a known catalog movie, guessing an empty query.
func (b *Browser) SearchMovies(ctx context.Context, id, query, year string) (SearchResult, error) {
	b.mu.Lock()
	entry, err := b.movieLocked(id)
	if err != nil {
		b.mu.Unlock()
		return SearchResult{}, ErrMetadataInvalid
	}
	if !b.metadataConfiguredLocked() {
		b.mu.Unlock()
		return SearchResult{}, ErrMetadataUnavailable
	}
	query = strings.TrimSpace(query)
	if query == "" {
		query, year = tmdb.Guess(entry.Name)
	}
	if len(query) == 0 || len(query) > 200 || !validYear(year) {
		b.mu.Unlock()
		return SearchResult{}, ErrMetadataInvalid
	}
	provider, session := b.provider, b.session
	b.mu.Unlock()
	movies, err := provider.Search(ctx, query, year)
	if err != nil {
		return SearchResult{}, ErrMetadataUnavailable
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.session != session {
		return SearchResult{}, ErrMetadataStale
	}
	result := SearchResult{Query: query, Year: year, Results: []tmdb.Movie{}}
	for _, m := range movies {
		if validMetadata(m) && len(result.Results) < 100 {
			result.Results = append(result.Results, tmdb.CloneMovie(m))
		}
	}
	if len(b.posters)+len(result.Results) > 512 {
		b.posters = nil
	}
	if b.posters == nil {
		b.posters = map[string]bool{}
	}
	for _, m := range result.Results {
		if m.PosterPath != "" {
			b.posters[m.PosterPath] = true
		}
	}
	return result, nil
}
func (b *Browser) mutableMetadataLocked(id string) (string, error) {
	if b.session == nil || b.movies.cancel != nil || b.movies.updated == "" {
		return "", ErrMetadataScan
	}
	entry, err := b.movieLocked(id)
	if err != nil {
		return "", ErrMetadataInvalid
	}
	return strings.TrimPrefix(entry.URL.Path, b.movies.root.Path), nil
}
func (b *Browser) persistMetadataLocked(key string, movie *tmdb.Movie) error {
	next := map[string]tmdb.Movie{}
	for k, v := range b.movies.metadata {
		next[k] = tmdb.CloneMovie(v)
	}
	if movie == nil {
		delete(next, key)
	} else {
		next[key] = tmdb.CloneMovie(*movie)
	}
	m := &b.movies
	if saveMovies(m.file, m.root, m.entries, m.updated, next) != nil {
		return ErrMetadataSave
	}
	m.metadata = next
	return nil
}

// IdentifyMovie associates authoritative details after verifying the session and scan generation.
// Selecting the same TMDB ID again explicitly refreshes its details.
func (b *Browser) IdentifyMovie(ctx context.Context, id string, tmdbID int) (Catalog, error) {
	b.mu.Lock()
	if b.movies.cancel == nil {
		b.stopSyncLocked()
	}
	b.stopIdentificationLocked()
	key, err := b.mutableMetadataLocked(id)
	if err != nil {
		b.mu.Unlock()
		return Catalog{}, err
	}
	if tmdbID <= 0 {
		b.mu.Unlock()
		return Catalog{}, ErrMetadataInvalid
	}
	if !b.metadataConfiguredLocked() {
		b.mu.Unlock()
		return Catalog{}, ErrMetadataUnavailable
	}
	provider, session, generation := b.provider, b.session, b.movies.generation
	b.mu.Unlock()
	movie, err := provider.Details(ctx, tmdbID)
	if err != nil {
		return Catalog{}, ErrMetadataUnavailable
	}
	if movie.ID != tmdbID || !validMetadata(movie) {
		return Catalog{}, ErrMetadataInvalid
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.session != session || b.movies.generation != generation {
		return Catalog{}, ErrMetadataStale
	}
	if _, err = b.mutableMetadataLocked(id); err != nil {
		return Catalog{}, err
	}
	if err := b.persistMetadataLocked(key, &movie); err != nil {
		return Catalog{}, err
	}
	return b.moviesLocked(), nil
}

// UnidentifyMovie removes a persisted association, including when TMDB is unconfigured.
func (b *Browser) UnidentifyMovie(id string) (Catalog, error) {
	b.mu.Lock()
	if b.movies.cancel == nil {
		b.stopSyncLocked()
	}
	b.stopIdentificationLocked()
	defer b.mu.Unlock()
	key, err := b.mutableMetadataLocked(id)
	if err != nil {
		return Catalog{}, err
	}
	if err := b.persistMetadataLocked(key, nil); err != nil {
		return Catalog{}, err
	}
	return b.moviesLocked(), nil
}

// Poster proxies only validated paths previously seen in this authenticated session.
func (b *Browser) Poster(ctx context.Context, path string) ([]byte, string, error) {
	b.mu.Lock()
	allowed := b.posters[path]
	for _, m := range b.movies.metadata {
		if m.PosterPath == path {
			allowed = true
			break
		}
	}
	if b.session == nil || b.provider == nil || !tmdb.ValidPosterPath(path) || !allowed {
		if b.session != nil && b.tv != nil {
			t := b.tv
			b.mu.Unlock()
			return t.Poster(ctx, path)
		}
		b.mu.Unlock()
		return nil, "", ErrMetadataInvalid
	}
	provider, session := b.provider, b.session
	b.mu.Unlock()
	data, kind, err := provider.Poster(ctx, path)
	if err != nil {
		return nil, "", ErrMetadataUnavailable
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.session != session {
		return nil, "", ErrMetadataStale
	}
	return data, kind, nil
}
