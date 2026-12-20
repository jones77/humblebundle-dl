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

func TestRunPositionalArgumentRejected(t *testing.T) {
	// Final-review fix: the flag package stops parsing at the first
	// non-flag token, so a positional word (a user forgetting the
	// "--", or any stray token) must be rejected before any mode
	// runs. Before the fix, "hbdl status" fell through to the
	// download run and, with a cookie, a tool, and a manifest
	// present, silently started network downloads. The fixture
	// supplies a working tool and a live HB_COOKIE so the
	// fall-through world is observable: the fake tool would log its
	// --version and auth calls. With the fix no mode runs at all.
	_, _, logPath := normalFixture(t)
	t.Setenv("HB_COOKIE", goodCookie)

	var out strings.Builder
	code := Run([]string{"status"}, &out)
	if code != 2 {
		t.Fatalf("Run(status) = %d, want 2; output:\n%s", code, out.String())
	}
	if got, want := out.String(), "error: unexpected argument(s): status\n"; got != want {
		t.Errorf("Run(status) output = %q, want %q", got, want)
	}

	// Several positionals join with one space in the error line.
	var out2 strings.Builder
	code = Run([]string{"status", "extra"}, &out2)
	if code != 2 {
		t.Fatalf("Run(status extra) = %d, want 2; output:\n%s", code, out2.String())
	}
	if got := out2.String(); !strings.Contains(got, "unexpected argument(s): status extra") {
		t.Errorf("Run(status extra) output = %q, want the joined arguments named", got)
	}

	// No mode ran in either call: the fake tool's log file exists
	// only after an invocation, so its absence proves no --version,
	// no auth, no download.
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Errorf("a mode ran (fake tool log exists, stat err = %v), want no tool calls at all", err)
	}
}

func TestRunHelpPrintsUsageExits0(t *testing.T) {
	// Ruling K: --help is a request, not an error. Run prints the
	// flag defaults through the caller's writer and returns 0 —
	// never the bare "error: flag: help requested" line, never 2.
	t.Setenv("HOME", t.TempDir())
	var out strings.Builder
	code := Run([]string{"--help"}, &out)
	if code != 0 {
		t.Fatalf("Run(--help) = %d, want 0; output:\n%s", code, out.String())
	}
	got := out.String()
	if strings.Contains(got, "error") {
		t.Errorf("Run(--help) output reports an error: %q", got)
	}
	// The usage must list the flags. PrintDefaults renders each
	// name on its own line; the bare names avoid coupling the pin
	// to the dash count.
	for _, name := range []string{"cookie", "formats", "refresh", "status"} {
		if !strings.Contains(got, name) {
			t.Errorf("Run(--help) output %q does not list flag %q", got, name)
		}
	}
}

// writeManifest saves a synthetic manifest for the offline-mode tests
// and returns its path. The bundles use the suite's synthetic uuids.
func writeManifest(t *testing.T, dir string, bundles ...Bundle) string {
	t.Helper()
	p := filepath.Join(dir, "manifest.json")
	if err := SaveManifest(p, Manifest{Version: ManifestVersion, Bundles: bundles}); err != nil {
		t.Fatalf("SaveManifest(%q) error: %v", p, err)
	}
	return p
}

