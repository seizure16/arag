package library

import (
	"context"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/16ur/arag/internal/tmdb"
	"github.com/16ur/arag/internal/webdav"
)

type syncReader func(context.Context, *url.URL) ([]webdav.Entry, error)

func (r syncReader) ReadDir(c context.Context, u *url.URL) ([]webdav.Entry, error) { return r(c, u) }
func syncFinished(t *testing.T, b *Browser) Catalog {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		c, _ := b.Movies()
		if !c.Sync.Running {
			return c
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("sync timed out")
	return Catalog{}
}
func TestSyncIdentificationAndPersistenceFailure(t *testing.T) {
	for _, mode := range []string{"success", "scan", "save", "provider"} {
		t.Run(mode, func(t *testing.T) {
			b, f, _ := metadataBrowser(t, t.TempDir())
			defer b.Close()
			entries := append([]webdav.Entry(nil), b.movies.entries...)
			b.session.Client = syncReader(func(context.Context, *url.URL) ([]webdav.Entry, error) {
				if mode == "scan" {
					return nil, errors.New("secret")
				}
				return entries, nil
			})
			if mode == "save" {
				b.movies.file = t.TempDir()
			}
			if mode == "provider" {
				f.err = errors.New("secret")
			}
			b.SyncMovies()
			c := syncFinished(t, b)
			if mode == "success" {
				if c.Sync.Phase != "completed" || c.Identification.Identified != 1 {
					t.Fatalf("%+v", c)
				}
			} else {
				if c.Sync.Phase != "error" || c.Sync.Error == "" {
					t.Fatalf("%+v", c)
				}
				if (mode == "scan" || mode == "save") && c.Identification.Total != 0 {
					t.Fatal("identified after failed scan")
				}
			}
		})
	}
}
func TestSyncStopIdentificationStale(t *testing.T) {
	b, _, _ := metadataBrowser(t, "")
	defer b.Close()
	entries := append([]webdav.Entry(nil), b.movies.entries...)
	b.session.Client = syncReader(func(context.Context, *url.URL) ([]webdav.Entry, error) { return entries, nil })
	f := &blockedIdentificationProvider{entered: make(chan struct{}, 1), release: make(chan struct{})}
	b.provider = f
	b.SyncMovies()
	<-f.entered
	stopped, _ := b.StopSync()
	if stopped.Sync.Phase != "stopped" || stopped.Identification.Running {
		t.Fatalf("%+v", stopped)
	}
	close(f.release)
	c := syncFinished(t, b)
	if c.Sync != stopped.Sync || c.Entries[0].Metadata != nil {
		t.Fatalf("%+v", c)
	}
}

func TestStopSyncLegacyAndCanceledContext(t *testing.T) {
	for _, mode := range []string{"legacy", "context", "legacy stop identification"} {
		t.Run(mode, func(t *testing.T) {
			b, _, _ := metadataBrowser(t, "")
			defer b.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			b.ctx = ctx
			entered, release := make(chan struct{}), make(chan struct{})
			b.session.Client = syncReader(func(context.Context, *url.URL) ([]webdav.Entry, error) {
				close(entered)
				<-release
				return nil, nil
			})
			if mode == "legacy" {
				b.ScanMovies()
			} else {
				b.SyncMovies()
			}
			<-entered
			if mode == "context" {
				cancel()
			} else if mode == "legacy stop identification" {
				b.StopIdentification()
			} else {
				b.StopSync()
			}
			c := syncFinished(t, b)
			if c.Sync.ID == 0 || c.Sync.Phase != "stopped" || c.Scanning {
				t.Fatalf("%+v", c)
			}
			close(release)
		})
	}
}

type unmatchedSyncProvider struct{ metadataFake }

func (*unmatchedSyncProvider) Search(context.Context, string, string) ([]tmdb.Movie, error) {
	return nil, nil
}

func TestSyncConfiguredUnmatched(t *testing.T) {
	b, _, _ := metadataBrowser(t, "")
	defer b.Close()
	entries := append([]webdav.Entry(nil), b.movies.entries...)
	b.session.Client = syncReader(func(context.Context, *url.URL) ([]webdav.Entry, error) { return entries, nil })
	b.provider = &unmatchedSyncProvider{}
	b.SyncMovies()
	c := syncFinished(t, b)
	if c.Sync.Phase != "completed" || c.Identification.Unmatched != 1 || c.Identification.Processed != 1 {
		t.Fatalf("%+v", c)
	}
}
