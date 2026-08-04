package player

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"runtime"
)

const (
	macOSOpenPath = "/usr/bin/open"
	iinaAppName   = "IINA"
)

var (
	// ErrInvalidMediaURL indicates that a player received an unsafe or
	// unsupported media URL.
	ErrInvalidMediaURL = errors.New("invalid media URL")
)

// IINA opens loopback media URLs in the IINA macOS application.
type IINA struct {
	platform string
	commands commandExecutor
}

// NewIINA creates an IINA launcher for the current platform.
func NewIINA() *IINA {
	return &IINA{
		platform: runtime.GOOS,
		commands: newOSCommandExecutor(),
	}
}

// Open validates the local stream URL and asks macOS to open it in IINA.
func (i *IINA) Open(ctx context.Context, mediaURL *url.URL) error {
	if err := validateLoopbackMediaURL(mediaURL); err != nil {
		return err
	}
	if i.platform != "darwin" {
		return fmt.Errorf("%w: IINA requires macOS", ErrUnsupportedPlatform)
	}
	if ctx == nil {
		return errors.New("launch IINA: context is required")
	}
	if i.commands == nil {
		return errors.New("launch IINA: command runner is unavailable")
	}
	if err := i.commands.Run(
		ctx,
		macOSOpenPath,
		"-a",
		iinaAppName,
		"-u",
		mediaURL.String(),
	); err != nil {
		return fmt.Errorf("launch IINA: %w", err)
	}
	return nil
}

func validateLoopbackMediaURL(mediaURL *url.URL) error {
	if mediaURL == nil {
		return fmt.Errorf("%w: URL is required", ErrInvalidMediaURL)
	}
	if mediaURL.Scheme != "http" {
		return fmt.Errorf("%w: URL must use HTTP", ErrInvalidMediaURL)
	}
	if mediaURL.User != nil {
		return fmt.Errorf("%w: URL must not contain credentials", ErrInvalidMediaURL)
	}
	address := net.ParseIP(mediaURL.Hostname())
	if address == nil || !address.IsLoopback() {
		return fmt.Errorf("%w: URL must use a loopback address", ErrInvalidMediaURL)
	}
	if mediaURL.Port() == "" {
		return fmt.Errorf("%w: URL requires a port", ErrInvalidMediaURL)
	}
	if mediaURL.Path == "" || mediaURL.Path == "/" {
		return fmt.Errorf("%w: URL requires a stream token", ErrInvalidMediaURL)
	}
	if mediaURL.RawQuery != "" || mediaURL.Fragment != "" {
		return fmt.Errorf("%w: query and fragment are not allowed", ErrInvalidMediaURL)
	}
	return nil
}

var _ Player = (*IINA)(nil)
