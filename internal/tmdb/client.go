// Package tmdb provides a bounded client for TMDB movie metadata and posters.
// Metadata requests use bearer authentication; image requests never do.
package tmdb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	jsonLimit          = 2 << 20
	imageLimit         = 5 << 20
	posterCacheBytes   = 32 << 20
	posterCacheEntries = 64
)

// Movie contains the metadata used by the browser.
type Movie struct {
	ID         int    `json:"id"`
	Title      string `json:"title"`
	Year       string `json:"year"`
	Overview   string `json:"overview"`
	PosterPath string `json:"posterPath"`
}

// Client retrieves movie metadata and public poster images.
type Client struct {
	token        string
	httpClient   *http.Client
	baseURL      string
	imageBaseURL string
	cacheMu      sync.Mutex
	posters      map[string]cachedPoster
	posterOrder  []string
	posterBytes  int
}

type cachedPoster struct {
	body []byte
	mime string
}

func (c *Client) cachedPoster(path string) ([]byte, string, bool) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	entry, ok := c.posters[path]
	if !ok {
		return nil, "", false
	}
	return bytes.Clone(entry.body), entry.mime, true
}

func (c *Client) cachePoster(path string, body []byte, mime string) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	if _, exists := c.posters[path]; exists {
		return
	}
	if len(body) > posterCacheBytes {
		return
	}
	if c.posters == nil {
		c.posters = make(map[string]cachedPoster)
	}
	for len(c.posters) >= posterCacheEntries || c.posterBytes+len(body) > posterCacheBytes {
		oldest := c.posterOrder[0]
		c.posterOrder = c.posterOrder[1:]
		c.posterBytes -= len(c.posters[oldest].body)
		delete(c.posters, oldest)
	}
	c.posters[path] = cachedPoster{body: bytes.Clone(body), mime: mime}
	c.posterOrder = append(c.posterOrder, path)
	c.posterBytes += len(body)
}

// New creates a client with fixed TMDB origins and a fifteen-second timeout.
func New(token string) *Client {
	return &Client{token: strings.TrimSpace(token), httpClient: &http.Client{Timeout: 15 * time.Second}, baseURL: "https://api.themoviedb.org/3", imageBaseURL: "https://image.tmdb.org/t/p/w342"}
}

// Configured reports whether a bearer token is available.
func (c *Client) Configured() bool { return c != nil && c.token != "" }

var errRequest = errors.New("tmdb request failed")

