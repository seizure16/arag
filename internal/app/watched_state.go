package app

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"strings"

	"github.com/16ur/arag/internal/webdav"
)

func watchedEntryID(scope string, entry webdav.Entry) (string, bool) {
	if entry.URL == nil || (!entry.IsCollection && !isVideoFile(entry.Name)) {
		return "", false
	}
	entryURL := cloneURL(entry.URL)
	entryURL.User = nil
	entryURL.RawQuery = ""
	entryURL.ForceQuery = false
	entryURL.Fragment = ""
	entryURL.RawFragment = ""

	identifierInput := strings.TrimSpace(scope) + "\x00" + entryURL.String()
	if entry.IsCollection {
		entryURL.Path = path.Clean("/"+entryURL.Path) + "/"
		if entryURL.Path == "//" {
			entryURL.Path = "/"
		}
		entryURL.RawPath = ""
		identifierInput = strings.TrimSpace(scope) + "\x00directory\x00" + entryURL.String()
	}
	digest := sha256.Sum256([]byte(identifierInput))
	return hex.EncodeToString(digest[:]), true
}
