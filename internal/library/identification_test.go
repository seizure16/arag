package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/16ur/arag/internal/webdav"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/16ur/arag/internal/tmdb"
)

func waitIdentification(t *testing.T, b *Browser) Catalog {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		c, err := b.Movies()
		if err != nil {
			t.Fatal(err)
		}
		if !c.Identification.Running {
			return c
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("identification did not finish")
	return Catalog{}
}

func TestIdentificationPersistenceAndErrors(t *testing.T) {
	for _, mode := range []string{"success", "provider", "save", "existing", "invalid query"} {
		t.Run(mode, func(t *testing.T) {
			b, f, _ := metadataBrowser(t, t.TempDir())
			defer b.Close()
			switch mode {
			case "provider":
				f.err = errors.New("secret")
			case "save":
				b.movies.file = t.TempDir() // Rename cannot replace a directory.
			case "existing":
				b.movies.metadata = map[string]tmdb.Movie{"folder/Movie.2020.mkv": f.movie}
			case "invalid query":
				b.movies.entries[0].Name = ".mkv"
			}
			if _, err := b.StartIdentification(); err != nil {
				t.Fatal(err)
			}
			c := waitIdentification(t, b)
			p := c.Identification
			if p.Processed != p.Identified+p.Unmatched+p.Skipped {
				t.Fatalf("counters: %+v", p)
			}
			switch mode {
			case "success":
				if p.Identified != 1 || c.Entries[0].Metadata.ID != 7 {
					t.Fatalf("%+v", c)
				}
				if _, err := os.ReadFile(b.movies.file); err != nil {
					t.Fatal(err)
				}
			case "provider", "save":
				if p.Error == "" || p.Processed != 0 || c.Entries[0].Metadata != nil {
					t.Fatalf("%+v", c)
				}
			case "existing":
				if p.Total != 0 {
					t.Fatalf("%+v", p)
				}
			case "invalid query":
				if p.Unmatched != 1 {
					t.Fatalf("%+v", p)
				}
			}
		})
	}
}

type blockedIdentificationProvider struct {
	metadataFake
	entered chan struct{}
	release chan struct{}
}

func (f *blockedIdentificationProvider) Search(context.Context, string, string) ([]tmdb.Movie, error) {
	f.entered <- struct{}{}
	<-f.release // Deliberately ignores cancellation to exercise the stale-run guard.
	return []tmdb.Movie{{ID: 7}}, nil
}

func TestIdentificationStopRestartAndManualRemoval(t *testing.T) {
	b, _, id := metadataBrowser(t, "")
	defer b.Close()
	f := &blockedIdentificationProvider{metadataFake: metadataFake{movie: tmdb.Movie{ID: 7, Title: "Authoritative"}}, entered: make(chan struct{}, 4), release: make(chan struct{})}
	b.provider = f
	first, err := b.StartIdentification()
	if err != nil {
		t.Fatal(err)
	}
	<-f.entered
	repeat, err := b.StartIdentification()
	if err != nil || repeat.Identification != first.Identification {
		t.Fatal("repeat changed run")
	}
	stopped, err := b.StopIdentification()
	if err != nil || stopped.Identification.Running || !stopped.Identification.Stopped {
		t.Fatal("stop failed")
	}
	if _, err := b.StartIdentification(); err != nil {
		t.Fatal(err)
	}
	<-f.entered
	if _, err := b.UnidentifyMovie(id); err != nil {
		t.Fatal(err)
	}
	close(f.release)
	time.Sleep(20 * time.Millisecond)
	c, _ := b.Movies()
	if c.Entries[0].Metadata != nil || c.Identification.Running {
		t.Fatal("stale job published")
	}
}

func TestIdentificationScanExclusionAndContext(t *testing.T) {
	b, _, _ := metadataBrowser(t, "")
	b.movies.cancel = func() {}
	if _, err := b.StartIdentification(); err != ErrMetadataScan {
		t.Fatal(err)
	}
	b.movies.cancel = nil
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	b.ctx = ctx
	if _, err := b.StartIdentification(); err != nil {
		t.Fatal(err)
	}
	c := waitIdentification(t, b)
	if !c.Identification.Stopped || c.Identification.Processed != 0 {
		t.Fatalf("%+v", c.Identification)
	}
}

type sequenceIdentificationProvider struct {
	metadataFake
	calls          int
	details        []int
	empty          bool
	failAfterFirst bool
}

func (f *sequenceIdentificationProvider) Search(context.Context, string, string) ([]tmdb.Movie, error) {
	f.calls++
	if f.failAfterFirst && f.calls > 1 {
		return nil, errors.New("private provider failure")
	}
	if f.empty {
		return nil, nil
	}
	return []tmdb.Movie{{ID: 19, Title: "Search title"}, {ID: 20, Title: "Second"}}, nil
}
func (f *sequenceIdentificationProvider) Details(_ context.Context, id int) (tmdb.Movie, error) {
	f.details = append(f.details, id)
	return tmdb.Movie{ID: id, Title: "Authoritative details"}, nil
}

func TestIdentificationFirstCandidateAndNoResults(t *testing.T) {
	for _, empty := range []bool{false, true} {
		b, _, _ := metadataBrowser(t, "")
		f := &sequenceIdentificationProvider{empty: empty}
		b.provider = f
		if _, err := b.StartIdentification(); err != nil {
			t.Fatal(err)
		}
		c := waitIdentification(t, b)
		if empty {
			if c.Identification.Unmatched != 1 || len(f.details) != 0 {
				t.Fatalf("unexpected no-result outcome: %+v", c)
			}
		} else if len(f.details) != 1 || f.details[0] != 19 || c.Entries[0].Metadata.Title != "Authoritative details" {
			t.Fatalf("first candidate details not used: %+v", c)
		}
		b.Close()
	}
}

func TestIdentificationPartialFailureRetainsSavedMatch(t *testing.T) {
	b, _, _ := metadataBrowser(t, t.TempDir())
	f := &sequenceIdentificationProvider{failAfterFirst: true}
	b.provider = f
	entry := b.movies.entries[0]
	u := *entry.URL
	u.Path += "second.mkv"
	entry.URL = &u
	entry.Name = "Second.mkv"
	b.movies.entries = append(b.movies.entries, entry)
	if _, err := b.StartIdentification(); err != nil {
		t.Fatal(err)
	}
	c := waitIdentification(t, b)
	if c.Identification.Processed != 1 || c.Identification.Identified != 1 || c.Identification.Error != ErrMetadataUnavailable.Error() {
		t.Fatalf("%+v", c.Identification)
	}
	data, err := os.ReadFile(b.movies.file)
	if err != nil {
		t.Fatal(err)
	}
	var saved cachedCatalog
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Entries) != 2 || saved.Entries[0].Metadata == nil || saved.Entries[0].Metadata.ID != 19 || saved.Entries[1].Metadata != nil {
		t.Fatalf("partial persistence: %+v", saved)
	}
	// Reload through the production loader, retaining the source-relative paths.
	reloaded := New(context.Background(), nil, nil)
	root := *b.movies.root
	root.Path = strings.TrimSuffix(root.Path, "films/")
	reloaded.session = &Session{Root: &root, Scope: "account"}
	reloaded.movies.source = "films/"
	reloaded.movies.directory = t.TempDir()
	digest := sha256.Sum256([]byte("account\x00films/"))
	file := filepath.Join(reloaded.movies.directory, hex.EncodeToString(digest[:])+".json")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	reloaded.loadMoviesLocked()
	if len(reloaded.movies.entries) != 2 || reloaded.movies.metadata["folder/Movie.2020.mkv"].ID != 19 {
		t.Fatal("saved partial matches did not reload")
	}
	b.Close()
}

