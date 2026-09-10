package webdav

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestClientReadDir(t *testing.T) {
	t.Parallel()

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != "PROPFIND" {
			t.Errorf("method = %q, want PROPFIND", request.Method)
		}
		if depth := request.Header.Get("Depth"); depth != "1" {
			t.Errorf("Depth = %q, want 1", depth)
		}
		username, password, ok := request.BasicAuth()
		if !ok || username != "seiz" || password != "secret" {
			t.Error("request did not contain the expected Basic authentication")
		}

		writer.Header().Set("Content-Type", "application/xml")
		writer.WriteHeader(http.StatusMultiStatus)
		_, _ = fmt.Fprintf(writer, `<?xml version="1.0"?>
<d:multistatus xmlns:d="DAV:">
  <d:response>
    <d:href>/webdav/</d:href>
    <d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat>
  </d:response>
  <d:response>
    <d:href>/webdav/Films/</d:href>
    <d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype><d:getetag>folder-tag</d:getetag></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat>
  </d:response>
  <d:response>
    <d:href>%s/webdav/Mon%%20film.mkv</d:href>
    <d:propstat><d:prop><d:resourcetype/><d:getcontentlength>4096</d:getcontentlength><d:getlastmodified>Mon, 02 Jan 2006 15:04:05 GMT</d:getlastmodified><d:getetag>video-tag</d:getetag></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat>
    <d:propstat><d:prop><d:creationdate/></d:prop><d:status>HTTP/1.1 404 Not Found</d:status></d:propstat>
  </d:response>
</d:multistatus>`, server.URL)
	}))
	defer server.Close()

	client, err := NewClient(Config{
		BaseURL:  server.URL + "/webdav",
		Username: "seiz",
		Password: "secret",
	})
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}

	entries, err := client.ReadDir(context.Background(), nil)
	if err != nil {
		t.Fatalf("ReadDir() error = %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("len(entries) = %d, want 2", len(entries))
	}

	folder := entries[0]
	if folder.Name != "Films" || !folder.IsCollection || folder.ETag != "folder-tag" {
		t.Errorf("folder = %+v", folder)
	}
	if got := folder.URL.String(); got != server.URL+"/webdav/Films/" {
		t.Errorf("folder URL = %q", got)
	}

	video := entries[1]
	if video.Name != "Mon film.mkv" || video.IsCollection || video.Size != 4096 || video.ETag != "video-tag" {
		t.Errorf("video = %+v", video)
	}
	wantDate := time.Date(2006, time.January, 2, 15, 4, 5, 0, time.UTC)
	if !video.ModTime.Equal(wantDate) {
		t.Errorf("video ModTime = %v, want %v", video.ModTime, wantDate)
	}
}

func TestClientReadDirSupportsDefaultNamespaceAndCreationDate(t *testing.T) {
	t.Parallel()

	server := newWebDAVServer(t, http.StatusMultiStatus, `
<multistatus xmlns="DAV:">
  <response>
    <href>/root/video.mp4</href>
    <propstat>
      <prop>
        <resourcetype/>
        <creationdate>2025-06-01T10:30:00Z</creationdate>
      </prop>
      <status>HTTP/1.1 200 OK</status>
    </propstat>
  </response>
</multistatus>`)
	defer server.Close()

	client := mustClient(t, Config{BaseURL: server.URL + "/root/"})
	entries, err := client.ReadDir(context.Background(), nil)
	if err != nil {
		t.Fatalf("ReadDir() error = %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("len(entries) = %d, want 1", len(entries))
	}
	if entries[0].ModTime.Format(time.RFC3339) != "2025-06-01T10:30:00Z" {
		t.Errorf("ModTime = %v", entries[0].ModTime)
	}
}

func TestClientReadDirErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		statusCode int
		body       string
		want       error
	}{
		{name: "unauthorized", statusCode: http.StatusUnauthorized, want: ErrAuthentication},
		{name: "forbidden", statusCode: http.StatusForbidden, want: ErrAuthentication},
		{name: "not WebDAV", statusCode: http.StatusOK, want: ErrUnexpectedStatus},
		{name: "invalid XML", statusCode: http.StatusMultiStatus, body: `<multistatus>`, want: ErrInvalidResponse},
		{name: "not WebDAV XML", statusCode: http.StatusMultiStatus, body: `<multistatus/>`, want: ErrInvalidResponse},
		{name: "invalid size", statusCode: http.StatusMultiStatus, body: multiStatusWithSize("large"), want: ErrInvalidResponse},
	}

	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			server := newWebDAVServer(t, test.statusCode, test.body)
			defer server.Close()

			client := mustClient(t, Config{BaseURL: server.URL + "/webdav/"})
			_, err := client.ReadDir(context.Background(), nil)
			if !errors.Is(err, test.want) {
				t.Fatalf("ReadDir() error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestClientReadDirTimesOut(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		select {
		case <-time.After(200 * time.Millisecond):
			writer.WriteHeader(http.StatusMultiStatus)
		case <-request.Context().Done():
		}
	}))
	defer server.Close()

	client := mustClient(t, Config{
		BaseURL:        server.URL + "/webdav/",
		RequestTimeout: 10 * time.Millisecond,
	})
	_, err := client.ReadDir(context.Background(), nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ReadDir() error = %v, want context deadline exceeded", err)
	}
}