func TestDryRunOffline(t *testing.T) {
	// R6: dry-run is offline by design — fresh HOME (no cookie file),
	// a stripped PATH (no humble-cli), and no server. Any cookie
	// resolution, tool check, or fetch on this path would exit 2 here
	// instead of 0. Ports test_dry_run_offline_without_cookie.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "")
	t.Setenv("HB_COOKIE", "")

	p := writeManifest(t, t.TempDir(), Bundle{
		Name: "Math", Key: keyA, Products: []Product{
			{Name: "Go in Action", Item: 1, Files: []File{
				{Name: "goinaction.pdf", Fmt: "PDF", SizeBytes: 9010728},
			}},
		},
	})

	var out strings.Builder
	code := Run([]string{"--dry-run", "--manifest", p}, &out)
	if code != 0 {
		t.Fatalf("Run(--dry-run) = %d, want 0; output:\n%s", code, out.String())
	}
	// Ruling H: the header names every bundle, the output root, and
	// the requested formats; the per-bundle line tallies every format
	// in the manifest row, not just the requested ones.
	want := "dry run: 1 bundles -> " + filepath.Join(home, "humblebundle-downloads") +
		", formats=[pdf epub cbz cbr cb7 mobi]\n" +
		"  Math  key=" + keyA + "  PDF:1\n"
	if got := out.String(); got != want {
		t.Errorf("Run(--dry-run) output = %q, want %q", got, want)
	}
}

func TestMissingManifestExits2(t *testing.T) {
	// The manifest error text carries the fix: re-run --refresh.
	t.Setenv("HOME", t.TempDir())
	p := filepath.Join(t.TempDir(), "no-such-manifest.json")
	var out strings.Builder
	code := Run([]string{"--dry-run", "--manifest", p}, &out)
	if code != 2 {
		t.Fatalf("Run(--dry-run) with a missing manifest = %d, want 2", code)
	}
	got := out.String()
	if !strings.Contains(got, "error:") || !strings.Contains(got, "--refresh") {
		t.Errorf("output %q does not report the missing manifest with a --refresh hint", got)
	}
}

func TestBundleSelection(t *testing.T) {
	// Ports the three Python selection tests plus the exact-key rule:
	// a needle equal to a bundle key selects by key, never by name.
	t.Setenv("HOME", t.TempDir())
	image := Bundle{Name: "Image Comics in the '10s", Key: keyA, Products: []Product{
		{Name: "Year One", Item: 1, Files: []File{
			{Name: "yearone.pdf", Fmt: "PDF", SizeBytes: 9010728},
		}},
	}}
	other := Bundle{Name: "Other Bundle", Key: keyB}

	t.Run("name substring selects one of two", func(t *testing.T) {
		p := writeManifest(t, t.TempDir(), image, other)
		var out strings.Builder
		code := Run([]string{"--bundle", "10s", "--dry-run", "--manifest", p}, &out)
		if code != 0 {
			t.Fatalf("Run(--bundle 10s) = %d, want 0; output:\n%s", code, out.String())
		}
		got := out.String()
		if !strings.Contains(got, "Image Comics in the '10s") {
			t.Errorf("output %q does not name the selected bundle", got)
		}
		if strings.Contains(got, "Other Bundle") {
			t.Errorf("output %q also lists the unselected bundle", got)
		}
		if !strings.Contains(got, "dry run: 1 bundles ->") {
			t.Errorf("output %q does not count the selection as 1 bundle", got)
		}
	})

	t.Run("exact key wins over the name path", func(t *testing.T) {
		// The key appears in no bundle name, so only the exact-key
		// rule can select it.
		p := writeManifest(t, t.TempDir(), image, other)
		var out strings.Builder
		code := Run([]string{"--bundle", keyA, "--dry-run", "--manifest", p}, &out)
		if code != 0 {
			t.Fatalf("Run(--bundle <key>) = %d, want 0; output:\n%s", code, out.String())
		}
		got := out.String()
		if !strings.Contains(got, "Image Comics in the '10s") {
			t.Errorf("output %q does not name the key-selected bundle", got)
		}
		if strings.Contains(got, "Other Bundle") {
			t.Errorf("output %q also lists the unselected bundle", got)
		}
	})

	t.Run("unknown exits 2", func(t *testing.T) {
		p := writeManifest(t, t.TempDir(), image, other)
		var out strings.Builder
		code := Run([]string{"--bundle", "zzz", "--dry-run", "--manifest", p}, &out)
		if code != 2 {
			t.Fatalf("Run(--bundle zzz) = %d, want 2", code)
		}
		if got, want := out.String(), "error: bundle 'zzz' not found\n"; got != want {
			t.Errorf("Run(--bundle zzz) output = %q, want %q", got, want)
		}
	})

	t.Run("ambiguous substring exits 2", func(t *testing.T) {
		// A substring matching two bundles must error, not guess.
		p := writeManifest(t, t.TempDir(),
			Bundle{Name: "Humble Comics: A", Key: keyA},
			Bundle{Name: "Humble Comics: B", Key: keyB})
		var out strings.Builder
		code := Run([]string{"--bundle", "Comics", "--dry-run", "--manifest", p}, &out)
		if code != 2 {
			t.Fatalf("Run(--bundle Comics) = %d, want 2", code)
		}
		got := out.String()
		if !strings.Contains(got, "matches 2") {
			t.Errorf("output %q does not report the match count", got)
		}
		if !strings.Contains(got, "Humble Comics: A, Humble Comics: B") {
			t.Errorf("output %q does not list the matched names", got)
		}
	})
}

