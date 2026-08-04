package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/16ur/arag/internal/app"
	"github.com/16ur/arag/internal/player"
	"github.com/16ur/arag/internal/streaming"
	"github.com/16ur/arag/internal/watched"
	"github.com/16ur/arag/internal/webdav"
	"github.com/charmbracelet/x/term"
)

const passwordEnvironmentVariable = "ARAG_PASSWORD"

var version string

type directoryReader interface {
	ReadDir(context.Context, *url.URL) ([]webdav.Entry, error)
}

type clientFactory func(webdav.Config) (directoryReader, error)

type playerFactory func(string, string, player.Kind) player.Player

type passwordReader func(uintptr) ([]byte, error)

type interfaceRunner func(context.Context, *app.Model, uintptr, io.Writer) error

type watchedHistoryFactory func() (app.WatchedHistory, error)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	err := run(
		ctx,
		os.Args[1:],
		os.Stdin.Fd(),
		os.Stdout,
		os.Stderr,
		os.Getenv,
		term.ReadPassword,
		func() (app.WatchedHistory, error) {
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
		runInterface,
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
	stdinFD uintptr,
	stdout io.Writer,
	stderr io.Writer,
	getenv func(string) string,
	readPassword passwordReader,
	newWatchedHistory watchedHistoryFactory,
	newClient clientFactory,
	newPlayer playerFactory,
	startInterface interfaceRunner,
) error {
	flags := flag.NewFlagSet("arag", flag.ContinueOnError)
	flags.SetOutput(stderr)

	baseURL := flags.String("url", "", "WebDAV root URL (skips the interactive connection screen)")
	username := flags.String("user", "", "WebDAV username")
	playerName := flags.String("player", "auto", "video player: auto or iina")
	timeout := flags.Duration("timeout", 30*time.Second, "maximum duration of a WebDAV request")
	showVersion := flags.Bool("version", false, "print version and exit")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: arag [-url URL] [-user USERNAME] [-player PLAYER] [-timeout DURATION] [-version]")
		fmt.Fprintln(stderr)
		fmt.Fprintln(stderr, "Launches an interactive WebDAV connection screen when no URL is provided.")
		fmt.Fprintln(stderr, "With -url, the password is entered without echo and is not stored.")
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
	selectedPlayer, err := player.ParseKind(*playerName)
	if err != nil {
		return fmt.Errorf("configure video player: %w", err)
	}
	var watchHistory app.WatchedHistory
	if newWatchedHistory != nil {
		var historyErr error
		watchHistory, historyErr = newWatchedHistory()
		if historyErr != nil {
			fmt.Fprintf(stderr, "Warning: watched history is disabled: %s\n", historyErr)
		}
	}
	if strings.TrimSpace(*baseURL) == "" {
		model := app.NewConnectionModel(
			ctx,
			newSessionFactory(*timeout, selectedPlayer, newClient, newPlayer),
			app.ConnectionDefaults{Username: *username},
			watchHistory,
		)
		if err := startInterface(ctx, model, stdinFD, stdout); err != nil {
			return fmt.Errorf("run terminal interface: %w", err)
		}
		return nil
	}

	password, err := getPassword(*username, stdinFD, stderr, getenv, readPassword)
	if err != nil {
		return err
	}

	client, err := newClient(webdav.Config{
		BaseURL:        *baseURL,
		Username:       *username,
		Password:       password,
		RequestTimeout: *timeout,
	})
	if err != nil {
		return fmt.Errorf("invalid WebDAV configuration: %w", err)
	}
	videoPlayer := newPlayer(*username, password, selectedPlayer)
	if videoPlayer == nil {
		return errors.New("configure video player: player is unavailable")
	}

	model := app.NewModel(ctx, client, videoPlayer, watchHistory, watchedScope(*baseURL, *username))
	if err := startInterface(ctx, model, stdinFD, stdout); err != nil {
		return fmt.Errorf("run terminal interface: %w", err)
	}
	return nil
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

func runInterface(
	ctx context.Context,
	model *app.Model,
	stdinFD uintptr,
	output io.Writer,
) error {
	input := os.NewFile(stdinFD, "stdin")
	program := tea.NewProgram(
		model,
		tea.WithContext(ctx),
		tea.WithInput(input),
		tea.WithOutput(output),
	)
	_, err := program.Run()
	return err
}

func newSessionFactory(
	requestTimeout time.Duration,
	selectedPlayer player.Kind,
	newClient clientFactory,
	newPlayer playerFactory,
) app.SessionFactory {
	return func(ctx context.Context, config app.ConnectionConfig) (app.Session, error) {
		client, err := newClient(webdav.Config{
			BaseURL:        config.BaseURL,
			Username:       config.Username,
			Password:       config.Password,
			RequestTimeout: requestTimeout,
		})
		if err != nil {
			return app.Session{}, fmt.Errorf("invalid WebDAV configuration: %w", err)
		}
		entries, err := client.ReadDir(ctx, nil)
		if err != nil {
			return app.Session{}, err
		}
		videoPlayer := newPlayer(config.Username, config.Password, selectedPlayer)
		if videoPlayer == nil {
			return app.Session{}, errors.New("configure video player: player is unavailable")
		}
		return app.Session{
			Client:       client,
			Player:       videoPlayer,
			Entries:      entries,
			WatchedScope: watchedScope(config.BaseURL, config.Username),
		}, nil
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

func getPassword(
	username string,
	stdinFD uintptr,
	stderr io.Writer,
	getenv func(string) string,
	readPassword passwordReader,
) (string, error) {
	if password := getenv(passwordEnvironmentVariable); password != "" {
		return password, nil
	}
	if username == "" {
		return "", nil
	}

	fmt.Fprint(stderr, "WebDAV password: ")
	password, err := readPassword(stdinFD)
	fmt.Fprintln(stderr)
	if err != nil {
		return "", fmt.Errorf("read password without echo: %w", err)
	}
	return string(password), nil
}
