package library

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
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
	f := &metadataFake{movie: tmdb.Movie{ID: 7, Title: "Movie", Year: "2020", PosterPath: "/abc.jpg"}}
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
	b, _, id := metadataBrowser(t, "")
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
