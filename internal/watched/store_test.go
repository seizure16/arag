package watched

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestStorePersistsWatchedIdentifiers(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "arag", "watched.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if identifiers := store.IDs(); len(identifiers) != 0 {
		t.Fatalf("initial identifiers = %v, want none", identifiers)
	}
	if err := store.Set("video-b", true); err != nil {
		t.Fatal(err)
	}
	if err := store.Set("video-a", true); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(reopened.IDs(), ","); got != "video-a,video-b" {
		t.Fatalf("reopened identifiers = %q", got)
	}
	if err := reopened.Set("video-a", false); err != nil {
		t.Fatal(err)
	}
	final, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(final.IDs(), ","); got != "video-b" {
		t.Fatalf("identifiers after removal = %q", got)
	}
}

func TestStoreProtectsHistoryFile(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows protects the user configuration directory with ACLs instead of Unix mode bits")
	}

	path := filepath.Join(t.TempDir(), "watched.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Set("opaque-identifier", true); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if permissions := info.Mode().Perm(); permissions != 0o600 {
		t.Fatalf("history permissions = %o, want 600", permissions)
	}
}

func TestStoreRejectsInvalidDataWithoutOverwritingIt(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "watched.json")
	contents := []byte("not JSON\n")
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil {
		t.Fatal("Open() accepted invalid history data")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(contents) {
		t.Fatal("Open() modified invalid history data")
	}
}