func TestFormatsEmptyExits2(t *testing.T) {
	// The formats check fires after the manifest loads and before any
	// View is built: an empty request is a setup error, never a
	// 0-everywhere report that reads as success.
	t.Setenv("HOME", t.TempDir())
	p := writeManifest(t, t.TempDir(), Bundle{Name: "Math", Key: keyA})
	var out strings.Builder
	code := Run([]string{"--dry-run", "--formats", " , ", "--manifest", p}, &out)
	if code != 2 {
		t.Fatalf("Run(--dry-run, empty --formats) = %d, want 2", code)
	}
	if got, want := out.String(), "error: --formats must name at least one format\n"; got != want {
		t.Errorf("Run(--dry-run, empty --formats) output = %q, want %q", got, want)
	}
}

func TestStatusReportsRemaining(t *testing.T) {
	// R6 pin: status reads the cache and the disk only. Fresh HOME
	// (no cookie file) and a stripped PATH (no humble-cli) prove the
	// mode never resolves a cookie or checks the tool: either would
	// exit 2 here, not 1 or 0.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "")
	t.Setenv("HB_COOKIE", "")

	root := t.TempDir()
	// Bundle A is complete on disk: both expected files exist at exact
	// sizes under <out>/<name>. Bundle B has no folder at all.
	dirA := filepath.Join(root, "Alpha Bundle")
	if err := os.MkdirAll(dirA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirA, "alpha1.pdf"), make([]byte, 100), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirA, "alpha2.pdf"), make([]byte, 200), 0o644); err != nil {
		t.Fatal(err)
	}

	p := writeManifest(t, t.TempDir(),
		Bundle{Name: "Alpha Bundle", Key: keyA, Products: []Product{
			{Name: "Alpha Guide", Item: 1, Files: []File{
				{Name: "alpha1.pdf", Fmt: "PDF", SizeBytes: 100},
				{Name: "alpha2.pdf", Fmt: "PDF", SizeBytes: 200},
			}},
		}},
		Bundle{Name: "Beta Bundle", Key: keyB, Products: []Product{
			{Name: "Beta Guide", Item: 1, Files: []File{
				{Name: "beta1.epub", Fmt: "EPUB", SizeBytes: 300},
				{Name: "beta2.epub", Fmt: "EPUB", SizeBytes: 400},
			}},
		}},
	)

	t.Run("reports remaining and exits 1", func(t *testing.T) {
		var out strings.Builder
		code := Run([]string{"--status", "--manifest", p, "--out", root}, &out)
		if code != 1 {
			t.Fatalf("Run(--status) = %d, want 1; output:\n%s", code, out.String())
		}
		want := "Alpha Bundle: 2/2 files\n" +
			"Beta Bundle: 0/2 files\n" +
			"  remaining: beta1.epub\n" +
			"  remaining: beta2.epub\n"
		if got := out.String(); got != want {
			t.Errorf("Run(--status) output = %q, want %q", got, want)
		}
	})

	t.Run("selection exits 0 when complete", func(t *testing.T) {
		var out strings.Builder
		code := Run([]string{"--status", "--bundle", "Alpha", "--manifest", p, "--out", root}, &out)
		if code != 0 {
			t.Fatalf("Run(--status --bundle Alpha) = %d, want 0; output:\n%s", code, out.String())
		}
		if got, want := out.String(), "Alpha Bundle: 2/2 files\n"; got != want {
			t.Errorf("Run(--status --bundle Alpha) output = %q, want %q", got, want)
		}
	})

	t.Run("formats view exits 0", func(t *testing.T) {
		// --formats pdf leaves A's pdf-only view complete and empties
		// B's view. An empty view prints 0/0 and never fails the run
		// (R11).
		var out strings.Builder
		code := Run([]string{"--status", "--formats", "pdf", "--manifest", p, "--out", root}, &out)
		if code != 0 {
			t.Fatalf("Run(--status --formats pdf) = %d, want 0; output:\n%s", code, out.String())
		}
		want := "Alpha Bundle: 2/2 files\n" + "Beta Bundle: 0/0 files\n"
		if got := out.String(); got != want {
			t.Errorf("Run(--status --formats pdf) output = %q, want %q", got, want)
		}
	})
}

