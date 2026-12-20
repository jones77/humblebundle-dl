package hbdl

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// refreshIndexHTML is a synthetic library index. It holds two
// bundleItems flight rows in the page-escaped self.__next_f shape that
// ParseIndex reads. The rows use the suite's synthetic uuids. The
// \u0026 escape and the ":" exercise the unescape and the
// folder-continuity sanitize.
const refreshIndexHTML = `self.__next_f.push([1,"x\":\"bundleItems\":[{\"id\":\"` + keyA + `\",\"title\":\"Fighters \u0026 Arcade\",\"subTitle\":\"$undefined\"}]"]) ` +
	`self.__next_f.push([1,"x\":\"bundleItems\":[{\"id\":\"` + keyB + `\",\"title\":\"Capcom Cup: Fighters\",\"subTitle\":\"$undefined\"}]"])`

// refreshDetailA is bundle A's detail page, in the Task 4 entitlements
// shape. It holds one keys-only tier (no downloads, so the parse skips
// it) and two real products.
const refreshDetailA = `self.__next_f.push([1,"x\":{\"entitlements\":{\"downloads\":[` +
	`{\"type\":\"download_key\",\"id\":\"capcom\",\"title\":\"Keys Only\"},` +
	`{\"type\":\"download_drm_free\",\"id\":\"booka\",\"title\":\"Alpha Book\",\"downloads\":[{\"key\":\"ebook\",\"downloadStruct\":[{\"name\":\"EPUB\",\"url\":{\"web\":\"book.epub\"},\"fileSize\":9010728}]}]},` +
	`{\"type\":\"download_drm_free\",\"id\":\"bookb\",\"title\":\"Beta Book\",\"downloads\":[{\"key\":\"ebook\",\"downloadStruct\":[{\"name\":\"PDF\",\"url\":{\"web\":\"book.pdf\"},\"fileSize\":12362287}]}]}` +
	`]},\"createdAt\":\"2026-12-19T00:00:00Z\"}"])`

// refreshDetailB is bundle B's detail page. It holds one real product.
const refreshDetailB = `self.__next_f.push([1,"x\":{\"entitlements\":{\"downloads\":[` +
	`{\"type\":\"download_drm_free\",\"id\":\"gguide\",\"title\":\"Gamma Guide\",\"downloads\":[{\"key\":\"ebook\",\"downloadStruct\":[{\"name\":\"PDF\",\"url\":{\"web\":\"gamma.pdf\"},\"fileSize\":555}]}]}` +
	`]},\"createdAt\":\"2026-12-19T00:00:00Z\"}"])`

// newRefreshServer serves the index page and both detail pages. It
// records every request path. The mutex keeps the record race-free:
// handlers run in server goroutines, the test reads the record after
// Run returns.
func newRefreshServer(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/home/library":
			fmt.Fprint(w, refreshIndexHTML)
		case "/home/library/" + keyA:
			fmt.Fprint(w, refreshDetailA)
		case "/home/library/" + keyB:
			fmt.Fprint(w, refreshDetailB)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), paths...)
	}
}

// pointLibraryAt points LibraryURL at srv for one test and restores
// the live URL afterwards. Tests in this package run sequentially, so
// the package var is safe while one test holds it.
func pointLibraryAt(t *testing.T, srv *httptest.Server) {
	t.Helper()
	orig := LibraryURL
	t.Cleanup(func() { LibraryURL = orig })
	LibraryURL = srv.URL + "/home/library"
}

func TestRefreshWritesManifest(t *testing.T) {
	srv, requests := newRefreshServer(t)
	pointLibraryAt(t, srv)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("HB_COOKIE", "")

	manifestPath := filepath.Join(t.TempDir(), "manifest.json")
	var out strings.Builder
	code := Run([]string{"--refresh", "--cookie", goodCookie, "--manifest", manifestPath}, &out)
	if code != 0 {
		t.Fatalf("Run(--refresh) = %d, want 0; output:\n%s", code, out.String())
	}
	// Exact match pins two things: nothing else may print, and the
	// cookie cannot leak into the success line.
	if got, want := out.String(), "refreshed 2 bundles -> "+manifestPath+"\n"; got != want {
		t.Errorf("Run(--refresh) output = %q, want %q", got, want)
	}

	// Serial contract (Humble ToS): the index once, then each detail
	// once, in index order, and nothing else.
	if got, want := requests(), []string{
		"/home/library", "/home/library/" + keyA, "/home/library/" + keyB,
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("request order = %v, want %v", got, want)
	}

	m, err := LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadManifest(%q) error: %v", manifestPath, err)
	}
	wantManifest := Manifest{Version: ManifestVersion, Bundles: []Bundle{
		{
			Name: "Fighters & Arcade",
			Key:  keyA,
			Products: []Product{
				{Name: "Alpha Book", Item: 1, Files: []File{{Name: "book.epub", Fmt: "EPUB", SizeBytes: 9010728}}},
				{Name: "Beta Book", Item: 2, Files: []File{{Name: "book.pdf", Fmt: "PDF", SizeBytes: 12362287}}},
			},
		},
		{
			Name: "Capcom Cup_ Fighters",
			Key:  keyB,
			Products: []Product{
				{Name: "Gamma Guide", Item: 1, Files: []File{{Name: "gamma.pdf", Fmt: "PDF", SizeBytes: 555}}},
			},
		},
	}}
	if !reflect.DeepEqual(m, wantManifest) {
		t.Errorf("loaded manifest mismatch:\n got %+v\nwant %+v", m, wantManifest)
	}
}

