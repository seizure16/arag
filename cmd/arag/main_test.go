package main

import (
	"bytes"
	"context"
	"errors"
	"flag"

	"io"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/16ur/arag/internal/library"
	"github.com/16ur/arag/internal/player"
	"github.com/16ur/arag/internal/webdav"
)

type fakeReader struct{}

func (fakeReader) ReadDir(context.Context, *url.URL) ([]webdav.Entry, error) {
	return nil, nil
}

type recordingReader struct {
	entries   []webdav.Entry
	calls     int
	directory *url.URL
}

func (reader *recordingReader) ReadDir(_ context.Context, directory *url.URL) ([]webdav.Entry, error) {
	reader.calls++
	reader.directory = directory
	return reader.entries, nil
}

func TestSessionFactoryAuthenticatesAndLoadsRoot(t *testing.T) {
	t.Parallel()

	reader := &recordingReader{entries: []webdav.Entry{{Name: "Movies", IsCollection: true}}}
	var receivedConfig webdav.Config
	var playerUsername string
	var playerPassword string
	var playerKind player.Kind
	factory := newSessionFactory(
		5*time.Second,
		player.KindIINA,
		func(config webdav.Config) (directoryReader, error) {
			receivedConfig = config
			return reader, nil
		},
		func(username, password string, kind player.Kind) player.Player {
			playerUsername = username
			playerPassword = password
			playerKind = kind
			return player.Unavailable{}
		},
	)
	session, err := factory(context.Background(), library.Config{
		URL:      "https://example.com/webdav",
		Username: "seiz",
		Password: "secret",
	})
	if err != nil {
		t.Fatalf("factory() error = %v", err)
	}
	if receivedConfig.BaseURL != "https://example.com/webdav" ||
		receivedConfig.Username != "seiz" ||
		receivedConfig.Password != "secret" ||
		receivedConfig.RequestTimeout != 5*time.Second {
		t.Error("client factory did not receive the expected connection form values")
	}
	if reader.calls != 1 || reader.directory != nil {
		t.Fatalf("root reads = %d, directory = %v", reader.calls, reader.directory)
	}
	if playerUsername != "seiz" || playerPassword != "secret" {
		t.Error("player factory did not receive the WebDAV credentials")
	}
	if playerKind != player.KindIINA {
		t.Fatalf("player kind = %q, want iina", playerKind)
	}
	if session.Client != reader || len(session.Entries) != 1 || session.Entries[0].Name != "Movies" {
		t.Fatal("session does not contain the authenticated root data")
	}
	if session.Scope != "https://example.com/webdav\x00seiz" {
		t.Fatalf("watched scope = %q", session.Scope)
	}
}

func TestWatchedScopeNormalizesServerAndUsername(t *testing.T) {
	t.Parallel()

	got := watchedScope(" HTTPS://EXAMPLE.COM/webdav/?token=ignored#fragment ", " alice ")
	if got != "https://example.com/webdav\x00alice" {
		t.Fatalf("watchedScope() = %q", got)
	}
}

func TestCLIValidation(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-url", "https://example.com"}, "flag provided but not defined"},
		{[]string{"-user", "alice"}, "flag provided but not defined"},
		{[]string{"-password", "secret"}, "flag provided but not defined"},
		{[]string{"extra"}, "unexpected argument"},
		{[]string{"-timeout", "0"}, "timeout must be positive"},
		{[]string{"-timeout", "-1s"}, "timeout must be positive"},
		{[]string{"-timeout", "bad"}, "invalid value"},
		{[]string{"-player", "vlc"}, "available: auto, iina"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			err := run(context.Background(), tc.args, io.Discard, io.Discard, nil, nil, nil, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestHelpAndVersionDoNotInitializeDependencies(t *testing.T) {
	for _, args := range [][]string{{"-help"}, {"-version"}, {"-web", "-version"}, {"-web=false", "-version"}} {
		var out, diagnostic bytes.Buffer
		err := run(context.Background(), args, &out, &diagnostic, nil, nil, nil, nil)
		if args[0] == "-help" {
			if !errors.Is(err, flag.ErrHelp) {
				t.Fatalf("help error: %v", err)
			}
			text := diagnostic.String()
			if !strings.Contains(text, "deprecated") || !strings.Contains(text, "browser") || strings.Contains(text, "-url") || strings.Contains(text, "-user") {
				t.Fatalf("unexpected help: %s", text)
			}
		} else if err != nil || out.String() != "arag "+applicationVersion()+"\n" {
			t.Fatalf("version: %q, %v", out.String(), err)
		}
	}
}

func TestSessionFactoryFailureDoesNotCreatePlayer(t *testing.T) {
	want := errors.New("authentication failed")
	factory := newSessionFactory(time.Second, player.KindIINA, func(webdav.Config) (directoryReader, error) { return nil, want }, func(string, string, player.Kind) player.Player {
		t.Fatal("player created before authentication")
		return nil
	})
	_, err := factory(context.Background(), library.Config{URL: "https://example.com/"})
	if !errors.Is(err, want) {
		t.Fatalf("error = %v", err)
	}
}
