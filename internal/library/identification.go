package library

import (
	"context"
	"strings"
	"time"

	"github.com/16ur/arag/internal/tmdb"
)

// IdentificationProgress describes the latest bulk identification run.
type IdentificationProgress struct {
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

type identificationEntry struct{ key, name string }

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
	for _, e := range b.movies.entries {
		key := strings.TrimPrefix(e.URL.Path, b.movies.root.Path)
		if _, ok := b.movies.metadata[key]; !ok {
			entries = append(entries, identificationEntry{key, e.Name})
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
		_, exists := b.movies.metadata[entry.key]
		if exists {
			b.identification.progress.Skipped++
			b.identification.progress.Processed++
		}
		b.mu.Unlock()
		if exists {
			continue
		}
		query, year := tmdb.Guess(entry.name)
		var movie *tmdb.Movie
		var problem error
		if len(query) > 0 && len(query) <= 200 && validYear(year) {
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
		if _, exists := b.movies.metadata[entry.key]; exists {
			p.Skipped++
		} else if problem != nil {
			p.Error = problem.Error()
			b.mu.Unlock()
			return
		} else if movie == nil {
			p.Unmatched++
		} else if err := b.persistMetadataLocked(entry.key, movie); err != nil {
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
