// Package webui serves Arag's embedded interface on a protected loopback server.
package webui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/16ur/arag/internal/library"
	"github.com/16ur/arag/internal/webdav"
)

//go:embed assets/*
var assets embed.FS

// Server owns a loopback listener and the application browsing session.
type Server struct {
	listener net.Listener
	http     *http.Server
	browser  *library.Browser
	token    string
}

// New binds an ephemeral IPv4 loopback port without accepting requests yet.
func New(browser *library.Browser) (*Server, error) {
	return NewOnPort(browser, 0)
}

// NewOnPort binds an IPv4 loopback port; zero selects an available port.
func NewOnPort(browser *library.Browser, port int) (*Server, error) {
	if port < 0 || port > 65535 {
		return nil, errors.New("port must be between 0 and 65535")
	}
	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	var token [32]byte
	rand.Read(token[:])
	s := &Server{listener: listener, browser: browser, token: hex.EncodeToString(token[:])}
	files, err := fs.Sub(assets, "assets")
	if err != nil {
		listener.Close()
		return nil, err
	}
	static := http.FileServer(http.FS(files))
	s.http = &http.Server{Handler: s.protect(static), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	return s, nil
}

// URL returns the local browser address, containing no credentials or tokens.
func (s *Server) URL() string { return "http://" + s.listener.Addr().String() }

// Serve runs until ctx is canceled and then closes active streams and requests.
func (s *Server) Serve(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = s.http.Close()
		case <-done:
		}
	}()
	err := s.http.Serve(s.listener)
	close(done)
	s.browser.Close()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Close releases the listener and active browser session.
func (s *Server) Close() error {
	err := s.http.Close()
	_ = s.listener.Close()
	s.browser.Close()
	return err
}

