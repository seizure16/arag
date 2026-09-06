package app

import (
	"context"
	"strings"
	"testing"

	"github.com/16ur/arag/internal/player"
	"github.com/16ur/arag/internal/webdav"
)

func TestModelCyclesWatchedFilterWithoutWebDAVRequest(t *testing.T) {
	t.Parallel()

	watchedVideo := webdav.Entry{
		Name: "watched.mkv",
		URL:  mustParseURL(t, "https://example.com/webdav/watched.mkv"),
	}
	identifier, _ := watchedEntryID("account", watchedVideo)
	history := &fakeWatchedHistory{identifiers: []string{identifier}}
	reader := &fakeDirectoryReader{}
	model := NewModel(context.Background(), reader, player.Unavailable{}, history, "account")
	model.Update(entriesLoadedMsg{entries: []webdav.Entry{
		watchedVideo,
		{Name: "pending.mp4", URL: mustParseURL(t, "https://example.com/webdav/pending.mp4")},
		{Name: "notes.txt", URL: mustParseURL(t, "https://example.com/webdav/notes.txt")},
		{Name: "Series", IsCollection: true, URL: mustParseURL(t, "https://example.com/webdav/Series/")},
	}})

	model.Update(key("f"))
	view := viewText(model)
	if model.watchedFilter != filterUnwatched || len(model.visibleEntries) != 2 ||
		!strings.Contains(view, "pending.mp4") || !strings.Contains(view, "Series/") ||
		strings.Contains(view, "watched.mkv") || strings.Contains(view, "notes.txt") {
		t.Fatalf("unwatched filter View() = %q", view)
	}
	if !strings.Contains(view, "f unwatched") {
		t.Fatalf("unwatched filter is not visible in footer: %q", view)
	}

	model.Update(key("f"))
	view = viewText(model)
	if model.watchedFilter != filterWatched || len(model.visibleEntries) != 1 ||
		!strings.Contains(view, "watched.mkv") || strings.Contains(view, "pending.mp4") {
		t.Fatalf("watched filter View() = %q", view)
	}

	model.Update(key("f"))
	if model.watchedFilter != filterAll || len(model.visibleEntries) != 4 {
		t.Fatalf("all filter = %v, visible %v", model.watchedFilter, model.visibleEntries)
	}
	if reader.calls != 0 {
		t.Fatalf("filtering performed %d WebDAV requests", reader.calls)
	}
}

func TestWatchedFilterCombinesWithSearch(t *testing.T) {
	t.Parallel()

	model := NewModel(context.Background(), &fakeDirectoryReader{}, player.Unavailable{}, nil, "account")
	model.Update(entriesLoadedMsg{entries: []webdav.Entry{
		{Name: "The Office", IsCollection: true, URL: mustParseURL(t, "https://example.com/The%20Office/")},
		{Name: "Other Series", IsCollection: true, URL: mustParseURL(t, "https://example.com/Other%20Series/")},
	}})
	model.Update(key("f"))
	model.Update(key("/"))
	model.Update(key("office"))

	view := viewText(model)
	if len(model.visibleEntries) != 1 || !strings.Contains(view, "The Office/") || strings.Contains(view, "Other Series/") {
		t.Fatalf("combined filter View() = %q", view)
	}
	if !strings.Contains(view, "1/2 editing · Unwatched") {
		t.Fatalf("combined filter footer = %q", view)
	}
}

func TestUpdatingWatchedStateRefreshesActiveFilter(t *testing.T) {
	t.Parallel()

	video := webdav.Entry{Name: "movie.mkv", URL: mustParseURL(t, "https://example.com/movie.mkv")}
	model := NewModel(
		context.Background(),
		&fakeDirectoryReader{},
		player.Unavailable{},
		&fakeWatchedHistory{},
		"account",
	)
	model.Update(entriesLoadedMsg{entries: []webdav.Entry{video}})
	model.Update(key("f"))

	_, command := model.Update(key("w"))
	model.Update(command())
	if len(model.visibleEntries) != 0 || !strings.Contains(viewText(model), "Filter: Unwatched") {
		t.Fatalf("marked video remained in unwatched filter: %q", viewText(model))
	}

	model.Update(key("f"))
	if len(model.visibleEntries) != 1 || !strings.Contains(viewText(model), "✓ movie.mkv") {
		t.Fatalf("marked video missing from watched filter: %q", viewText(model))
	}
}

func TestSearchTreatsFilterShortcutAsText(t *testing.T) {
	t.Parallel()

	model := loadedModel("film.mkv")
	model.Update(key("/"))
	model.Update(key("f"))
	if model.watchedFilter != filterAll || model.searchQuery != "f" {
		t.Fatalf("filter key in search = filter %v, query %q", model.watchedFilter, model.searchQuery)
	}
}

func TestWatchedFilterRemainsActiveDuringNavigation(t *testing.T) {
	t.Parallel()

	directory := webdav.Entry{
		Name:         "Season 1",
		IsCollection: true,
		URL:          mustParseURL(t, "https://example.com/Show/Season%201/"),
	}
	video := webdav.Entry{
		Name: "episode.mkv",
		URL:  mustParseURL(t, "https://example.com/Show/Season%201/episode.mkv"),
	}
	directoryID, _ := watchedEntryID("account", directory)
	videoID, _ := watchedEntryID("account", video)
	history := &fakeWatchedHistory{identifiers: []string{directoryID, videoID}}
	reader := &navigationReader{entriesByPath: map[string][]webdav.Entry{
		"/":               {directory},
		"/Show/Season 1/": {video},
	}}
	model := NewModel(context.Background(), reader, player.Unavailable{}, history, "account")
	model.Update(entriesLoadedMsg{entries: []webdav.Entry{directory}})
	model.Update(key("f"))
	model.Update(key("f"))

	_, command := model.Update(key("enter"))
	model.Update(command())
	if model.watchedFilter != filterWatched || len(model.visibleEntries) != 1 ||
		model.selectedEntry() == nil || model.selectedEntry().Name != "episode.mkv" {
		t.Fatalf("filter after entering directory = %v, entries %v", model.watchedFilter, model.visibleEntries)
	}

	_, command = model.Update(key("left"))
	model.Update(command())
	if model.watchedFilter != filterWatched || len(model.visibleEntries) != 1 ||
		model.selectedEntry() == nil || model.selectedEntry().Name != "Season 1" {
		t.Fatalf("filter after leaving directory = %v, entries %v", model.watchedFilter, model.visibleEntries)
	}
}