// fakeLogLines reads the fake tool's call log. The fake appends one
// "<pwd> <argv>" line per invocation, and a normal run's setup calls
// (--version, auth) land there too, so "no download calls" means no
// line names the download subcommand, never an empty file.
func fakeLogLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read FAKE_LOG %s: %v", path, err)
	}
	s := strings.TrimSpace(string(data))
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// normalFixture wires the scaffolding shared by every normal-run
// test: fresh HOME (no real cookie file), a scrubbed HB_COOKIE, the
// fake tool first on PATH, FAKE_LOG in its own temp file, an empty
// output root, and a manifest holding the given bundles. The test
// then pre-creates files, sets the FAKE_*_FAIL vars it needs, runs,
// and reads the log.
func normalFixture(t *testing.T, bundles ...Bundle) (manifestPath, out, logPath string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("HB_COOKIE", "")
	fakeTool(t)
	logPath = filepath.Join(t.TempDir(), "fake.log")
	t.Setenv("FAKE_LOG", logPath)
	out = t.TempDir()
	manifestPath = writeManifest(t, t.TempDir(), bundles...)
	return manifestPath, out, logPath
}

func TestNormalRunCompleteProductGetsNoCall(t *testing.T) {
	// R4: a complete product gets no call. The file sits on disk at
	// the manifest's exact size, so the loop's first scan satisfies
	// the product and humble-cli is never invoked for it.
	p, out, logPath := normalFixture(t, Bundle{
		Name: "Math", Key: keyA, Products: []Product{
			{Name: "A Book", Item: 1, Files: []File{
				{Name: "book.pdf", Fmt: "PDF", SizeBytes: 3},
			}},
		},
	})
	dir := filepath.Join(out, "Math")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "book.pdf"), make([]byte, 3), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout strings.Builder
	code := Run([]string{"--cookie", goodCookie, "--formats", "pdf",
		"--manifest", p, "--out", out}, &stdout)
	if code != 0 {
		t.Fatalf("Run = %d, want 0; output:\n%s", code, stdout.String())
	}
	if got, want := stdout.String(), "Math: OK (1/1)\n"; got != want {
		t.Errorf("Run output = %q, want %q", got, want)
	}
	for _, line := range fakeLogLines(t, logPath) {
		if strings.Contains(line, "download") {
			t.Errorf("complete product still got a call: %q", line)
		}
	}
}

