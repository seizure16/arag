package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/16ur/arag/internal/library"
	"github.com/16ur/arag/internal/player"
	"github.com/16ur/arag/internal/streaming"
	"github.com/16ur/arag/internal/tmdb"
	"github.com/16ur/arag/internal/watched"
	"github.com/16ur/arag/internal/webdav"
	"github.com/16ur/arag/internal/webui"
)

var version string

type directoryReader interface {
	ReadDir(context.Context, *url.URL) ([]webdav.Entry, error)
}

type clientFactory func(webdav.Config) (directoryReader, error)

type playerFactory func(string, string, player.Kind) player.Player

type watchedHistoryFactory func() (library.History, error)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	err := run(
		ctx,
		os.Args[1:],
		os.Stdout,
		os.Stderr,
		os.Getenv,
		func() (library.History, error) {
			return watched.OpenDefault()
		},
		func(config webdav.Config) (directoryReader, error) {
			return webdav.NewClient(config)
		},
		func(username, password string, kind player.Kind) player.Player {
			launcher, resolveErr := player.Resolve(kind)
			if resolveErr != nil {
				return player.Unavailable{Cause: resolveErr}
			}
			proxy := streaming.NewProxy(streaming.Config{
				Username: username,
				Password: password,
			})
			return player.NewStreaming(proxy, launcher)
		},
	)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %s\n", err)
		os.Exit(1)
	}
}

func run(
	ctx context.Context,
	args []string,
	stdout io.Writer,
	stderr io.Writer,
	getenv func(string) string,
	newWatchedHistory watchedHistoryFactory,
	newClient clientFactory,
	newPlayer playerFactory,
) error {
	flags := flag.NewFlagSet("arag", flag.ContinueOnError)
	flags.SetOutput(stderr)

	playerName := flags.String("player", "auto", "video player: auto or iina")
	timeout := flags.Duration("timeout", 30*time.Second, "maximum duration of a WebDAV request")
	showVersion := flags.Bool("version", false, "print version and exit")
	flags.Bool("web", false, "deprecated compatibility alias; the web interface is always used")
	noBrowser := flags.Bool("no-browser", false, "do not automatically open the web interface")
	port := flags.Int("port", 0, "local web interface port (0 selects an available port)")
	tmdbKeychain := flags.Bool("tmdb-keychain", false, "load the TMDB token from the macOS login keychain when no environment token is set")
	moviesSource := flags.String("movies-source", "films/", "Movies folder relative to the WebDAV root")
	tvSource := flags.String("tv-shows-source", "series/", "TV Shows folder relative to the WebDAV root")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: arag [-no-browser] [-port PORT] [-movies-source PATH] [-tv-shows-source PATH] [-player PLAYER] [-timeout DURATION] [-version]")
		fmt.Fprintln(stderr)
		fmt.Fprintln(stderr, "Launches the local web interface. Enter WebDAV credentials in the browser.")
		fmt.Fprintln(stderr)
		flags.PrintDefaults()
	}

	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if *showVersion {
		fmt.Fprintf(stdout, "arag %s\n", applicationVersion())
		return nil
	}
	if *timeout <= 0 {
		return errors.New("timeout must be positive")
	}
	if *port < 0 || *port > 65535 {
		return errors.New("port must be between 0 and 65535")
	}
	selectedPlayer, err := player.ParseKind(*playerName)
	if err != nil {
		return fmt.Errorf("configure video player: %w", err)
	}
	var watchHistory library.History
	if newWatchedHistory != nil {
		var historyErr error
		watchHistory, historyErr = newWatchedHistory()
		if historyErr != nil {
			fmt.Fprintf(stderr, "Warning: watched history is disabled: %s\n", historyErr)
		}
	}
	token := strings.TrimSpace(getenv("ARAG_TMDB_TOKEN"))
	if *tmdbKeychain && token == "" {
		var err error
		token, err = readTMDBKeychain(ctx, keychainOutput)
		if err != nil {
			fmt.Fprintln(stderr, "Warning: TMDB token is unavailable from the macOS keychain. Browsing and playback remain available.")
		}
	}
	return runWeb(ctx, stdout, stderr, *noBrowser, *timeout, selectedPlayer, watchHistory, newClient, newPlayer, *moviesSource, token, *port, *tvSource)
}

