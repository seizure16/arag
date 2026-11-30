package watched

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"strings"

	"github.com/16ur/arag/internal/webdav"
)

// EntryID derives a stable opaque identifier shared by the interfaces.
func EntryID(scope string, entry webdav.Entry) (string, bool) {
	if entry.URL == nil || (!entry.IsCollection && !IsVideo(entry.Name)) {
		return "", false
	}
	copy := *entry.URL
	entryURL := &copy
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

// IsVideo reports whether a filename has a supported video extension.
func IsVideo(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == ".mkv" || ext == ".mp4"
}