func TestRefreshEmptyLibraryExits2(t *testing.T) {
	// A logged-out index page carries no bundleItems row. That is a
	// login wall, not an empty library, so the exact Python copy
	// points at the cookie. Ports test_refresh_empty_library_exits_2.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html>Sign in</html>")
	}))
	t.Cleanup(srv.Close)
	pointLibraryAt(t, srv)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("HB_COOKIE", "")

	manifestPath := filepath.Join(t.TempDir(), "manifest.json")
	var out strings.Builder
	code := Run([]string{"--refresh", "--cookie", goodCookie, "--manifest", manifestPath}, &out)
	if code != 2 {
		t.Fatalf("Run(--refresh) on a login wall = %d, want 2", code)
	}
	if got, want := out.String(), "error: library fetch returned no bundles (cookie expired?)\n"; got != want {
		t.Errorf("Run(--refresh) output = %q, want exact copy %q", got, want)
	}
	// The abort happens before the save. A login wall must not clobber
	// a good cache with an empty manifest.
	if _, err := os.Stat(manifestPath); !os.IsNotExist(err) {
		t.Errorf("manifest was written on empty library (stat err = %v), want no file", err)
	}
}

func TestRefreshDetailErrorExits2(t *testing.T) {
	// Ruling pin: a detail-page failure aborts the serial loop before
	// the save. A partial refresh must not clobber a good cache.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/home/library":
			fmt.Fprint(w, refreshIndexHTML)
		case "/home/library/" + keyA:
			fmt.Fprint(w, refreshDetailA)
		default:
			http.Error(w, "boom", http.StatusInternalServerError)
		}
	}))
	t.Cleanup(srv.Close)
	pointLibraryAt(t, srv)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("HB_COOKIE", "")

	// A good cache exists from an earlier refresh. The failed run must
	// leave the file bytes untouched.
	manifestPath := filepath.Join(t.TempDir(), "manifest.json")
	old := Manifest{Version: ManifestVersion, Bundles: []Bundle{
		{Name: "Math for Programmers", Key: keyA, Products: []Product{
			{Name: "Go in Action", Item: 1, Files: []File{
				{Name: "goinaction.pdf", Fmt: "PDF", SizeBytes: 9010728},
			}},
		}},
	}}
	if err := SaveManifest(manifestPath, old); err != nil {
		t.Fatalf("SaveManifest(%q) error: %v", manifestPath, err)
	}
	before, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}

	var out strings.Builder
	code := Run([]string{"--refresh", "--cookie", goodCookie, "--manifest", manifestPath}, &out)
	if code != 2 {
		t.Fatalf("Run(--refresh) with a failing detail page = %d, want 2; output:\n%s",
			code, out.String())
	}
	// The abort must name the failed page. GetPage errors carry the
	// URL and status only, so the line cannot leak the cookie.
	got := out.String()
	if !strings.Contains(got, "error:") || !strings.Contains(got, keyB) {
		t.Errorf("output %q does not report the failed detail fetch", got)
	}
	after, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Errorf("failed refresh rewrote the cache:\nbefore %s\n after %s", before, after)
	}
}

func TestRunFlagParseErrorExits2(t *testing.T) {
	// Ruling G: a parse failure is a setup error. Run reports it
	// through the caller's writer and never through os.Stdout or
	// os.Stderr directly.
	t.Setenv("HOME", t.TempDir())
	var out strings.Builder
	code := Run([]string{"--bogus"}, &out)
	if code != 2 {
		t.Fatalf("Run(--bogus) = %d, want 2", code)
	}
	if got := out.String(); !strings.Contains(got, "bogus") {
		t.Errorf("parse error output %q does not name the bad flag", got)
	}
}

func TestRunNoModeYetExits2(t *testing.T) {
	// Interim pin: only --refresh is implemented. Task 9 deletes
	// this test when the offline modes replace the stub.
	t.Setenv("HOME", t.TempDir())
	var out strings.Builder
	code := Run(nil, &out)
	if code != 2 {
		t.Fatalf("Run(nil) = %d, want 2", code)
	}
	if got, want := out.String(), "error: no mode implemented yet\n"; got != want {
		t.Errorf("Run(nil) output = %q, want %q", got, want)
	}
}