func (c *Client) get(ctx context.Context, address string, authenticated bool, limit int64) ([]byte, string, error) {
	if c == nil || c.httpClient == nil || (authenticated && !c.Configured()) {
		return nil, "", errRequest
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, "", errRequest
	}
	if authenticated {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	client := *c.httpClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", errRequest
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", errRequest
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || int64(len(body)) > limit {
		return nil, "", errRequest
	}
	return body, resp.Header.Get("Content-Type"), nil
}

type wireMovie struct {
	ID          int    `json:"id"`
	Title       string `json:"title"`
	ReleaseDate string `json:"release_date"`
	Overview    string `json:"overview"`
	PosterPath  string `json:"poster_path"`
}

func (w wireMovie) movie() Movie {
	year := ""
	if date, err := time.Parse("2006-01-02", w.ReleaseDate); err == nil {
		year = date.Format("2006")
	}
	poster := w.PosterPath
	if !ValidPosterPath(poster) {
		poster = ""
	}
	return Movie{ID: w.ID, Title: strings.TrimSpace(w.Title), Year: year, Overview: w.Overview, PosterPath: poster}
}

// Search searches English-language movie metadata, returning at most twenty valid results.
func (c *Client) Search(ctx context.Context, query, year string) ([]Movie, error) {
	if !c.Configured() {
		return nil, errRequest
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return []Movie{}, nil
	}
	values := url.Values{"query": {query}, "include_adult": {"false"}, "language": {"en-US"}}
	if year != "" {
		values.Set("year", year)
	}
	body, _, err := c.get(ctx, c.baseURL+"/search/movie?"+values.Encode(), true, jsonLimit)
	if err != nil {
		return nil, err
	}
	var response struct {
		Results []wireMovie `json:"results"`
	}
	if json.Unmarshal(body, &response) != nil {
		return nil, errRequest
	}
	results := make([]Movie, 0, 20)
	for _, item := range response.Results {
		m := item.movie()
		if m.ID > 0 && m.Title != "" {
			results = append(results, m)
		}
		if len(results) == 20 {
			break
		}
	}
	return results, nil
}

// Details retrieves a movie after selecting a search result.
func (c *Client) Details(ctx context.Context, id int) (Movie, error) {
	if !c.Configured() || id <= 0 {
		return Movie{}, errRequest
	}
	body, _, err := c.get(ctx, c.baseURL+"/movie/"+strconv.Itoa(id)+"?language=en-US", true, jsonLimit)
	if err != nil {
		return Movie{}, err
	}
	var item wireMovie
	if json.Unmarshal(body, &item) != nil {
		return Movie{}, errRequest
	}
	m := item.movie()
	if m.ID != id || m.Title == "" {
		return Movie{}, errRequest
	}
	return m, nil
}

var posterPattern = regexp.MustCompile(`^/[A-Za-z0-9_-][A-Za-z0-9._-]*\.(jpg|png|webp)$`)

// ValidPosterPath accepts a single safe image filename, never a URL or traversal.
func ValidPosterPath(path string) bool {
	return len(path) <= 255 && posterPattern.MatchString(path) && !strings.Contains(path, "..")
}

// Poster retrieves a validated JPEG, PNG, or WebP without authentication.
func (c *Client) Poster(ctx context.Context, path string) ([]byte, string, error) {
	if c == nil || !ValidPosterPath(path) {
		return nil, "", errRequest
	}
	if body, mime, ok := c.cachedPoster(path); ok {
		return body, mime, nil
	}
	body, contentType, err := c.get(ctx, c.imageBaseURL+path, false, imageLimit)
	if err != nil {
		return nil, "", err
	}
	mime := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	valid := mime == "image/jpeg" && bytes.HasPrefix(body, []byte{0xff, 0xd8, 0xff}) ||
		mime == "image/png" && bytes.HasPrefix(body, []byte("\x89PNG\r\n\x1a\n")) ||
		mime == "image/webp" && len(body) >= 12 && string(body[:4]) == "RIFF" && string(body[8:12]) == "WEBP"
	if !valid {
		return nil, "", errRequest
	}
	c.cachePoster(path, body, mime)
	return body, mime, nil
}

var yearPattern = regexp.MustCompile(`^(19|20)[0-9]{2}$`)
var releasePattern = regexp.MustCompile(`(?i)^(480p|576p|720p|1080[pi]|2160p|4320p|4k|8k|bluray|blu-ray|brrip|bdrip|dvdrip|webrip|web-dl|webdl|hdtv|remux|x264|x265|h264|h265|hevc|av1|aac|dts|proper|repack)$`)

// Guess conservatively extracts a title and optional release year from a filename.
// A leading year is treated as part of the title (for example, 1917).
func Guess(filename string) (query, year string) {
	name := filepath.Base(filename)
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".mkv", ".mp4", ".avi", ".mov", ".m4v", ".wmv", ".webm", ".ts":
		name = strings.TrimSuffix(name, filepath.Ext(name))
	}
	words := strings.Fields(strings.NewReplacer(".", " ", "_", " ").Replace(name))
	var title []string
	for _, word := range words {
		clean := strings.Trim(word, "()[]")
		if len(title) > 0 && yearPattern.MatchString(clean) {
			year = clean
			break
		}
		if releasePattern.MatchString(clean) {
			break
		}
		title = append(title, word)
	}
	return strings.Join(title, " "), year
}
