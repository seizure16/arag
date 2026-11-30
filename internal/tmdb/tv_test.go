package tmdb

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTVEndpoints(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token" {
			t.Error("missing authentication")
		}
		switch r.URL.Path {
		case "/search/tv":
			if r.URL.Query().Get("first_air_date_year") != "2020" {
				t.Error("missing first air year")
			}
			w.Write([]byte(`{"results":[{"id":42,"name":"Example","first_air_date":"2020-03-01"}]}`))
		case "/tv/42":
			w.Write([]byte(`{"id":42,"name":"Example","first_air_date":"2020-03-01","episode_run_time":[50]}`))
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
		}
	}))
	defer server.Close()
	client := New("token")
	client.baseURL = server.URL
	results, err := client.SearchTV(context.Background(), "Example", "2020")
	if err != nil || len(results) != 1 || results[0].Title != "Example" || results[0].Year != "2020" {
		t.Fatalf("%+v %v", results, err)
	}
	movie, err := client.TVDetails(context.Background(), 42)
	if err != nil || movie.Runtime != 50 || movie.Title != "Example" {
		t.Fatalf("%+v %v", movie, err)
	}
}