func TestClientRejectsAnotherOrigin(t *testing.T) {
	t.Parallel()

	client := mustClient(t, Config{BaseURL: "https://example.com/webdav/"})
	directory, err := url.Parse("https://attacker.example/webdav/")
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.ReadDir(context.Background(), directory)
	if err == nil || !strings.Contains(err.Error(), "configured WebDAV origin") {
		t.Fatalf("ReadDir() error = %v", err)
	}
}

func TestClientRejectsDirectoryOutsideRoot(t *testing.T) {
	t.Parallel()

	client := mustClient(t, Config{BaseURL: "https://example.com/webdav/"})
	directory, err := url.Parse("https://example.com/private/")
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.ReadDir(context.Background(), directory)
	if err == nil || !strings.Contains(err.Error(), "configured WebDAV root") {
		t.Fatalf("ReadDir() error = %v", err)
	}
}

func TestParseResponseAcceptsEquivalentPathEncodings(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		directoryPath string
		responsePath  string
		fileName      string
	}{
		{
			name:          "apostrophe",
			directoryPath: "/webdav/Marvel%27s.Show/",
			responsePath:  "/webdav/Marvel's.Show/",
			fileName:      "Marvel's.Show.E01.mkv",
		},
		{
			name:          "spaces",
			directoryPath: "/webdav/Game%20of%20Thrones/",
			responsePath:  "/webdav/Game of Thrones/",
			fileName:      "Episode 01.mkv",
		},
	}

	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			directoryURL, err := url.Parse("https://example.com" + test.directoryPath)
			if err != nil {
				t.Fatal(err)
			}
			response := fmt.Sprintf(`<multistatus xmlns="DAV:">
  <response>
    <href>%s</href>
    <propstat><prop><resourcetype><collection/></resourcetype></prop><status>HTTP/1.1 200 OK</status></propstat>
  </response>
  <response>
    <href>%s%s</href>
    <propstat><prop><resourcetype/></prop><status>HTTP/1.1 200 OK</status></propstat>
  </response>
</multistatus>`, test.responsePath, test.responsePath, test.fileName)

			entries, err := parseResponse(strings.NewReader(response), directoryURL)
			if err != nil {
				t.Fatalf("parseResponse() error = %v", err)
			}
			if len(entries) != 1 || entries[0].Name != test.fileName {
				t.Fatalf("entries = %+v, want file %q", entries, test.fileName)
			}
		})
	}
}

func TestWithinRootRejectsEscapedTraversal(t *testing.T) {
	t.Parallel()

	root, err := url.Parse("https://example.com/webdav/safe/")
	if err != nil {
		t.Fatal(err)
	}
	tests := []string{
		"https://example.com/webdav/safe/%2E%2E/private/",
		"https://example.com/webdav/safe%2F..%2Fprivate/file.mkv",
		"https://example.com/webdav/safely/file.mkv",
	}
	for _, rawURL := range tests {
		candidate, parseErr := url.Parse(rawURL)
		if parseErr != nil {
			t.Fatal(parseErr)
		}
		if withinRoot(root, candidate) {
			t.Errorf("withinRoot() accepted %q", rawURL)
		}
	}
}

func TestNewClientValidation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		config         Config
		wantInvalidURL bool
	}{
		{name: "missing scheme", config: Config{BaseURL: "example.com/webdav"}, wantInvalidURL: true},
		{name: "unsupported scheme", config: Config{BaseURL: "ftp://example.com/webdav"}, wantInvalidURL: true},
		{name: "missing host", config: Config{BaseURL: "https:///webdav"}, wantInvalidURL: true},
		{name: "credentials in URL", config: Config{BaseURL: "https://user:secret@example.com/webdav"}, wantInvalidURL: true},
		{name: "query", config: Config{BaseURL: "https://example.com/webdav?token=secret"}, wantInvalidURL: true},
		{name: "unparsable URL", config: Config{BaseURL: "https://user:se%zzcret@example.com/webdav"}, wantInvalidURL: true},
		{name: "negative timeout", config: Config{BaseURL: "https://example.com/webdav", RequestTimeout: -time.Second}},
	}

	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			_, err := NewClient(test.config)
			if err == nil {
				t.Fatal("NewClient() error = nil")
			}
			if got := errors.Is(err, ErrInvalidURL); got != test.wantInvalidURL {
				t.Fatalf("errors.Is(err, ErrInvalidURL) = %v, want %v (err = %v)", got, test.wantInvalidURL, err)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Fatalf("NewClient() error leaks credentials: %v", err)
			}
		})
	}
}

func TestBaseURLReturnsCopy(t *testing.T) {
	t.Parallel()

	client := mustClient(t, Config{BaseURL: "https://example.com/webdav"})
	first := client.BaseURL()
	first.Path = "/changed/"
	if got := client.BaseURL().String(); got != "https://example.com/webdav/" {
		t.Fatalf("BaseURL() = %q", got)
	}
}

func mustClient(t *testing.T, config Config) *Client {
	t.Helper()
	client, err := NewClient(config)
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}
	return client
}

func newWebDAVServer(t *testing.T, statusCode int, body string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/xml")
		writer.WriteHeader(statusCode)
		_, _ = writer.Write([]byte(body))
	}))
}

func multiStatusWithSize(size string) string {
	return `<multistatus xmlns="DAV:">
  <response>
    <href>/webdav/video.mkv</href>
    <propstat>
      <prop><resourcetype/><getcontentlength>` + size + `</getcontentlength></prop>
      <status>HTTP/1.1 200 OK</status>
    </propstat>
  </response>
</multistatus>`
}
