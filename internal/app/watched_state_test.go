package app

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/16ur/arag/internal/player"
	"github.com/16ur/arag/internal/webdav"
)

func TestModelMarksAndUnmarksDirectoryAsWatched(t *testing.T) {
	t.Parallel()

	directoryURL := mustParseURL(t, "https://example.com/webdav/The%20Office/Season%201/")
	history := &fakeWatchedHistory{}
	model := NewModel(context.Background(), &fakeDirectoryReader{}, player.Unavailable{}, history, "account")
	model.Update(entriesLoadedMsg{entries: []webdav.Entry{{
		Name:         "Season 1",
		IsCollection: true,
		URL:          directoryURL,
	}}})

	_, command := model.Update(key("w"))
	if command == nil || !model.savingWatched {
		t.Fatal("w did not start saving directory watched state")
	}
	model.Update(command())
	if len(history.changes) != 1 || !history.changes[0].watched {
		t.Fatalf("history changes = %+v", history.changes)
	}
	view := viewText(model)
	if !strings.Contains(view, "> ✓ Season 1/") || !strings.Contains(view, "Completed") || !strings.Contains(view, "Yes") {
		t.Fatalf("watched directory View() = %q", view)
	}

	_, command = model.Update(key("w"))
	model.Update(command())
	if len(history.changes) != 2 || history.changes[1].watched {
		t.Fatalf("history changes after unmark = %+v", history.changes)
	}
	if view := viewText(model); strings.Contains(view, "✓ Season 1/") || !strings.Contains(view, "Directory marked as incomplete") {
		t.Fatalf("unwatched directory View() = %q", view)
	}
}

func TestDirectoryWatchedStateIsExplicitAndPersistent(t *testing.T) {
	t.Parallel()

	directory := webdav.Entry{
		Name:         "Season 2",
		IsCollection: true,
		URL:          mustParseURL(t, "https://example.com/webdav/The%20Office/Season%202"),
	}
	identifier, ok := watchedEntryID("account", directory)
	if !ok {
		t.Fatal("watchedEntryID() rejected a directory")
	}
	history := &fakeWatchedHistory{identifiers: []string{identifier}}
	model := NewModel(context.Background(), &fakeDirectoryReader{}, player.Unavailable{}, history, "account")
	directory.URL = mustParseURL(t, "https://example.com/webdav/The%20Office/Season%202/")
	model.Update(entriesLoadedMsg{entries: []webdav.Entry{directory}})

	if !strings.Contains(viewText(model), "> ✓ Season 2/") {
		t.Fatalf("persisted directory state was not restored: %q", viewText(model))
	}
}

func TestWatchedDirectoryDoesNotMarkItsParentOrChildren(t *testing.T) {
	t.Parallel()

	season := webdav.Entry{
		Name:         "Season 1",
		IsCollection: true,
		URL:          mustParseURL(t, "https://example.com/webdav/The%20Office/Season%201/"),
	}
	identifier, _ := watchedEntryID("account", season)
	history := &fakeWatchedHistory{identifiers: []string{identifier}}
	model := NewModel(context.Background(), &fakeDirectoryReader{}, player.Unavailable{}, history, "account")
	model.Update(entriesLoadedMsg{entries: []webdav.Entry{
		{
			Name:         "The Office",
			IsCollection: true,
			URL:          mustParseURL(t, "https://example.com/webdav/The%20Office/"),
		},
		{
			Name: "episode.mkv",
			URL:  mustParseURL(t, "https://example.com/webdav/The%20Office/Season%201/episode.mkv"),
		},
	}})

	if strings.Contains(viewText(model), "✓ The Office/") || strings.Contains(viewText(model), "✓ episode.mkv") {
		t.Fatalf("directory state propagated to another entry: %q", viewText(model))
	}
}

func TestWatchedDirectoryIdentifierIsPrivateAndScoped(t *testing.T) {
	t.Parallel()

	privateURL := mustParseURL(t, "https://alice:secret@example.com/The%20Office/Season%201?token=sensitive#fragment")
	cleanURL := mustParseURL(t, "https://example.com/The%20Office/Season%201/")
	privateID, ok := watchedEntryID("account-a", webdav.Entry{Name: "Season 1", IsCollection: true, URL: privateURL})
	if !ok {
		t.Fatal("watchedEntryID() rejected a directory")
	}
	cleanID, _ := watchedEntryID("account-a", webdav.Entry{Name: "Season 1", IsCollection: true, URL: cleanURL})
	otherAccountID, _ := watchedEntryID("account-b", webdav.Entry{Name: "Season 1", IsCollection: true, URL: cleanURL})
	if privateID != cleanID {
		t.Fatal("credentials, queries, fragments, or trailing slash changed the directory identifier")
	}
	if privateID == otherAccountID {
		t.Fatal("different account scopes produced the same directory identifier")
	}
	if strings.Contains(privateID, "Office") || strings.Contains(privateID, "secret") || len(privateID) != 64 {
		t.Fatalf("directory identifier is not an opaque SHA-256 value: %q", privateID)
	}
}

func mustParseURL(t *testing.T, value string) *url.URL {
	t.Helper()
	parsed, err := url.Parse(value)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}
