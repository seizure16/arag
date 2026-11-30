package library

import (
	"context"
	"errors"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/16ur/arag/internal/tmdb"
	"github.com/16ur/arag/internal/webdav"
)

type metadataFake struct {
	movie tmdb.Movie
	err   error
	hook  func()
}

func (f *metadataFake) Configured() bool { return true }
func (f *metadataFake) Search(context.Context, string, string) ([]tmdb.Movie, error) {
	return []tmdb.Movie{f.movie}, f.err
}
func (f *metadataFake) Details(context.Context, int) (tmdb.Movie, error) {
	if f.hook != nil {
		f.hook()
	}
	return f.movie, f.err
}
func (f *metadataFake) Poster(context.Context, string) ([]byte, string, error) {
	return []byte("image"), "image/jpeg", f.err
}
func metadataBrowser(t *testing.T, dir string) (*Browser, *metadataFake, string) {
	t.Helper()
	root, _ := url.Parse("https://example.test/dav/films/")
	u, _ := url.Parse(root.String() + "folder/Movie.2020.mkv")
	f := &metadataFake{movie: tmdb.Movie{ID: 7, Title: "Movie", Year: "2020", PosterPath: "/abc.jpg", Runtime: 123, Genres: []string{"Drama"}, Directors: []string{"Director"}, Cast: []string{"Actor"}, VoteAverage: 8.5, VoteCount: 1234}}
	b := New(context.Background(), nil, nil)
	b.ConfigureMetadata(f)
	b.session = &Session{Root: root, Scope: "account"}
	b.ids = map[string]string{}
	b.movies = movieState{root: root, entries: []webdav.Entry{{URL: u, Name: "Movie.2020.mkv"}}, updated: "2026-01-01T00:00:00Z"}
	if dir != "" {
		b.movies.file = filepath.Join(dir, "catalog.json")
	}
	return b, f, b.movieIDLocked(b.movies.entries[0])
}
func TestMetadataPersistenceAndRemoval(t *testing.T) {
	b, f, id := metadataBrowser(t, t.TempDir())
	c, err := b.IdentifyMovie(context.Background(), id, 7)
	if err != nil || c.Entries[0].Metadata.ID != 7 {
		t.Fatalf("identify: %v", err)
	}
	data, err := os.ReadFile(b.movies.file)
	if err != nil || len(data) == 0 {
		t.Fatal(err)
	}
	f.movie.Title = "Corrected"
	c, err = b.IdentifyMovie(context.Background(), id, 7)
	if err != nil || c.Entries[0].Metadata.Title != "Corrected" {
		t.Fatalf("correct: %v", err)
	}
	c, err = b.UnidentifyMovie(id)
	if err != nil || c.Entries[0].Metadata != nil {
		t.Fatalf("remove: %v", err)
	}
}
func TestMetadataFailuresAndStale(t *testing.T) {
	b, f, id := metadataBrowser(t, "")
	f.err = errors.New("secret bearer token")
	if _, err := b.IdentifyMovie(context.Background(), id, 7); err != ErrMetadataUnavailable {
		t.Fatal(err)
	}
	f.err = nil
	f.hook = func() { b.mu.Lock(); b.movies.generation++; b.mu.Unlock() }
	if _, err := b.IdentifyMovie(context.Background(), id, 7); err != ErrMetadataStale {
		t.Fatal(err)
	}
	f.hook = nil
	b.movies.cancel = func() {}
	if _, err := b.IdentifyMovie(context.Background(), id, 7); err != ErrMetadataScan {
		t.Fatal(err)
	}
	b.movies.cancel = nil
	b.movies.file = filepath.Join(t.TempDir(), "missing", "catalog.json")
	if err := os.WriteFile(filepath.Dir(b.movies.file), []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := b.IdentifyMovie(context.Background(), id, 7); err != ErrMetadataSave {
		t.Fatal(err)
	}
	if len(b.movies.metadata) != 0 {
		t.Fatal("failed write published")
	}
}
func TestMetadataSearchAndPosterAuthorization(t *testing.T) {
	b, f, id := metadataBrowser(t, "")
	if _, _, err := b.Poster(context.Background(), f.movie.PosterPath); err != ErrMetadataInvalid {
		t.Fatal(err)
	}
	r, err := b.SearchMovies(context.Background(), id, "", "")
	if err != nil || r.Query == "" || len(r.Results) != 1 {
		t.Fatalf("search: %+v %v", r, err)
	}
	if _, _, err := b.Poster(context.Background(), f.movie.PosterPath); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SearchMovies(context.Background(), id, "movie", "20"); err != ErrMetadataInvalid {
		t.Fatal(err)
	}
	if _, err := b.SearchMovies(context.Background(), "unknown", "movie", ""); err != ErrMetadataInvalid {
		t.Fatal(err)
	}
	b.session = nil
	if _, _, err := b.Poster(context.Background(), f.movie.PosterPath); err != ErrMetadataInvalid {
		t.Fatal(err)
	}
}

func TestMetadataReloadUsesRelativePathAndNewHandles(t *testing.T) {
	dir := t.TempDir()
	b, f, id := metadataBrowser(t, "")
	b.movies.directory = dir
	b.movies.source = "films/"
	// Establish the normal account/source cache filename before writing.
	root, _ := url.Parse("https://example.test/dav/")
	b.session.Root = root
	entries := b.movies.entries
	b.loadMoviesLocked()
	b.movies.entries = entries
	b.movies.updated = "2026-01-01T00:00:00Z"
	if _, err := b.IdentifyMovie(context.Background(), id, 7); err != nil {
		t.Fatal(err)
	}
	b.stopMoviesLocked()
	b.ids = map[string]string{}
	b.loadMoviesLocked()
	c := b.moviesLocked()
	if len(c.Entries) != 1 || c.Entries[0].Metadata == nil || c.Entries[0].Metadata.ID != 7 {
		t.Fatalf("reload lost metadata: %+v", c)
	}
	if !reflect.DeepEqual(*c.Entries[0].Metadata, f.movie) {
		t.Fatalf("reload lost rich metadata: %+v", c.Entries[0].Metadata)
	}
	if c.Entries[0].ID == id {
		t.Fatal("handle reused across session")
	}
	b.session.Scope = "different-account"
	b.stopMoviesLocked()
	b.loadMoviesLocked()
	if len(b.movies.entries) != 0 || len(b.movies.metadata) != 0 {
		t.Fatal("association crossed account scope")
	}
}

func TestRichMetadataOwnership(t *testing.T) {
	b, f, id := metadataBrowser(t, t.TempDir())
	want := tmdb.CloneMovie(f.movie)
	search, err := b.SearchMovies(context.Background(), id, "Movie", "")
	if err != nil {
		t.Fatal(err)
	}
	search.Results[0].Genres[0] = "changed"
	search.Results[0].Directors[0] = "changed"
	search.Results[0].Cast[0] = "changed"
	if !reflect.DeepEqual(f.movie, want) {
		t.Fatal("search result aliases provider")
	}
	c, err := b.IdentifyMovie(context.Background(), id, 7)
	if err != nil {
		t.Fatal(err)
	}
	f.movie.Genres[0], f.movie.Directors[0], f.movie.Cast[0] = "provider", "provider", "provider"
	c.Entries[0].Metadata.Genres[0] = "snapshot"
	c.Entries[0].Metadata.Directors[0] = "snapshot"
	c.Entries[0].Metadata.Cast[0] = "snapshot"
	if got := b.moviesLocked().Entries[0].Metadata; !reflect.DeepEqual(*got, want) {
		t.Fatalf("association aliases provider or snapshot: %+v", got)
	}
}

func TestRichMetadataSyncRetainsAssociationWithoutRefetch(t *testing.T) {
	b, f, id := metadataBrowser(t, t.TempDir())
	defer b.Close()
	want := tmdb.CloneMovie(f.movie)
	if _, err := b.IdentifyMovie(context.Background(), id, 7); err != nil {
		t.Fatal(err)
	}
	entries := append([]webdav.Entry(nil), b.movies.entries...)
	b.session.Client = syncReader(func(context.Context, *url.URL) ([]webdav.Entry, error) {
		return entries, nil
	})
	f.err = errors.New("provider must not be called for existing association")
	if _, err := b.SyncMovies(); err != nil {
		t.Fatal(err)
	}
	c := syncFinished(t, b)
	if c.Sync.Error != "" || len(c.Entries) != 1 || c.Entries[0].Metadata == nil || !reflect.DeepEqual(*c.Entries[0].Metadata, want) {
		t.Fatalf("sync changed rich association: %+v", c)
	}
}

func TestRichMetadataValidation(t *testing.T) {
	_, f, _ := metadataBrowser(t, "")
	tests := map[string]func(*tmdb.Movie){
		"negative runtime":   func(m *tmdb.Movie) { m.Runtime = -1 },
		"long runtime":       func(m *tmdb.Movie) { m.Runtime = 1441 },
		"negative rating":    func(m *tmdb.Movie) { m.VoteAverage = -1 },
		"high rating":        func(m *tmdb.Movie) { m.VoteAverage = 10.1 },
		"nan":                func(m *tmdb.Movie) { m.VoteAverage = math.NaN() },
		"infinity":           func(m *tmdb.Movie) { m.VoteAverage = math.Inf(1) },
		"negative votes":     func(m *tmdb.Movie) { m.VoteCount = -1 },
		"high votes":         func(m *tmdb.Movie) { m.VoteCount = 1000000001 },
		"genres limit":       func(m *tmdb.Movie) { m.Genres = make([]string, 11) },
		"directors limit":    func(m *tmdb.Movie) { m.Directors = make([]string, 5) },
		"cast limit":         func(m *tmdb.Movie) { m.Cast = make([]string, 5) },
		"empty genre":        func(m *tmdb.Movie) { m.Genres = []string{""} },
		"untrimmed director": func(m *tmdb.Movie) { m.Directors = []string{" Director"} },
		"long actor":         func(m *tmdb.Movie) { m.Cast = []string{strings.Repeat("a", 201)} },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			b, provider, id := metadataBrowser(t, "")
			mutate(&provider.movie)
			if validMetadata(provider.movie) {
				t.Fatal("accepted invalid metadata")
			}
			if _, err := b.IdentifyMovie(context.Background(), id, 7); err != ErrMetadataInvalid {
				t.Fatalf("identify: %v", err)
			}
			result, err := b.SearchMovies(context.Background(), id, "Movie", "")
			if err != nil || len(result.Results) != 0 {
				t.Fatalf("search accepted invalid result: %+v, %v", result, err)
			}
		})
	}
	boundary := tmdb.CloneMovie(f.movie)
	boundary.Runtime, boundary.VoteAverage, boundary.VoteCount = 1440, 10, 1000000000
	boundary.Genres = make([]string, 10)
	boundary.Directors, boundary.Cast = make([]string, 4), make([]string, 4)
	for _, names := range [][]string{boundary.Genres, boundary.Directors, boundary.Cast} {
		for i := range names {
			names[i] = strings.Repeat("a", 200)
		}
	}
	if !validMetadata(boundary) || !validMetadata(tmdb.Movie{ID: 7, Title: "Legacy"}) {
		t.Fatal("rejected valid boundary or legacy metadata")
	}
}
