package library

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/16ur/arag/internal/tmdb"
	"github.com/16ur/arag/internal/watched"
)

type refreshProvider struct {
	metadataFake
	searches int
	ids      []int
}

func (p *refreshProvider) Search(context.Context, string, string) ([]tmdb.Movie, error) {
	p.searches++
	return nil, errors.New("refresh must not search")
}

func (p *refreshProvider) Details(ctx context.Context, id int) (tmdb.Movie, error) {
	p.ids = append(p.ids, id)
	return p.metadataFake.Details(ctx, id)
}

func TestRefreshPreservesAssociationAndWatchedHistory(t *testing.T) {
	for _, mode := range []string{"success", "provider failure", "invalid ID", "save failure"} {
		t.Run(mode, func(t *testing.T) {
			b, f, id := metadataBrowser(t, t.TempDir())
			defer b.Close()
			old := tmdb.Movie{ID: 7, Title: "Manual match"}
			b.movies.metadata = map[string]tmdb.Movie{"folder/Movie.2020.mkv": old}
			path := filepath.Join(t.TempDir(), "watched.json")
			history, err := watched.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			b.history = history
			if _, err := b.SetMovieWatched(id, true); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			p := &refreshProvider{metadataFake: *f}
			b.provider = p
			switch mode {
			case "provider failure":
				p.err = errors.New("private provider failure")
			case "invalid ID":
				p.movie.ID = 42
			case "save failure":
				b.movies.file = t.TempDir()
			}
			if _, err := b.RefreshMovieMetadata(); err != nil {
				t.Fatal(err)
			}
			c := waitIdentification(t, b)
			if !c.Identification.Refreshing || c.Identification.Total != 1 || p.searches != 0 || !reflect.DeepEqual(p.ids, []int{7}) {
				t.Fatalf("unexpected refresh: %+v, IDs %v, searches %d", c.Identification, p.ids, p.searches)
			}
			want := old
			if mode == "success" {
				want = f.movie
			}
			if !reflect.DeepEqual(*c.Entries[0].Metadata, want) || !c.Entries[0].Watched {
				t.Fatalf("metadata/history changed: %+v", c.Entries[0])
			}
			after, err := os.ReadFile(path)
			if err != nil || string(before) != string(after) {
				t.Fatal("refresh modified persisted watched history")
			}
			if mode == "success" && (c.Identification.Identified != 1 || c.Identification.Error != "") {
				t.Fatal(c.Identification)
			}
			if mode != "success" && c.Identification.Error == "" {
				t.Fatal("missing safe error")
			}
		})
	}
}

func TestRefreshStopRejectsLateDetails(t *testing.T) {
	b, f, _ := metadataBrowser(t, "")
	defer b.Close()
	old := tmdb.Movie{ID: 7, Title: "Saved"}
	b.movies.metadata = map[string]tmdb.Movie{"folder/Movie.2020.mkv": old}
	entered, release, returned := make(chan struct{}), make(chan struct{}), make(chan struct{})
	f.hook = func() { close(entered); <-release; close(returned) }
	if _, err := b.RefreshMovieMetadata(); err != nil {
		t.Fatal(err)
	}
	<-entered
	c, err := b.StopIdentification()
	if err != nil || c.Identification.Running || !c.Identification.Stopped {
		t.Fatalf("stop: %+v %v", c, err)
	}
	close(release)
	<-returned
	c, _ = b.Movies()
	if !reflect.DeepEqual(*c.Entries[0].Metadata, old) {
		t.Fatal("cancelled refresh replaced metadata")
	}
}