func runWeb(ctx context.Context, stdout, stderr io.Writer, noBrowser bool, timeout time.Duration, kind player.Kind, history library.History, newClient clientFactory, newPlayer playerFactory, moviesSource, tmdbToken string, port int, tvSources ...string) error {
	browser := library.New(ctx, newSessionFactory(timeout, kind, newClient, newPlayer), history)
	configurationDirectory, err := os.UserConfigDir()
	if err != nil {
		return errors.New("could not locate the local catalog directory")
	}
	if err := browser.ConfigureMovies(moviesSource, filepath.Join(configurationDirectory, "arag", "catalog")); err != nil {
		return err
	}
	tvSource := "series/"
	if len(tvSources) > 0 {
		tvSource = tvSources[0]
	}
	if err := browser.ConfigureTVShows(tvSource, filepath.Join(configurationDirectory, "arag", "tv-catalog")); err != nil {
		return err
	}
	browser.ConfigureMetadata(tmdb.New(tmdbToken))
	server, err := webui.NewOnPort(browser, port)
	if err != nil {
		return fmt.Errorf("start local web interface: %w", err)
	}
	defer server.Close()
	fmt.Fprintf(stdout, "Arag is running at %s\nKeep Arag running during playback. Press Ctrl+C to stop.\n", server.URL())
	if !noBrowser {
		if err := exec.CommandContext(ctx, "/usr/bin/open", server.URL()).Run(); err != nil {
			fmt.Fprintln(stderr, "Could not open the browser. Open the local address above manually.")
		}
	}
	return server.Serve(ctx)
}

func applicationVersion() string {
	if version != "" {
		return version
	}
	build, ok := debug.ReadBuildInfo()
	if ok && build.Main.Version != "" && build.Main.Version != "(devel)" {
		return build.Main.Version
	}
	return "dev"
}

func newSessionFactory(timeout time.Duration, kind player.Kind, newClient clientFactory, newPlayer playerFactory) library.Factory {
	return func(requestContext context.Context, config library.Config) (library.Session, error) {
		client, err := newClient(webdav.Config{BaseURL: strings.TrimSpace(config.URL), Username: config.Username, Password: config.Password, RequestTimeout: timeout})
		if err != nil {
			return library.Session{}, err
		}
		entries, err := client.ReadDir(requestContext, nil)
		if err != nil {
			return library.Session{}, err
		}
		root, err := url.Parse(strings.TrimSpace(config.URL))
		if err != nil {
			return library.Session{}, errors.New("invalid WebDAV root")
		}
		root.Path = strings.TrimRight(root.Path, "/") + "/"
		root.RawPath = ""
		videoPlayer := newPlayer(config.Username, config.Password, kind)
		if videoPlayer == nil {
			return library.Session{}, errors.New("configure video player: player is unavailable")
		}
		return library.Session{Client: client, Player: videoPlayer, Entries: entries, Scope: watchedScope(config.URL, config.Username), Root: root}, nil
	}
}

func watchedScope(baseURL, username string) string {
	normalizedURL := strings.TrimSpace(baseURL)
	parsedURL, err := url.Parse(normalizedURL)
	if err == nil {
		parsedURL.Scheme = strings.ToLower(parsedURL.Scheme)
		parsedURL.Host = strings.ToLower(parsedURL.Host)
		parsedURL.User = nil
		parsedURL.Path = strings.TrimRight(parsedURL.Path, "/")
		parsedURL.RawPath = ""
		parsedURL.RawQuery = ""
		parsedURL.ForceQuery = false
		parsedURL.Fragment = ""
		parsedURL.RawFragment = ""
		normalizedURL = parsedURL.String()
	}
	return normalizedURL + "\x00" + strings.TrimSpace(username)
}
