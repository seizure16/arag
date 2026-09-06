package app

import "github.com/16ur/arag/internal/webdav"

type watchedFilter uint8

const (
	filterAll watchedFilter = iota
	filterUnwatched
	filterWatched
)

func (filter watchedFilter) next() watchedFilter {
	switch filter {
	case filterAll:
		return filterUnwatched
	case filterUnwatched:
		return filterWatched
	default:
		return filterAll
	}
}

func (filter watchedFilter) label() string {
	switch filter {
	case filterUnwatched:
		return "Unwatched"
	case filterWatched:
		return "Watched"
	default:
		return "All"
	}
}

func (filter watchedFilter) matches(entry webdav.Entry, watched bool) bool {
	if filter == filterAll {
		return true
	}
	if !tracksWatchedState(entry) {
		return false
	}
	if filter == filterWatched {
		return watched
	}
	return !watched
}

func tracksWatchedState(entry webdav.Entry) bool {
	return entry.URL != nil && (entry.IsCollection || isVideoFile(entry.Name))
}