func TestIdentificationConcurrentAssociationNotOverwritten(t *testing.T) {
	b, _, _ := metadataBrowser(t, "")
	f := &blockedIdentificationProvider{entered: make(chan struct{}, 1), release: make(chan struct{})}
	f.movie = tmdb.Movie{ID: 7, Title: "Bulk"}
	b.provider = f
	b.StartIdentification()
	<-f.entered
	b.mu.Lock()
	if err := b.persistMetadataLocked("folder/Movie.2020.mkv", &tmdb.Movie{ID: 42, Title: "Manual"}); err != nil {
		t.Fatal(err)
	}
	b.mu.Unlock()
	close(f.release)
	c := waitIdentification(t, b)
	if c.Entries[0].Metadata.ID != 42 || c.Identification.Skipped != 1 {
		t.Fatalf("overwrote association: %+v", c)
	}
	b.Close()
}

func TestCatalogWriteSizeLimit(t *testing.T) {
	b, _, _ := metadataBrowser(t, t.TempDir())
	movie := tmdb.Movie{ID: 1, Title: strings.Repeat("x", 32<<20)}
	if err := b.persistMetadataLocked("folder/Movie.2020.mkv", &movie); err != ErrMetadataSave {
		t.Fatal(err)
	}
	if len(b.movies.metadata) != 0 {
		t.Fatal("oversized cache published")
	}
	if _, err := os.Stat(b.movies.file); !os.IsNotExist(err) {
		t.Fatal("oversized cache written")
	}
}

type identificationReader struct {
	entered chan struct{}
	release chan struct{}
}

func (r identificationReader) ReadDir(ctx context.Context, _ *url.URL) ([]webdav.Entry, error) {
	close(r.entered)
	select {
	case <-r.release:
		return nil, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func TestScanCancelsIdentificationBeforeGenerationChange(t *testing.T) {
	b, _, _ := metadataBrowser(t, "")
	defer b.Close()
	f := &blockedIdentificationProvider{entered: make(chan struct{}, 1), release: make(chan struct{})}
	f.movie = tmdb.Movie{ID: 7, Title: "Stale"}
	b.provider = f
	reader := identificationReader{entered: make(chan struct{}), release: make(chan struct{})}
	b.session.Client = reader
	b.StartIdentification()
	<-f.entered
	c, err := b.ScanMovies()
	if err != nil || !c.Scanning || c.Identification.Running || !c.Identification.Stopped {
		t.Fatalf("scan cancellation: %+v %v", c, err)
	}
	<-reader.entered
	if _, err := b.StartIdentification(); err != ErrMetadataScan {
		t.Fatal(err)
	}
	close(f.release)
	close(reader.release)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		c, _ = b.Movies()
		if !c.Scanning {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if c.Scanning || len(c.Entries) != 0 || c.Identification.Identified != 0 {
		t.Fatalf("stale run survived scan: %+v", c)
	}
}
