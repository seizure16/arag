// Package watched persists the identifiers of videos marked as watched.
package watched

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

const currentVersion = 1

type fileData struct {
	Version int      `json:"version"`
	Watched []string `json:"watched"`
}

// Store keeps opaque watched-video identifiers in a local JSON file.
type Store struct {
	mu      sync.Mutex
	path    string
	watched map[string]struct{}
}

// Open loads a watched-video store from path. A missing file starts an empty
// store and is created on the first change.
func Open(path string) (*Store, error) {
	store := &Store{
		path:    path,
		watched: make(map[string]struct{}),
	}
	contents, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read watched history: %w", err)
	}
	var data fileData
	if err := json.Unmarshal(contents, &data); err != nil {
		return nil, fmt.Errorf("decode watched history: %w", err)
	}
	if data.Version != currentVersion {
		return nil, fmt.Errorf("decode watched history: unsupported version %d", data.Version)
	}
	for _, identifier := range data.Watched {
		if identifier == "" {
			return nil, errors.New("decode watched history: identifier is empty")
		}
		store.watched[identifier] = struct{}{}
	}
	return store, nil
}

// OpenDefault opens the watched-video store in the operating system's user
// configuration directory.
func OpenDefault() (*Store, error) {
	configurationDirectory, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("locate user configuration directory: %w", err)
	}
	return Open(filepath.Join(configurationDirectory, "arag", "watched.json"))
}

// IDs returns a sorted snapshot of the watched-video identifiers.
func (s *Store) IDs() []string {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	identifiers := make([]string, 0, len(s.watched))
	for identifier := range s.watched {
		identifiers = append(identifiers, identifier)
	}
	sort.Strings(identifiers)
	return identifiers
}

// Set marks an identifier as watched or removes its watched state.
func (s *Store) Set(identifier string, isWatched bool) error {
	return s.SetMany([]string{identifier}, isWatched)
}

// SetMany atomically updates identifiers with one persistence write. Failed
// validation or persistence leaves the in-memory history unchanged.
func (s *Store) SetMany(identifiers []string, isWatched bool) error {
	if s == nil {
		return errors.New("watched history is unavailable")
	}
	for _, identifier := range identifiers {
		if identifier == "" {
			return errors.New("watched identifier is empty")
		}
	}
	if len(identifiers) == 0 {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneIdentifiers(s.watched)
	for _, identifier := range identifiers {
		if isWatched {
			next[identifier] = struct{}{}
		} else {
			delete(next, identifier)
		}
	}
	if err := writeFile(s.path, next); err != nil {
		return err
	}
	s.watched = next
	return nil
}

func cloneIdentifiers(source map[string]struct{}) map[string]struct{} {
	result := make(map[string]struct{}, len(source))
	for identifier := range source {
		result[identifier] = struct{}{}
	}
	return result
}

func writeFile(path string, records map[string]struct{}) error {
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("create watched history directory: %w", err)
	}
	identifiers := make([]string, 0, len(records))
	for identifier := range records {
		identifiers = append(identifiers, identifier)
	}
	sort.Strings(identifiers)
	contents, err := json.MarshalIndent(fileData{
		Version: currentVersion,
		Watched: identifiers,
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode watched history: %w", err)
	}
	contents = append(contents, '\n')

	temporary, err := os.CreateTemp(directory, ".watched-*.tmp")
	if err != nil {
		return fmt.Errorf("create watched history file: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0o600); err != nil {
		temporary.Close()
		return fmt.Errorf("protect watched history file: %w", err)
	}
	if _, err := temporary.Write(contents); err != nil {
		temporary.Close()
		return fmt.Errorf("write watched history: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return fmt.Errorf("sync watched history: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close watched history: %w", err)
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return fmt.Errorf("replace watched history: %w", err)
	}
	return nil
}