func TestNoOpCallStillReportsMissing(t *testing.T) {
	// Review Focus 1: the disk is the truth, never the call's exit
	// code. The fake download exits 0 and lands nothing, so a verdict
	// taken from exit codes would read as OK. The rescan after the
	// call must drive the verdict: MISSING plus the file's name.
	p, out, logPath := normalFixture(t, Bundle{
		Name: "Math", Key: keyA, Products: []Product{
			{Name: "A Book", Item: 1, Files: []File{
				{Name: "book.pdf", Fmt: "PDF", SizeBytes: 3},
			}},
		},
	})

	var stdout strings.Builder
	code := Run([]string{"--cookie", goodCookie, "--formats", "pdf",
		"--manifest", p, "--out", out}, &stdout)
	if code != 1 {
		t.Fatalf("Run = %d, want 1; output:\n%s", code, stdout.String())
	}
	want := "Math: MISSING 1 (0/1)\n" + "  remaining: book.pdf\n"
	if got := stdout.String(); got != want {
		t.Errorf("Run output = %q, want %q", got, want)
	}
	// The call did happen — cwd set to the bundle folder, the
	// requested -f flags — so the MISSING verdict is about the disk,
	// not about a skipped call.
	var calls []string
	for _, line := range fakeLogLines(t, logPath) {
		if strings.Contains(line, "download") {
			calls = append(calls, line)
		}
	}
	wantCall := filepath.Join(out, "Math") + " download " + keyA + " -i 1 -c -f pdf"
	if !reflect.DeepEqual(calls, []string{wantCall}) {
		t.Errorf("download calls = %q, want [%q]", calls, wantCall)
	}
}

func TestFailedProductReportsRemaining(t *testing.T) {
	// A failed call costs one product, not the bundle: the loop
	// records the failure, still derives the verdict from the disk,
	// and names the remaining file. Exit 3 (not 1) proves the number
	// is extracted from the runner's fixed error text. Ports
	// test_failed_download_still_reports_counts.
	p, out, _ := normalFixture(t, Bundle{
		Name: "Math", Key: keyA, Products: []Product{
			{Name: "A Book", Item: 1, Files: []File{
				{Name: "book.pdf", Fmt: "PDF", SizeBytes: 3},
			}},
		},
	})
	t.Setenv("FAKE_DOWNLOAD_FAIL", "3")

	var stdout strings.Builder
	code := Run([]string{"--cookie", goodCookie, "--formats", "pdf",
		"--manifest", p, "--out", out}, &stdout)
	if code != 1 {
		t.Fatalf("Run = %d, want 1; output:\n%s", code, stdout.String())
	}
	want := "Math: [FAILED (humble-cli exit 3) ]MISSING 1 (0/1)\n" +
		"  remaining: book.pdf\n"
	if got := stdout.String(); got != want {
		t.Errorf("Run output = %q, want %q", got, want)
	}
}

func TestKeysOnlyBundleSkipped(t *testing.T) {
	// R11: a keys-only purchase (no products, so an empty view) is
	// reported and skipped, never an error. humble-cli would have
	// nothing to fetch, so no output folder is created either.
	p, out, logPath := normalFixture(t, Bundle{Name: "Keys Only", Key: keyA})

	var stdout strings.Builder
	code := Run([]string{"--cookie", goodCookie, "--manifest", p, "--out", out}, &stdout)
	if code != 0 {
		t.Fatalf("Run = %d, want 0; output:\n%s", code, stdout.String())
	}
	if got, want := stdout.String(), "Keys Only: no downloadable files; skipped\n"; got != want {
		t.Errorf("Run output = %q, want %q", got, want)
	}
	for _, line := range fakeLogLines(t, logPath) {
		if strings.Contains(line, "download") {
			t.Errorf("keys-only bundle got a download call: %q", line)
		}
	}
	if _, err := os.Stat(filepath.Join(out, "Keys Only")); !os.IsNotExist(err) {
		t.Errorf("keys-only bundle got an output folder (stat err = %v), want none", err)
	}
}

