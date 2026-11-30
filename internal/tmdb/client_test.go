package tmdb

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	c := New("secret")
	c.baseURL, c.imageBaseURL = server.URL, server.URL
	return c
}

func TestMetadata(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			t.Error("missing bearer")
		}
		if r.URL.Query().Get("language") != "en-US" {
			t.Error("missing language")
		}
		switch r.URL.Path {
		case "/search/movie":
			if r.URL.Query().Get("query") != "A & B" || r.URL.Query().Get("year") != "2000" || r.URL.Query().Get("include_adult") != "false" {
				t.Error("incorrect search")
			}
			fmt.Fprint(w, `{"results":[{"id":0,"title":"bad"},{"id":2,"title":" "},{"id":3,"title":"Title","release_date":"2000-02-01","poster_path":"/x.jpg"}]}`)
		case "/movie/3":
			fmt.Fprint(w, `{"id":3,"title":"Title","release_date":"bad","poster_path":"/../x.jpg"}`)
		default:
			t.Error("unexpected path")
		}
	})
	movies, err := c.Search(context.Background(), "A & B", "2000")
	if err != nil || len(movies) != 1 || movies[0].Year != "2000" || movies[0].PosterPath != "/x.jpg" {
		t.Fatalf("%+v %v", movies, err)
	}
	movie, err := c.Details(context.Background(), 3)
	if err != nil || movie.Year != "" || movie.PosterPath != "" {
		t.Fatalf("%+v %v", movie, err)
	}
	if _, err = c.Details(context.Background(), 0); err == nil {
		t.Fatal("invalid ID")
	}
}

func TestPoster(t *testing.T) {
	for _, tc := range []struct {
		mime, body string
		ok         bool
	}{
		{"image/jpeg", "\xff\xd8\xffdata", true},
		{"image/png; charset=binary", "\x89PNG\r\n\x1a\ndata", true},
		{"image/webp", "RIFFxxxxWEBPdata", true},
		{"image/svg+xml", "<svg/>", false},
		{"image/jpeg", "<html>secret</html>", false},
		{"text/plain", "\xff\xd8\xff", false},
	} {
		t.Run(tc.mime+tc.body[:1], func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "" {
					t.Error("token leaked")
				}
				w.Header().Set("Content-Type", tc.mime)
				fmt.Fprint(w, tc.body)
			})
			_, _, err := c.Poster(context.Background(), "/x.jpg")
			if (err == nil) != tc.ok {
				t.Fatalf("error %v", err)
			}
		})
	}
}

func TestFailuresAndBounds(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"upstream", 401, "secret upstream"}, {"redirect", 302, ""}, {"invalid", 200, "secret invalid json"},
		{"large", 200, strings.Repeat(" ", jsonLimit+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Location", "/unexpected")
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			})
			_, err := c.Search(context.Background(), "x", "")
			if err == nil || strings.Contains(err.Error(), "secret") {
				t.Fatalf("unsafe error %v", err)
			}
		})
	}
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		fmt.Fprint(w, strings.Repeat("x", imageLimit+1))
	})
	if _, _, err := c.Poster(context.Background(), "/x.jpg"); err == nil {
		t.Fatal("oversize image")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Details(ctx, 1); err == nil {
		t.Fatal("cancellation")
	}
	if New(" ").Configured() || !New("token").Configured() || New("x").httpClient.Timeout != 15*time.Second {
		t.Fatal("configuration")
	}
	if _, err := New("").Search(context.Background(), "x", ""); err == nil {
		t.Fatal("missing token")
	}
}

