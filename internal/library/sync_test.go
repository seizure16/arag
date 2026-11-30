package library_test

import (
	"context"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/16ur/arag/internal/library"
	"github.com/16ur/arag/internal/webdav"
)

func waitSync(t *testing.T, b *library.Browser) library.Catalog {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		c := catalogSnapshot(t, b)
		if !c.Sync.Running {
			return c
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("sync did not finish")
	return library.Catalog{}
}

func TestSyncScanOnlyAndFailure(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "failure"}[fail], func(t *testing.T) {
			b, _ := catalogBrowser(t, catalogReader(func(context.Context, *url.URL) ([]webdav.Entry, error) {
				if fail {
					return nil, errors.New("secret")
				}
				return []webdav.Entry{catalogEntry("films/Movie.mkv", false)}, nil
			}), "films", "", "scope")
			first, err := b.SyncMovies()
			if err != nil {
				t.Fatal(err)
			}
			c := waitSync(t, b)
			if c.Sync.ID != first.Sync.ID || c.Sync.ID == 0 {
				t.Fatalf("%+v", c.Sync)
			}
			if fail {
				if c.Sync.Phase != "error" || c.Sync.Error == "" {
					t.Fatalf("%+v", c)
				}
			} else if c.Sync.Phase != "completed" || len(c.Entries) != 1 {
				t.Fatalf("%+v", c)
			}
			stopped, _ := b.StopSync()
			if stopped.Sync != c.Sync {
				t.Fatal("stop changed terminal result")
			}
		})
	}
}

func TestSyncStopScanAndReconnect(t *testing.T) {
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	b, _ := catalogBrowser(t, catalogReader(func(context.Context, *url.URL) ([]webdav.Entry, error) {
		close(entered)
		<-release
		defer close(done)
		return []webdav.Entry{catalogEntry("films/stale.mkv", false)}, nil
	}), "films", "", "scope")
	first, _ := b.SyncMovies()
	<-entered
	repeat, _ := b.SyncMovies()
	if repeat.Sync != first.Sync {
		t.Fatal("sync restarted")
	}
	stopped, _ := b.StopSync()
	if stopped.Scanning || stopped.Sync.Phase != "stopped" {
		t.Fatalf("%+v", stopped)
	}
	close(release)
	<-done
	connect(t, b)
	c := catalogSnapshot(t, b)
	if c.Sync.Phase != "" || len(c.Entries) != 0 {
		t.Fatalf("%+v", c)
	}
}
