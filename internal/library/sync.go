package library

import (
	"context"
	"errors"
)

// SyncProgress describes the latest application-owned scan and identification run.
// ID increases across reconnects; the zero value means no run in this session.
type SyncProgress struct {
	ID      uint64 `json:"id"`
	Running bool   `json:"running"`
	Phase   string `json:"phase"`
	Error   string `json:"error"`
}

// SyncMovies starts a full scan followed by identification when configured.
// Calls during an active sync return the same run without restarting it.
func (b *Browser) SyncMovies() (Catalog, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.session == nil {
		return Catalog{}, errors.New("Connect to a WebDAV server first.")
	}
	if b.syncProgress.Running {
		return b.moviesLocked(), nil
	}
	b.cancelScanLocked()
	b.stopIdentificationLocked()
	b.syncGeneration++
	id := b.syncGeneration
	b.syncProgress = SyncProgress{ID: id, Running: true, Phase: "scanning"}
	b.syncWatch = context.AfterFunc(b.ctx, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.syncProgress.ID == id && b.syncProgress.Running {
			b.stopSyncLocked()
		}
	})
	_, err := b.scanMoviesLocked()
	if b.movies.cancel == nil {
		b.scanSyncCompleteLocked()
	}
	return b.moviesLocked(), err
}

// StopSync immediately invalidates active work without removing saved results.
// Terminal status, including errors, is preserved when no sync is running.
func (b *Browser) StopSync() (Catalog, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.session == nil {
		return Catalog{}, errors.New("Connect to a WebDAV server first.")
	}
	b.stopSyncLocked()
	// Legacy scan and identification jobs also belong to the library lifecycle.
	if b.movies.cancel != nil || b.identification.progress.Running {
		b.cancelScanLocked()
		b.stopIdentificationLocked()
		if b.syncProgress.ID == 0 {
			b.syncGeneration++
			b.syncProgress = SyncProgress{ID: b.syncGeneration}
		}
		b.finishSyncLocked("stopped", "")
	}
	return b.moviesLocked(), nil
}

func (b *Browser) cancelScanLocked() {
	if b.movies.cancel != nil {
		b.movies.cancel()
		b.movies.cancel = nil
	}
	b.movies.generation++
	b.movies.progress = nil
}

func (b *Browser) stopSyncLocked() {
	if !b.syncProgress.Running {
		return
	}
	b.cancelScanLocked()
	b.stopIdentificationLocked()
	b.finishSyncLocked("stopped", "")
}

func (b *Browser) finishSyncLocked(phase, problem string) {
	b.syncProgress.Running = false
	b.syncProgress.Phase = phase
	b.syncProgress.Error = problem
	if b.syncWatch != nil {
		b.syncWatch()
		b.syncWatch = nil
	}
}

func (b *Browser) scanSyncCompleteLocked() {
	if !b.syncProgress.Running || b.syncProgress.Phase != "scanning" {
		return
	}
	if b.ctx.Err() != nil {
		b.finishSyncLocked("stopped", "")
		return
	}
	if b.movies.problem != "" {
		b.finishSyncLocked("error", b.movies.problem)
		return
	}
	if !b.metadataConfiguredLocked() {
		b.finishSyncLocked("completed", "")
		return
	}
	b.syncProgress.Phase = "identifying"
	if _, err := b.startIdentificationLocked(); err != nil {
		b.finishSyncLocked("error", err.Error())
	}
}
