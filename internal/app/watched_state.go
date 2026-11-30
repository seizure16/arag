package app

import (
	"github.com/16ur/arag/internal/watched"
	"github.com/16ur/arag/internal/webdav"
)

func watchedEntryID(scope string, entry webdav.Entry) (string, bool) {
	return watched.EntryID(scope, entry)
}
