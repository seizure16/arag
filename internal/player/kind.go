package player

import (
	"fmt"
	"runtime"
	"strings"
)

// Kind identifies an external video player selection.
type Kind string

const (
	// KindAuto selects the preferred compatible player for the current platform.
	KindAuto Kind = "auto"
	// KindIINA explicitly selects IINA.
	KindIINA Kind = "iina"
)

// ParseKind validates a player selection entered by a user.
func ParseKind(value string) (Kind, error) {
	kind := Kind(strings.ToLower(strings.TrimSpace(value)))
	switch kind {
	case KindAuto, KindIINA:
		return kind, nil
	default:
		return "", fmt.Errorf("%w %q (available: auto, iina)", ErrUnknownPlayer, value)
	}
}

// Resolve creates the selected launcher for the current platform.
func Resolve(kind Kind) (Player, error) {
	return resolve(kind, runtime.GOOS, []launcherRegistration{
		{
			kind:      KindIINA,
			platforms: []string{"darwin"},
			new:       func() Player { return NewIINA() },
		},
	})
}

type launcherFactory func() Player

type launcherRegistration struct {
	kind      Kind
	platforms []string
	new       launcherFactory
}

func resolve(kind Kind, platform string, registrations []launcherRegistration) (Player, error) {
	if kind == KindAuto {
		for _, registration := range registrations {
			if registration.supports(platform) {
				return registration.new(), nil
			}
		}
		return nil, fmt.Errorf("%w: no compatible player for %s", ErrUnavailable, platform)
	}
	for _, registration := range registrations {
		if registration.kind != kind {
			continue
		}
		if !registration.supports(platform) {
			return nil, fmt.Errorf("%w: %s is unavailable on %s", ErrUnsupportedPlatform, kind, platform)
		}
		return registration.new(), nil
	}
	return nil, fmt.Errorf("%w %q", ErrUnknownPlayer, kind)
}

func (registration launcherRegistration) supports(platform string) bool {
	for _, candidate := range registration.platforms {
		if candidate == platform {
			return true
		}
	}
	return false
}