func TestRunAuthFailureNoCookieLeak(t *testing.T) {
	// Ports test_auth_failure_exits_2_without_leaking_cookie at the
	// Run level: the auth argv carries the live cookie, so the run
	// must print the runner's fixed copy and exit 2, never the argv.
	// The Task 7 unit test pins Auth itself; this one takes the Run
	// prefix because the unit test owns the bare name.
	p, out, _ := normalFixture(t, Bundle{
		Name: "Math", Key: keyA, Products: []Product{
			{Name: "A Book", Item: 1, Files: []File{
				{Name: "book.pdf", Fmt: "PDF", SizeBytes: 3},
			}},
		},
	})
	t.Setenv("FAKE_AUTH_FAIL", "1")

	var stdout strings.Builder
	code := Run([]string{"--cookie", "ory_session_x=SECRETCOOKIE",
		"--manifest", p, "--out", out}, &stdout)
	if code != 2 {
		t.Fatalf("Run with failing auth = %d, want 2; output:\n%s", code, stdout.String())
	}
	got := stdout.String()
	if strings.Contains(got, "SECRETCOOKIE") {
		t.Errorf("Run output leaks the cookie: %q", got)
	}
	want := "error: humble-cli auth failed. Check that $HOME is writable " +
		"(the tool stores ~/.humble-cli-key).\n"
	if got != want {
		t.Errorf("Run output = %q, want the fixed copy %q", got, want)
	}
}

func TestNormalRunDoesNotFetchPages(t *testing.T) {
	// R4: the download loop reads the manifest cache and the disk
	// only. The library server fails the test if hit, so any GetPage
	// on the normal path (a mistaken refresh-style fetch) is caught.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("normal run fetched a page: GET %s", r.URL.Path)
	}))
	t.Cleanup(srv.Close)
	pointLibraryAt(t, srv)

	p, out, _ := normalFixture(t, Bundle{
		Name: "Math", Key: keyA, Products: []Product{
			{Name: "A Book", Item: 1, Files: []File{
				{Name: "book.pdf", Fmt: "PDF", SizeBytes: 3},
			}},
		},
	})
	dir := filepath.Join(out, "Math")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "book.pdf"), make([]byte, 3), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout strings.Builder
	code := Run([]string{"--cookie", goodCookie, "--formats", "pdf",
		"--manifest", p, "--out", out}, &stdout)
	if code != 0 {
		t.Fatalf("Run = %d, want 0; output:\n%s", code, stdout.String())
	}
	if got, want := stdout.String(), "Math: OK (1/1)\n"; got != want {
		t.Errorf("Run output = %q, want %q", got, want)
	}
}

func TestFormatsFilterOK(t *testing.T) {
	// Invariant 6: verification covers only the requested formats.
	// Both PDF rows are complete on disk and the EPUB row is absent,
	// so a pdf-only request must report OK, not MISSING for the
	// unrequested format. Ports
	// test_formats_flag_limits_expected_counts.
	p, out, _ := normalFixture(t, Bundle{
		Name: "Math", Key: keyA, Products: []Product{
			{Name: "A Book", Item: 1, Files: []File{
				{Name: "book0.pdf", Fmt: "PDF", SizeBytes: 10},
				{Name: "book1.pdf", Fmt: "PDF", SizeBytes: 20},
				{Name: "book2.epub", Fmt: "EPUB", SizeBytes: 30},
			}},
		},
	})
	dir := filepath.Join(out, "Math")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "book0.pdf"), make([]byte, 10), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "book1.pdf"), make([]byte, 20), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout strings.Builder
	code := Run([]string{"--cookie", goodCookie, "--formats", "pdf",
		"--manifest", p, "--out", out}, &stdout)
	if code != 0 {
		t.Fatalf("Run = %d, want 0; output:\n%s", code, stdout.String())
	}
	if got, want := stdout.String(), "Math: OK (2/2)\n"; got != want {
		t.Errorf("Run output = %q, want %q", got, want)
	}
}
