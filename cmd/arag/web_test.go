package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/16ur/arag/internal/app"
	"github.com/16ur/arag/internal/player"
	"github.com/16ur/arag/internal/webdav"
)

func TestWebModeEndToEnd(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok || user != "alice" || password != "private" {
			w.WriteHeader(401)
			return
		}
		if r.Method != "PROPFIND" || r.Header.Get("Depth") != "1" {
			t.Error("expected depth-one WebDAV request")
			w.WriteHeader(405)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(207)
		fmt.Fprint(w, `<d:multistatus xmlns:d="DAV:"><d:response><d:href>/dav/movie.mp4</d:href><d:propstat><d:prop><d:displayname>Movie.mp4</d:displayname><d:getcontentlength>12345</d:getcontentlength><d:resourcetype/></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`)
	}))
	defer upstream.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reader, writer := io.Pipe()
	defer reader.Close()
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"-web", "-no-browser"}, 0, writer, io.Discard, func(key string) string {
			if key == "ARAG_TMDB_TOKEN" {
				return "private-metadata-token"
			}
			return ""
		}, nil, nil, func(c webdav.Config) (directoryReader, error) { return webdav.NewClient(c) }, func(string, string, player.Kind) player.Player { return player.Unavailable{} }, func(context.Context, *app.Model, uintptr, io.Writer) error {
			t.Error("TUI started in web mode")
			return nil
		})
		writer.Close()
	}()
	address := make(chan string, 1)
	go func() {
		buffer := make([]byte, 1024)
		n, _ := reader.Read(buffer)
		fields := strings.Fields(string(buffer[:n]))
		if len(fields) > 4 {
			address <- fields[4]
		} else {
			address <- ""
		}
	}()
	var base string
	select {
	case base = <-address:
	case <-time.After(5 * time.Second):
		t.Fatal("web startup timed out")
	}
	if !strings.HasPrefix(base, "http://127.0.0.1:") {
		t.Fatalf("invalid local address %q", base)
	}
	response, err := http.Get(base + "/api/session")
	if err != nil {
		t.Fatal(err)
	}
	var state struct {
		CSRF           string
		TMDBConfigured bool
	}
	err = json.NewDecoder(response.Body).Decode(&state)
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if !state.TMDBConfigured {
		t.Fatal("TMDB environment configuration was not forwarded")
	}
	call := func(path string, body any) map[string]any {
		t.Helper()
		data, _ := json.Marshal(body)
		r, _ := http.NewRequest("POST", base+"/api/"+path, bytes.NewReader(data))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Arag-CSRF", state.CSRF)
		r.Header.Set("Origin", base)
		response, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		var result map[string]any
		if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != 200 {
			t.Fatalf("%s failed: %+v", path, result)
		}
		return result
	}
	listing := call("connect", map[string]string{"preset": "custom", "url": upstream.URL + "/dav/", "username": "alice", "password": "private"})
	entries := listing["entries"].([]any)
	if len(entries) != 1 {
		t.Fatalf("entries: %+v", entries)
	}
	item := entries[0].(map[string]any)
	if item["name"] != "movie.mp4" || item["video"] != true {
		t.Fatalf("item: %+v", item)
	}
	call("browse", map[string]string{"id": ""})
	call("disconnect", map[string]string{})
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("web shutdown timed out")
	}
}
