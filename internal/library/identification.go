package library

import (
	"context"
	"strings"
	"time"

	"github.com/16ur/arag/internal/tmdb"
)

// IdentificationProgress describes the latest bulk identification run.
type IdentificationProgress struct {
	Refreshing bool   `json:"refreshing,omitempty"`
	Running    bool   `json:"running"`
	Total      int    `json:"total"`
	Processed  int    `json:"processed"`
	Identified int    `json:"identified"`
	Unmatched  int    `json:"unmatched"`
	Skipped    int    `json:"skipped"`
	Error      string `json:"error"`
	Stopped    bool   `json:"stopped"`
}

type identificationState struct {
	progress   IdentificationProgress
	cancel     context.CancelFunc
	generation uint64
}

type identificationEntry struct {
	key, name string
	tmdbID    int
}

// RefreshMovieMetadata updates saved associations by ID without changing watch history.
func (b *Browser) RefreshMovieMetadata() (Catalog, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.session == nil || b.movies.cancel != nil || b.movies.updated == "" || b.syncProgress.Running {
		return Catalog{}, ErrMetadataScan
	}
	if !b.metadataConfiguredLocked() {
		return Catalog{}, ErrMetadataUnavailable
	}
	if b.identification.progress.Running {
		return b.moviesLocked(), nil
	}
	entries := []identificationEntry{}
	for _, e := range b.movies.entries {
		key := strings.TrimPrefix(e.URL.Path, b.movies.root.Path)
		if movie, ok := b.movies.metadata[key]; ok {
			entries = append(entries, identificationEntry{key: key, tmdbID: movie.ID})
		}
	}
	ctx, cancel := context.WithCancel(b.ctx)
	s := &b.identification
	s.generation++
	s.cancel = cancel
	s.progress = IdentificationProgress{Running: true, Refreshing: true, Total: len(entries)}
	go b.identifyEntries(ctx, s.generation, b.provider, entries)
	return b.moviesLocked(), nil
}

// StartIdentification identifies missing associations in a fixed snapshot on the application context.
// Repeated calls while running return the same job's progress.
func (b *Browser) StartIdentification() (Catalog, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.syncProgress.Running {
		return b.moviesLocked(), ErrMetadataScan
	}
	return b.startIdentificationLocked()
}

func (b *Browser) startIdentificationLocked() (Catalog, error) {
	if b.session == nil || b.movies.cancel != nil || b.movies.updated == "" {
		return Catalog{}, ErrMetadataScan
	}
	if !b.metadataConfiguredLocked() {
		return Catalog{}, ErrMetadataUnavailable
	}
	if b.identification.progress.Running {
		return b.moviesLocked(), nil
	}
	entries := []identificationEntry{}
	if b.tvMode {
		groups := b.tvGroupsLocked()
		for _, group := range groups {
			matched := false
			for _, key := range group.keys {
				if _, ok := b.movies.metadata[key]; ok {
					matched = true
					break
				}
			}
			if !matched {
				entries = append(entries, identificationEntry{key: group.keys[0], name: group.name})
			}
		}
	} else {
		for _, e := range b.movies.entries {
			key := strings.TrimPrefix(e.URL.Path, b.movies.root.Path)
			if _, ok := b.movies.metadata[key]; !ok {
				entries = append(entries, identificationEntry{key: key, name: e.Name})
			}
		}
	}
	ctx, cancel := context.WithCancel(b.ctx)
	s := &b.identification
	s.generation++
	s.cancel = cancel
	s.progress = IdentificationProgress{Running: true, Total: len(entries)}
	go b.identifyEntries(ctx, s.generation, b.provider, entries)
	return b.moviesLocked(), nil
}

// StopIdentification cancels in-flight work and immediately releases the active run.
func (b *Browser) StopIdentification() (Catalog, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stopSyncLocked()
	b.stopIdentificationLocked()
	if b.session == nil {
		return Catalog{}, ErrMetadataScan
	}
	return b.moviesLocked(), nil
}

func (b *Browser) stopIdentificationLocked() {
	s := &b.identification
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	if s.progress.Running {
		s.progress.Running = false
		s.progress.Stopped = true
	}
	s.generation++
}

func (b *Browser) identifyEntries(ctx context.Context, generation uint64, provider MetadataProvider, entries []identificationEntry) {
	defer func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		s := &b.identification
		if s.generation != generation {
			return
		}
		s.progress.Running = false
		s.progress.Stopped = ctx.Err() != nil
		if b.syncProgress.Running && b.syncProgress.Phase == "identifying" {
			phase := "completed"
			if s.progress.Error != "" {
				phase = "error"
			} else if s.progress.Stopped {
				phase = "stopped"
			}
			b.finishSyncLocked(phase, s.progress.Error)
		}
		if s.cancel != nil {
			s.cancel()
			s.cancel = nil
		}
	}()
	for i, entry := range entries {
		if i > 0 {
			timer := time.NewTimer(300 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
		b.mu.Lock()
		if ctx.Err() != nil || b.identification.generation != generation {
			b.mu.Unlock()
			return
		}
		current, exists := b.movies.metadata[entry.key]
		skip := exists
		if entry.tmdbID > 0 {
			skip = !exists || current.ID != entry.tmdbID
		}
		if skip {
			b.identification.progress.Skipped++
			b.identification.progress.Processed++
		}
		b.mu.Unlock()
		if skip {
			continue
		}
		query, year := tmdb.Guess(entry.name)
		var movie *tmdb.Movie
		var problem error
		if entry.tmdbID > 0 {
			details, err := provider.Details(ctx, entry.tmdbID)
			if err != nil {
				problem = ErrMetadataUnavailable
			} else if details.ID != entry.tmdbID || !validMetadata(details) {
				problem = ErrMetadataInvalid
			} else {
				movie = &details
			}
		} else if len(query) > 0 && len(query) <= 200 && validYear(year) {
			candidates, err := provider.Search(ctx, query, year)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				problem = ErrMetadataUnavailable
			} else if len(candidates) > 0 {
				candidate := candidates[0]
				if candidate.ID <= 0 {
					problem = ErrMetadataInvalid
				} else {
					details, err := provider.Details(ctx, candidate.ID)
					if err != nil {
						problem = ErrMetadataUnavailable
					} else if details.ID != candidate.ID || !validMetadata(details) {
						problem = ErrMetadataInvalid
					} else {
						movie = &details
					}
				}
			}
		}
		b.mu.Lock()
		if ctx.Err() != nil || b.identification.generation != generation {
			b.mu.Unlock()
			return
		}
		p := &b.identification.progress
		current, exists = b.movies.metadata[entry.key]
		skip = exists
		if entry.tmdbID > 0 {
			skip = !exists || current.ID != entry.tmdbID
		}
		if skip {
			p.Skipped++
		} else if problem != nil {
			p.Error = problem.Error()
			if entry.tmdbID > 0 {
				p.Unmatched++
				p.Processed++
				b.mu.Unlock()
				continue
			}
			b.mu.Unlock()
			return
		} else if movie == nil {
			p.Unmatched++
		} else if err := b.persistIdentificationMetadataLocked(entry.key, movie); err != nil {
			p.Error = ErrMetadataSave.Error()
			b.mu.Unlock()
			return
		} else {
			p.Identified++
		}
		p.Processed++
		b.mu.Unlock()
	}
}
