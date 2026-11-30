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

func TestSetManyPersistenceAndRollback(t *testing.T) {
	p := filepath.Join(t.TempDir(), "watched.json")
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetMany([]string{"a", "b", "a"}, true); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(p)
	if err != nil || strings.Join(reopened.IDs(), ",") != "a,b" {
		t.Fatalf("reopen: %v %v", reopened, err)
	}
	if err := s.SetMany([]string{"c", ""}, true); err == nil {
		t.Fatal("accepted empty identifier")
	}
	if strings.Join(s.IDs(), ",") != "a,b" {
		t.Fatal("validation changed state")
	}
	if err := s.SetMany([]string{"a", "b"}, false); err != nil {
		t.Fatal(err)
	}
	reopened, err = Open(p)
	if err != nil || len(reopened.IDs()) != 0 {
		t.Fatal("removals not persisted")
	}
	if err := s.SetMany([]string{"a", "b"}, true); err != nil {
		t.Fatal(err)
	}
	// A nonempty directory cannot be replaced by the atomic file rename.
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(p, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, "keep"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMany([]string{"a", "b"}, false); err == nil {
		t.Fatal("expected persistence failure")
	}
	if strings.Join(s.IDs(), ",") != "a,b" {
		t.Fatal("failure changed state")
	}
}