func TestSearchLimit(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"results":[`)
		for i := 1; i <= 30; i++ {
			if i > 1 {
				fmt.Fprint(w, ",")
			}
			fmt.Fprintf(w, `{"id":%d,"title":"Movie"}`, i)
		}
		fmt.Fprint(w, ` ]}`)
	})
	movies, err := c.Search(context.Background(), "movie", "")
	if err != nil || len(movies) != 20 {
		t.Fatalf("%d %v", len(movies), err)
	}
}

func TestValidPosterPath(t *testing.T) {
	for _, path := range []string{"/a.jpg", "/A_1-z.png", "/a.b.webp"} {
		if !ValidPosterPath(path) {
			t.Errorf("rejected %q", path)
		}
	}
	for _, path := range []string{"", "x.jpg", "//x.jpg", "/a/x.jpg", "/../x.jpg", "/a..jpg", "/%2e.jpg", "/x.svg", "https://host/x.jpg", "/x.jpg?q=x", "/x\\a.jpg", "/.jpg", "/x.JPG"} {
		if ValidPosterPath(path) {
			t.Errorf("accepted %q", path)
		}
	}
}

func TestGuess(t *testing.T) {
	for _, tc := range []struct{ filename, title, year string }{
		{"The.Movie.2020.1080p.BluRay.mkv", "The Movie", "2020"},
		{"2001.A.Space.Odyssey.1968.1080p.mkv", "2001 A Space Odyssey", "1968"},
		{"2001.A.Space.Odyssey.mkv", "2001 A Space Odyssey", ""},
		{"1917.1080p.mkv", "1917", ""},
		{"Movie_Name_WEB-DL_x265.mp4", "Movie Name", ""},
		{"Movie (1999) bluray.mkv", "Movie", "1999"},
		{"/folder/Some.Title.mkv", "Some Title", ""},
		{"", "", ""},
	} {
		q, y := Guess(tc.filename)
		if q != tc.title || y != tc.year {
			t.Errorf("%q = %q %q", tc.filename, q, y)
		}
	}
}

func TestPosterCache(t *testing.T) {
	var requests atomic.Int64
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Authorization") != "" {
			t.Error("unexpected authentication")
		}
		w.Header().Set("Content-Type", "image/jpeg")
		fmt.Fprint(w, "\xff\xd8\xffdata")
	})
	c.token = ""
	first, _, err := c.Poster(context.Background(), "/first.jpg")
	if err != nil {
		t.Fatal(err)
	}
	first[0] = 0
	second, mime, err := c.Poster(context.Background(), "/first.jpg")
	if err != nil || second[0] != 0xff || mime != "image/jpeg" || requests.Load() != 1 {
		t.Fatal("cache miss or aliased response")
	}
	second[0] = 0
	for i := 0; i < posterCacheEntries; i++ {
		if _, _, err := c.Poster(context.Background(), fmt.Sprintf("/image%d.jpg", i)); err != nil {
			t.Fatal(err)
		}
	}
	if len(c.posters) != posterCacheEntries {
		t.Fatal("entry limit")
	}
	if _, ok := c.posters["/first.jpg"]; ok {
		t.Fatal("FIFO entry not evicted")
	}
	before := requests.Load()
	if _, _, err := c.Poster(context.Background(), "/first.jpg"); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != before+1 {
		t.Fatal("evicted poster not fetched")
	}
}

func TestPosterCacheByteLimit(t *testing.T) {
	c := New("")
	body := make([]byte, imageLimit)
	for i := 0; i < 10; i++ {
		c.cachePoster(fmt.Sprintf("/%d.jpg", i), body, "image/jpeg")
	}
	if c.posterBytes > posterCacheBytes || len(c.posters) != 6 || c.posterBytes != 6*imageLimit {
		t.Fatal("incorrect byte accounting")
	}
	if _, ok := c.posters["/3.jpg"]; ok {
		t.Fatal("old poster retained")
	}
	if _, ok := c.posters["/4.jpg"]; !ok {
		t.Fatal("incorrect FIFO eviction")
	}
}

func TestPosterCacheConcurrent(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		fmt.Fprint(w, "\x89PNG\r\n\x1a\ndata")
	})
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				body, _, err := c.Poster(context.Background(), fmt.Sprintf("/image%d.png", (i+j)%70))
				if err != nil {
					t.Error(err)
					return
				}
				body[0] = 0
			}
		}(i)
	}
	wg.Wait()
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	total := 0
	for _, entry := range c.posters {
		total += len(entry.body)
		if entry.body[0] != 0x89 {
			t.Error("cache alias")
		}
	}
	if len(c.posters) > posterCacheEntries || total != c.posterBytes || total > posterCacheBytes || len(c.posterOrder) != len(c.posters) {
		t.Fatal("cache bounds or accounting")
	}
}
