package player

import (
	"errors"
	"testing"
)

func TestParseKind(t *testing.T) {
	t.Parallel()

	tests := map[string]Kind{
		"auto":   KindAuto,
		" AUTO ": KindAuto,
		"iina":   KindIINA,
		"IINA":   KindIINA,
	}
	for value, want := range tests {
		value := value
		want := want
		t.Run(value, func(t *testing.T) {
			t.Parallel()
			got, err := ParseKind(value)
			if err != nil || got != want {
				t.Fatalf("ParseKind(%q) = %q, %v; want %q", value, got, err, want)
			}
		})
	}
	if _, err := ParseKind("vlc"); !errors.Is(err, ErrUnknownPlayer) {
		t.Fatalf("ParseKind(vlc) error = %v, want ErrUnknownPlayer", err)
	}
}

func TestResolveAutoSelectsIINAOnMacOS(t *testing.T) {
	t.Parallel()

	want := Unavailable{}
	registrations := []launcherRegistration{{
		kind:      KindIINA,
		platforms: []string{"darwin"},
		new:       func() Player { return want },
	}}
	got, err := resolve(KindAuto, "darwin", registrations)
	if err != nil || got != want {
		t.Fatalf("resolve(auto, darwin) = %#v, %v", got, err)
	}
}

func TestResolveRejectsUnavailableAndUnsupportedSelections(t *testing.T) {
	t.Parallel()

	registrations := []launcherRegistration{{
		kind:      KindIINA,
		platforms: []string{"darwin"},
		new:       func() Player { return Unavailable{} },
	}}
	if _, err := resolve(KindAuto, "windows", registrations); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("resolve(auto, windows) error = %v, want ErrUnavailable", err)
	}
	if _, err := resolve(KindIINA, "windows", registrations); !errors.Is(err, ErrUnsupportedPlatform) {
		t.Fatalf("resolve(iina, windows) error = %v, want ErrUnsupportedPlatform", err)
	}
	if _, err := resolve(Kind("missing"), "darwin", registrations); !errors.Is(err, ErrUnknownPlayer) {
		t.Fatalf("resolve(missing, darwin) error = %v, want ErrUnknownPlayer", err)
	}
}

func TestResolveAutoUsesRegistrationOrder(t *testing.T) {
	t.Parallel()

	first := Unavailable{Cause: errors.New("first")}
	second := Unavailable{Cause: errors.New("second")}
	got, err := resolve(KindAuto, "darwin", []launcherRegistration{
		{kind: KindIINA, platforms: []string{"darwin"}, new: func() Player { return first }},
		{kind: Kind("other"), platforms: []string{"darwin"}, new: func() Player { return second }},
	})
	if err != nil || got != first {
		t.Fatalf("resolve(auto) = %#v, %v; want first registration", got, err)
	}
}
