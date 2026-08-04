// Package player opens remote media in an external video player.
package player

import (
	"context"
	"errors"
	"fmt"
	"net/url"
)

var (
	// ErrUnavailable indicates that no compatible external player is available.
	ErrUnavailable = errors.New("video player is unavailable")
	// ErrUnknownPlayer indicates that a configured player name is not supported.
	ErrUnknownPlayer = errors.New("unknown video player")
	// ErrUnsupportedPlatform indicates that a player cannot run on the current
	// operating system.
	ErrUnsupportedPlatform = errors.New("video player is unsupported on this platform")
)

// Player opens a media URL in an external application.
type Player interface {
	Open(context.Context, *url.URL) error
}

// Unavailable reports that player resolution did not produce a usable
// launcher. Cause may describe why resolution failed.
type Unavailable struct {
	Cause error
}

// Open reports that no external player is configured.
func (u Unavailable) Open(context.Context, *url.URL) error {
	if u.Cause != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, u.Cause)
	}
	return ErrUnavailable
}