func (s *Server) protect(static http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		ip := net.ParseIP(host)
		if err != nil || ip == nil || !ip.IsLoopback() || r.Host != s.listener.Addr().String() {
			fail(w, http.StatusForbidden, "Local access only.")
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != s.URL() {
			fail(w, http.StatusForbidden, "Invalid request origin.")
			return
		}
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
			fail(w, http.StatusForbidden, "Invalid request source.")
			return
		}
		if len(r.URL.Path) >= 5 && r.URL.Path[:5] == "/api/" {
			s.api(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			fail(w, http.StatusMethodNotAllowed, "Method not allowed.")
			return
		}
		switch r.URL.Path {
		case "/", "/index.html", "/style.css", "/app.js", "/tmdb-logo.svg":
			static.ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

type action struct {
	ID      string `json:"id"`
	Watched bool   `json:"watched"`
	Query   string `json:"query"`
	Year    string `json:"year"`
	TMDBID  int    `json:"tmdbId"`
	Season  *int   `json:"season"`
}

func (s *Server) api(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/poster" {
		if r.Method != http.MethodGet {
			fail(w, 405, "Method not allowed.")
			return
		}
		data, contentType, err := s.browser.Poster(r.Context(), r.URL.Query().Get("path"))
		if err != nil {
			fail(w, 400, publicError(err))
			return
		}
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write(data)
		return
	}
	if r.URL.Path == "/api/tv-shows" {
		if r.Method != http.MethodGet {
			fail(w, 405, "Method not allowed.")
			return
		}
		catalog, err := s.browser.TVShows()
		if err != nil {
			fail(w, 400, publicError(err))
			return
		}
		respond(w, catalog)
		return
	}
	if r.URL.Path == "/api/movies" {
		if r.Method != http.MethodGet {
			fail(w, 405, "Method not allowed.")
			return
		}
		catalog, err := s.browser.Movies()
		if err != nil {
			fail(w, 400, publicError(err))
			return
		}
		respond(w, catalog)
		return
	}
	if r.URL.Path == "/api/session" {
		if r.Method != http.MethodGet {
			fail(w, 405, "Method not allowed.")
			return
		}
		listing, connected := s.browser.Snapshot()
		respond(w, map[string]any{"connected": connected, "csrf": s.token, "directory": listing, "tmdbConfigured": s.browser.MetadataConfigured()})
		return
	}
	if r.Method != http.MethodPost {
		fail(w, 405, "Method not allowed.")
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Arag-CSRF")), []byte(s.token)) != 1 {
		fail(w, 403, "Invalid session token. Reload the page.")
		return
	}
	if r.Header.Get("Content-Type") != "application/json" {
		fail(w, 415, "JSON content is required.")
		return
	}
	var result any
	var err error
	if r.URL.Path == "/api/connect" {
		var config library.Config
		if !decode(w, r, &config) {
			return
		}
		result, err = s.browser.Connect(r.Context(), config)
	} else {
		var input action
		if !decode(w, r, &input) {
			return
		}
		switch r.URL.Path {
		case "/api/tv-shows/scan":
			result, err = s.browser.ScanTVShows()
		case "/api/tv-shows/sync":
			result, err = s.browser.SyncTVShows()
		case "/api/tv-shows/sync-stop":
			result, err = s.browser.StopTVSync()
		case "/api/tv-shows/play":
			err = s.browser.PlayEpisode(input.ID)
			result = map[string]bool{"ok": true}
		case "/api/tv-shows/watched":
			result, err = s.browser.SetEpisodeWatched(input.ID, input.Watched)
		case "/api/tv-shows/season-watched":
			if input.Season == nil {
				fail(w, 400, "A season number is required.")
				return
			}
			result, err = s.browser.SetSeasonWatched(input.ID, *input.Season, input.Watched)
		case "/api/tv-shows/search":
			result, err = s.browser.SearchTVShows(r.Context(), input.ID, input.Query, input.Year)
		case "/api/tv-shows/identify":
			result, err = s.browser.IdentifyTVShow(r.Context(), input.ID, input.TMDBID)
		case "/api/tv-shows/unidentify":
			result, err = s.browser.UnidentifyTVShow(input.ID)
		case "/api/movies/identify-missing":
			result, err = s.browser.StartIdentification()
		case "/api/movies/metadata/refresh":
			result, err = s.browser.RefreshMovieMetadata()
		case "/api/movies/sync":
			result, err = s.browser.SyncMovies()
		case "/api/movies/sync-stop":
			result, err = s.browser.StopSync()
		case "/api/movies/identify-stop":
			result, err = s.browser.StopIdentification()
		case "/api/movies/search":
			result, err = s.browser.SearchMovies(r.Context(), input.ID, input.Query, input.Year)
		case "/api/movies/identify":
			result, err = s.browser.IdentifyMovie(r.Context(), input.ID, input.TMDBID)
		case "/api/movies/unidentify":
			result, err = s.browser.UnidentifyMovie(input.ID)
		case "/api/movies/scan":
			result, err = s.browser.ScanMovies()
		case "/api/movies/play":
			err = s.browser.PlayMovie(input.ID)
			result = map[string]bool{"ok": true}
		case "/api/movies/watched":
			result, err = s.browser.SetMovieWatched(input.ID, input.Watched)
		case "/api/browse":
			result, err = s.browser.Browse(r.Context(), input.ID)
		case "/api/play":
			err = s.browser.Play(input.ID)
			result = map[string]bool{"ok": true}
		case "/api/watched":
			result, err = s.browser.SetWatched(input.ID, input.Watched)
		case "/api/disconnect":
			s.browser.Close()
			result = map[string]bool{"ok": true}
		default:
			fail(w, 404, "Unknown action.")
			return
		}
	}
	if err != nil {
		fail(w, 400, publicError(err))
		return
	}
	respond(w, result)
}

func decode(w http.ResponseWriter, r *http.Request, target any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		fail(w, 400, "Invalid request body.")
		return false
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		fail(w, 400, "Invalid request body.")
		return false
	}
	return true
}
func respond(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}
func fail(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
func publicError(err error) string {
	for _, safe := range []error{library.ErrMetadataUnavailable, library.ErrMetadataInvalid, library.ErrMetadataScan, library.ErrMetadataStale, library.ErrMetadataSave} {
		if errors.Is(err, safe) {
			return safe.Error()
		}
	}
	switch {
	case errors.Is(err, webdav.ErrAuthentication):
		return "The server rejected the credentials. Check your username and password."
	case errors.Is(err, webdav.ErrInvalidURL):
		return "Enter a valid HTTP or HTTPS WebDAV URL without embedded credentials, queries or fragments."
	case errors.Is(err, webdav.ErrInvalidResponse), errors.Is(err, webdav.ErrUnexpectedStatus):
		return "The server did not return a valid WebDAV response. Check the server URL."
	case errors.Is(err, context.DeadlineExceeded):
		return "The server took too long to respond. Try again."
	}
	// Only known application messages are safe; upstream errors may include URLs.
	switch err.Error() {
	case "Enter a valid Seedhost username.", "Select a valid server preset.", "Connection service is unavailable.", "Connect to a WebDAV server first.", "Folder is unavailable. Refresh and try again.", "Only MKV and MP4 videos can be opened.", "Could not open IINA. Check that IINA is installed and try again.", "Watched history is unavailable for this item.", "Could not save watched status.", "Item is no longer available in this folder.":
		return err.Error()
	default:
		return "The operation failed. Check your connection and try again."
	}
}
