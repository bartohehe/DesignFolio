package httpapi_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	httpapi "designfolio/internal/http"
	"designfolio/internal/media"
	"designfolio/internal/store"
)

// newStaticServer stawia router z udawanym, zbudowanym frontendem.
// fstest.MapFS to system plików w pamięci — implementuje fs.FS tak samo
// jak embed.FS, więc handler nie widzi różnicy.
func newStaticServer(t *testing.T) *httptest.Server {
	t.Helper()

	dir := t.TempDir()
	st, err := store.Open(t.Context(), filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("otwarcie bazy: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	dist := fstest.MapFS{
		"index.html":             {Data: []byte("<!doctype html><title>DesignFolio</title>")},
		"assets/index-abc123.js": {Data: []byte("console.log(1)")},
		"favicon.svg":            {Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)},
		"manifest.webmanifest":   {Data: []byte(`{"name":"DesignFolio"}`)},
	}

	srv := httptest.NewServer(httpapi.NewRouter(httpapi.Options{
		Version: "test",
		Store:   st,
		Media:   media.NewStorage(filepath.Join(dir, "files"), 1<<20),
		Static:  dist,
	}))
	t.Cleanup(srv.Close)
	return srv
}

func get(t *testing.T, srv *httptest.Server, path string) (*http.Response, string) {
	t.Helper()
	res, err := srv.Client().Get(srv.URL + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res, string(body)
}

func TestStaticCaching(t *testing.T) {
	srv := newStaticServer(t)

	tests := []struct {
		path       string
		wantCache  string
		wantInBody string
	}{
		// index.html nie może być zapamiętany: po wdrożeniu stara wersja
		// wskazywałaby na skasowane pliki assets — biała strona. Ten przypadek
		// był kiedyś zepsuty dla bezpośredniego wejścia na "/".
		{"/", "no-cache", "DesignFolio"},
		{"/index.html", "no-cache", "DesignFolio"},
		// Trasa Reacta → powłoka aplikacji, też bez cache.
		{"/rzecz/cokolwiek", "no-cache", "DesignFolio"},
		// Zahaszowane pliki: ta sama nazwa = ta sama treść, cache na zawsze.
		{"/assets/index-abc123.js", "public, max-age=31536000, immutable", "console.log"},
		// Ikony i manifest mają stałe nazwy, więc muszą być rewalidowane.
		{"/favicon.svg", "no-cache", "<svg"},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			res, body := get(t, srv, tt.path)
			if res.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, oczekiwano 200", res.StatusCode)
			}
			if got := res.Header.Get("Cache-Control"); got != tt.wantCache {
				t.Errorf("Cache-Control = %q, oczekiwano %q", got, tt.wantCache)
			}
			if !strings.Contains(body, tt.wantInBody) {
				t.Errorf("treść %q nie zawiera %q", body, tt.wantInBody)
			}
		})
	}
}

func TestStaticContentTypes(t *testing.T) {
	srv := newStaticServer(t)

	tests := map[string]string{
		"/manifest.webmanifest": "application/manifest+json",
		"/favicon.svg":          "image/svg+xml",
		"/":                     "text/html",
	}
	for path, want := range tests {
		res, _ := get(t, srv, path)
		if got := res.Header.Get("Content-Type"); !strings.HasPrefix(got, want) {
			t.Errorf("%s: Content-Type = %q, oczekiwano %q", path, got, want)
		}
	}
}

func TestStaticDoesNotShadowAPI(t *testing.T) {
	srv := newStaticServer(t)

	// Nieznana ścieżka pod /api ma dostać błąd JSON, a nie powłokę frontendu.
	res, body := get(t, srv, "/api/nie-ma-takiego")
	if res.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, oczekiwano 404", res.StatusCode)
	}
	if !strings.Contains(body, `"not_found"`) {
		t.Errorf("ciało %q nie jest błędem API", body)
	}
}
