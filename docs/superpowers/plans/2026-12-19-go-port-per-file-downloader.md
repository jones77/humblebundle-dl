# hbdl — Go Port, Per-Product Downloads Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace `hb_download.py` with `hbdl`, a Go program that invokes unchanged humble-cli once per product and reports every remaining file by name.

**Architecture:** `hbdl` owns the cookie, the library fetch (`--refresh`), a file-level manifest v2 cache, and a derived record (manifest minus disk). humble-cli, invoked as an external binary, keeps auth persistence, URL signing, transport, skip, and resume. Package `internal/hbdl` holds all logic; `cmd/hbdl` is a five-line entry point.

**Tech Stack:** Go stdlib only (`net/http`, `regexp`, `encoding/json`, `os/exec`, `flag`, `testing/httptest`). External binary: humble-cli, unchanged; the local patch is optional.

**Spec:** `docs/superpowers/specs/2026-12-19-go-port-per-file-downloader-design.md`

## Global Constraints

- Go stdlib only. No third-party imports.
- Module `humblebundle-dl`; command `hbdl` at `cmd/hbdl`. Build: `go build ./cmd/hbdl`.
- humble-cli stays unchanged and external: never copied, never forked, never extended. The program only invokes it and records results.
- Serial only: no parallel HTTP, no parallel downloads, per Humble ToS.
- The cookie never reaches stdout, error text, logs, or committed files. The argv of the auth call is never printed.
- Exit codes: 0 complete; 1 anything missing or failed; 2 setup errors (cookie, tool, manifest, `--bundle`, `--formats`).
- Manifest v2: `~/.config/humblebundle/manifest.json`, `"version": 2` wrapper, mode 0600, outside the repo, no cookie inside; a non-v2 file at the path exits 2 with a `--refresh` hint.
- Only byte-exact sizes gate completeness. Rounded display numbers never enter the manifest. A zero-byte file is never complete.
- Unit tests use only the synthetic uuids `11111111-2222-3333-4444-555555555555` and `99999999-9999-4999-8999-999999999999`; no real cookie, no network.
- Live checks (Task 11 only) are serial, use the stored cookie at `~/.config/humblebundle/cookie`, and may read `~/humblebundle-downloads`.
- Before the final commit, run the repo's personal-data scrub grep; only the two synthetic uuids may appear.

## Review Focus

1. A download call that lands nothing (drifted item number, held file, fake success) must not report OK. The disk is the truth. → Task 10, `TestNoOpCallStillReportsMissing`.
2. A bad page render with no entitlements must surface as a zero-product bundle and a visible skip note, never a silent OK. → Task 4, `TestParseDetailNoEntitlements`; Task 10, `TestKeysOnlyBundleSkipped`.
3. A cookie file with trailing whitespace or a newline must still resolve. → Task 1, `TestCookieFileWhitespace`.
4. On a fresh machine the manifest's parent directory does not exist; saving must create it. → Task 5, `TestSaveCreatesParentDirs`.
5. Titles with escaped unicode (`\u0026`) and `:` must decode and substitute so existing folders still match. → Task 3, `TestParseIndexDecodesAndSanitizes`.

---

### Task 1: Module scaffold + cookie resolution

**Files:**
- Create: `go.mod` (`go mod init humblebundle-dl`)
- Create: `cmd/hbdl/main.go` (stub for now: print "hbdl: under construction", exit 2)
- Create: `internal/hbdl/cookie.go`
- Test: `internal/hbdl/cookie_test.go`

**Interfaces:**
- Produces: `func ResolveCookie(cookieArg, cookieFile string) (string, error)` — reads `HB_COOKIE` from the environment itself; precedence `cookieArg` > `HB_COOKIE` > `cookieFile` > default path. Rejects any value that is not `ory_session_<suffix>=<value>`. Error strings are fixed copy.
- Produces: `func DefaultCookiePath() string` and `func DefaultManifestPath() string` — both derive from `os.UserHomeDir()` at call time, so tests override `HOME` with `t.Setenv`.

- [x] **Step 1: Scaffold the module**

`go mod init humblebundle-dl`; create the stub `cmd/hbdl/main.go`; create an empty-for-now `internal/hbdl/cookie.go` with `package hbdl`. Verify: `go build ./...` exits 0.

- [x] **Step 2: Write the failing tests**

```go
const goodCookie = "ory_session_a=VAL"

func TestCookiePrecedence(t *testing.T) {
    // cookieArg beats HB_COOKIE beats --cookie-file beats default file.
    // Assert each hop in order with the others unset.
}
func TestCookieFileWhitespace(t *testing.T) {
    // File holds "ory_session_x=FILEVAL\n"; ResolveCookie returns the exact
    // pair, stripped. (Review Focus 3)
}
func TestCookieBareValueRejected(t *testing.T) {
    // ResolveCookie("abc123noseparator", "") -> error mentions the legacy
    // _simpleauth_sess rule.
}
func TestCookieForeignNameRejected(t *testing.T) {
    // ResolveCookie("foo=bar", "") -> error: must be
    // 'ory_session_<suffix>=<value>'.
}
func TestCookieMissing(t *testing.T) {
    // No arg, no env, no file, fresh HOME -> error lists all four sources.
}
```

- [x] **Step 3: Run, expect failure**

Run: `go test ./internal/hbdl -run TestCookie -v`
Expected: FAIL, `undefined: ResolveCookie`.

- [x] **Step 4: Implement `cookie.go`**

Port `get_cookie` from `hb_download.py:186-216`: precedence chain, strip, prefix + `=` validation, the two fixed error messages (legacy-cookie explanation; the four-source hint). No dynamic values in errors beyond the given path.

- [x] **Step 5: Run, expect pass**

Run: `go test ./internal/hbdl -run TestCookie -v`
Expected: PASS, 5 tests.

- [x] **Step 6: Commit**

```bash
git add go.mod cmd/hbdl/main.go internal/hbdl/cookie.go internal/hbdl/cookie_test.go
git commit -m "feat: module scaffold and cookie resolution"
```

### Task 2: Page fetch

**Files:**
- Create: `internal/hbdl/fetch.go`
- Test: `internal/hbdl/fetch_test.go`

**Interfaces:**
- Produces: `var LibraryURL = "https://www.humblebundle.com/home/library"` (package var; later tests override it to an httptest URL).
- Produces: `func GetPage(url, cookie string) (string, error)` — `http.Client{Timeout: 30 * time.Second}`; headers: the browser User-Agent from `hb_download.py:80-81`, Accept, Accept-Language, and `Cookie`; returns the body as a string (Go converts invalid UTF-8 to replacement runes natively, matching the Python `errors="replace"`).

- [x] **Step 1: Write the failing tests**

```go
func TestGetPageSendsCookieAndUA(t *testing.T) {
    // httptest server asserts r.Header.Get("Cookie") == "ory_session_a=VAL",
    // UA contains "Mozilla"; returns "<html>ok</html>" -> GetPage returns it.
}
func TestGetPageHTTPError(t *testing.T) {
    // Handler returns 500 -> GetPage errors, message contains the status.
}
```

- [x] **Step 2: Run, expect failure**

Run: `go test ./internal/hbdl -run TestGetPage -v`
Expected: FAIL, `undefined: GetPage`.

- [x] **Step 3: Implement `fetch.go` per the Interfaces block**

- [x] **Step 4: Run, expect pass**

Run: `go test ./internal/hbdl -run TestGetPage -v`
Expected: PASS.

- [x] **Step 5: Commit**

```bash
git add internal/hbdl/fetch.go internal/hbdl/fetch_test.go
git commit -m "feat: page fetch with browser headers"
```

### Task 3: Index parse + domain types

**Files:**
- Create: `internal/hbdl/parse.go`
- Test: `internal/hbdl/parse_test.go`

**Interfaces:**
- Produces the domain types all later tasks use:

```go
type File struct { Name string; Fmt string; SizeBytes int64 }
type Product struct { Name string; Item int; Files []File }
type Bundle struct { Name string; Key string; Products []Product }
```

- Produces: `func ParseIndex(html string) []Bundle` — port `_ITEM_RE` from `hb_download.py:83-85`: uuid + title capture anchored at `\",\"subTitle` so the capture cannot cross a field boundary (the ~93 KB flight-row bridging guard). Decode the title by `json.Unmarshal` of a quoted string (handles `\uXXXX`). Bundle.Name replaces `:` with `_` (folder continuity).

- [x] **Step 1: Write the failing tests**

```go
func TestParseIndexDecodesAndSanitizes(t *testing.T) {
    // Flight rows with two bundles: "Fighters \u0026 Arcade" ->
    // "Fighters & Arcade"; "Capcom Cup: Fighters" -> "Capcom Cup_ Fighters".
    // Keys are the two synthetic uuids; order preserved. (Review Focus 5)
}
func TestParseIndexSkipsNonBundleObjects(t *testing.T) {
    // A decoy {"id":"99999999-...","title":"Not A Bundle",...} with no
    // adjacent subTitle sits before bundleItems; only the real bundle is
    // returned. Ports test_fetch_library_skips_non_bundle_id_title_objects.
}
func TestParseIndexEmptyOnLoginWall(t *testing.T) {
    // "<html>Sign in</html>" -> nil.
}
```

- [x] **Step 2: Run, expect failure**

Run: `go test ./internal/hbdl -run TestParseIndex -v`
Expected: FAIL, `undefined: ParseIndex`.

- [x] **Step 3: Implement `ParseIndex` and the three types in `parse.go`**

- [x] **Step 4: Run, expect pass**

Run: `go test ./internal/hbdl -run TestParseIndex -v`
Expected: PASS.

- [x] **Step 5: Commit**

```bash
git add internal/hbdl/parse.go internal/hbdl/parse_test.go
git commit -m "feat: parse library index flight rows"
```

### Task 4: Detail parse (entitlements)

**Files:**
- Modify: `internal/hbdl/parse.go` (append `ParseDetail`)
- Test: `internal/hbdl/parse_test.go` (append)

**Interfaces:**
- Consumes: `File`, `Product` from Task 3.
- Produces: `func ParseDetail(html string) []Product`.
- Extraction algorithm (the tests do not determine it): find the offset of `entitlements`; undo the RSC escaping in the region (`\"` -> `"`; titles containing page-level escaped quotes are an accepted boundary, as in the index parse); brace-scan from the enclosing `{` to the object end; `json.Unmarshal` into `map[string]any`; walk `entitlements.downloads[]` in order; keep an entry only if it has a `downloads[].downloadStruct[]` row with a non-empty `url.web`; number kept entries 1..N in `Item`; per row: `Name` = base name of `url.web`, `Fmt` = upper(`name`), `SizeBytes` = `fileSize` (byte-exact; probe evidence 2026-12-19: `9010728` renders as `8.6 MB`).

- [x] **Step 1: Write the failing tests**

```go
func TestParseDetailProducts(t *testing.T) {
    // Synthetic page in the probe shape: a key-tier entry (no
    // downloadStruct), a "No Content" entry, and two real products with
    // rows {name:"EPUB", url:{web:"book.epub"}, fileSize:9010728} and
    // {name:"PDF", url:{web:"book.pdf"}, fileSize:12362287}.
    // Assert: exactly 2 products; Items 1 and 2; titles in order;
    // fmts EPUB/PDF; byte-exact SizeBytes; names book.epub/book.pdf.
}
func TestParseDetailNoEntitlements(t *testing.T) {
    // Page without the token -> nil, no error. (Review Focus 2)
}
```

- [x] **Step 2: Run, expect failure**

Run: `go test ./internal/hbdl -run TestParseDetail -v`
Expected: FAIL, `undefined: ParseDetail`.

- [x] **Step 3: Implement `ParseDetail` per the algorithm above**

- [x] **Step 4: Run, expect pass**

Run: `go test ./internal/hbdl -run TestParseDetail -v`
Expected: PASS.

- [x] **Step 5: Commit**

```bash
git add internal/hbdl/parse.go internal/hbdl/parse_test.go
git commit -m "feat: parse entitlements payload into products and files"
```

### Task 5: Manifest v2 save/load

**Files:**
- Create: `internal/hbdl/manifest.go`
- Test: `internal/hbdl/manifest_test.go`

**Interfaces:**
- Consumes: `Bundle` from Task 3.
- Produces:

```go
const ManifestVersion = 2
type Manifest struct {
    Version int      `json:"version"`
    Bundles []Bundle `json:"bundles"`
}
func LoadManifest(path string) (Manifest, error)
func SaveManifest(path string, m Manifest) error
```

- Save: `os.MkdirAll` on the parent (fresh machine); write to `path+".tmp"` opened with perm 0600, then `os.Rename` over the target (no half-written manifest window).
- Load: `json.NewDecoder` with `DisallowUnknownFields`; `Version != 2` -> error "manifest is not version 2; run --refresh" (today's v1 file at the path rejects cleanly).

- [x] **Step 1: Write the failing tests**

```go
func TestManifestRoundtrip(t *testing.T) {
    // Save one bundle, two files; Load back; DeepEqual; Version == 2.
}
func TestManifestMode0600(t *testing.T) {
    // os.Stat(path).Mode().Perm() == 0600.
}
func TestManifestRejectsV1(t *testing.T) {
    // A v1-shaped file (list of {"name","key","files"}) -> LoadManifest
    // error containing "--refresh".
}
func TestManifestRejectsUnknownFields(t *testing.T) {
    // {"version":2,"bundles":[...],"extra":1} -> error.
}
func TestSaveCreatesParentDirs(t *testing.T) {
    // Path tmp/a/b/m.json in a fresh temp dir; Save succeeds. (Review
    // Focus 4)
}
func TestManifestHasNoCookie(t *testing.T) {
    // Saved file content contains no "ory_session_".
}
```

- [x] **Step 2: Run, expect failure**

Run: `go test ./internal/hbdl -run TestManifest -v`
Expected: FAIL, `undefined: LoadManifest`.

- [x] **Step 3: Implement `manifest.go` per the Interfaces block**

- [x] **Step 4: Run, expect pass**

Run: `go test ./internal/hbdl -run 'TestManifest|TestSave' -v`
Expected: PASS.

- [x] **Step 5: Commit**

```bash
git add internal/hbdl/manifest.go internal/hbdl/manifest_test.go
git commit -m "feat: manifest v2 save/load with strict shape"
```

### Task 6: Derived record

**Files:**
- Create: `internal/hbdl/record.go`
- Test: `internal/hbdl/record_test.go`

**Interfaces:**
- Consumes: `File`, `Product`, `Bundle`.
- Produces:

```go
func ScanFound(dir string) map[string]int64      // file name -> size on disk
func (f File) Complete(found map[string]int64) bool
func (p Product) Complete(found map[string]int64) bool
func (p Product) Remaining(found map[string]int64) []File
func (b Bundle) View(formats []string) []Product  // lowercase-set filter
```

- Rules: `File.Complete` is `found[f.Name] >= f.SizeBytes`; if `SizeBytes <= 0`, a nonzero file is complete. A zero-byte file is never complete. `ScanFound` walks recursively; a missing dir returns an empty map and no error. `View` keeps products with at least one file whose `Fmt` (lowercased) is in the set.

- [x] **Step 1: Write the failing tests**

```go
func TestFileCompleteByteExact(t *testing.T) {
    // at-size true; one byte under false; zero-byte stub false;
    // SizeBytes 0 -> nonzero file true.
}
func TestProductRemainingNames(t *testing.T) {
    // One file present at size, one absent -> Remaining has the absent
    // name only.
}
func TestStrayFilesIgnored(t *testing.T) {
    // Extra .txt and an extra same-format file do not complete any
    // expected row. Ports test_overcount_does_not_mask_undercount.
}
func TestBundleViewFormatFilter(t *testing.T) {
    // --formats pdf drops an epub-only product from the view.
}
func TestScanFoundMissingDir(t *testing.T) {
    // Empty map, nil error.
}
func TestRecordTwoBundlesIndependent(t *testing.T) {
    // Two bundles under one out root; first fully present, second absent
    // -> first Complete, second not. Closes the AGENTS.md test pin.
}
```

- [x] **Step 2: Run, expect failure**

Run: `go test ./internal/hbdl -run 'TestFile|TestProduct|TestStray|TestBundleView|TestScanFound|TestRecord' -v`
Expected: FAIL, undefined symbols.

- [x] **Step 3: Implement `record.go` per the Interfaces block**

- [x] **Step 4: Run, expect pass**

Run: `go test ./internal/hbdl -v`
Expected: PASS (whole package).

- [x] **Step 5: Commit**

```bash
git add internal/hbdl/record.go internal/hbdl/record_test.go
git commit -m "feat: derived record from disk scan"
```

### Task 7: humble-cli runner

**Files:**
- Create: `internal/hbdl/runner.go`
- Test: `internal/hbdl/runner_test.go`

**Interfaces:**
- Produces:

```go
const ToolName = "humble-cli"
func CheckTool() error
func Auth(cookie string) error
func DownloadProduct(key string, item int, formats []string, dir string) error
```

- `CheckTool`: `exec.LookPath`; missing -> error with `go install github.com/smbl64/humble-cli/v2/cmd/humble-cli@latest`; then run `--version` and require exit 0 — a nonzero exit is an error (fixes the known deferred item).
- `Auth`: on failure return the fixed message from `hb_download.py:354-357` (check that `$HOME` is writable); the error must contain no argv and no cookie.
- `DownloadProduct`: argv exactly `download <key> -i <item> -c` plus one `-f <fmt>` per format in the given order; `cmd.Dir = dir`; Stdout/Stderr pass through to the process; failure -> error `humble-cli download failed (exit N)`, no argv in the message.
- Test helper (lives in `runner_test.go`; Task 10 reuses it): `func fakeTool(t *testing.T) string` — writes an executable `humble-cli` shell script into a temp dir, prepends it to `PATH` via `t.Setenv`, records `"$PWD $@"` into the file named by env `FAKE_LOG`, and honors `FAKE_VERSION_FAIL`, `FAKE_AUTH_FAIL`, `FAKE_DOWNLOAD_FAIL` (each makes that subcommand fail).

- [x] **Step 1: Write the failing tests**

```go
func TestCheckToolMissing(t *testing.T) {
    // PATH holds only an empty dir -> error contains "go install".
}
func TestCheckToolVersionNonzeroFails(t *testing.T) {
    // fakeTool with FAKE_VERSION_FAIL -> error mentions --version.
}
func TestAuthFailureNoCookieLeak(t *testing.T) {
    // fakeTool with FAKE_AUTH_FAIL; Auth("ory_session_x=SECRETCOOKIE") ->
    // error must not contain "SECRETCOOKIE". (R10)
}
func TestDownloadProductArgv(t *testing.T) {
    // fakeTool; DownloadProduct(KEY, 3, []string{"pdf","epub"}, dir) ->
    // FAKE_LOG line: "<dir> download <KEY> -i 3 -c -f pdf -f epub".
    // Ports test_argv.
}
func TestDownloadProductFailure(t *testing.T) {
    // FAKE_DOWNLOAD_FAIL -> error "humble-cli download failed (exit 1)",
    // no argv in the message.
}
```

- [x] **Step 2: Run, expect failure**

Run: `go test ./internal/hbdl -run 'TestCheckTool|TestAuth|TestDownloadProduct' -v`
Expected: FAIL, undefined symbols.

- [x] **Step 3: Implement `runner.go` and the `fakeTool` helper**

- [x] **Step 4: Run, expect pass**

Run: `go test ./internal/hbdl -v`
Expected: PASS.

- [x] **Step 5: Commit**

```bash
git add internal/hbdl/runner.go internal/hbdl/runner_test.go
git commit -m "feat: humble-cli runner with leak-safe auth"
```

### Task 8: `Run` entry point + `--refresh`

**Files:**
- Create: `internal/hbdl/run.go`
- Test: `internal/hbdl/run_test.go`
- Modify: `cmd/hbdl/main.go` -> `os.Exit(hbdl.Run(os.Args[1:], os.Stdout))`

**Interfaces:**
- Consumes: `ResolveCookie`, `DefaultManifestPath`, `GetPage` (+`LibraryURL`), `ParseIndex`, `ParseDetail`, `LoadManifest`, `SaveManifest`.
- Produces: `func Run(args []string, stdout io.Writer) int` — parses flags fresh per call via `flag.NewFlagSet("hbdl", flag.ContinueOnError)`; flags exactly: `--cookie`, `--cookie-file`, `--out` (default `~/humblebundle-downloads`), `--formats` (default `pdf,epub,cbz,cbr,cb7,mobi`), `--dry-run`, `--bundle`, `--manifest` (default `DefaultManifestPath()`), `--refresh`, `--status`.
- Refresh flow: resolve cookie; `GetPage(LibraryURL)`; `ParseIndex`; empty -> print the cookie hint, return 2; per bundle serially `GetPage(LibraryURL + "/" + key)` then `ParseDetail`; `SaveManifest`; print `refreshed N bundles -> <path>`; return 0.

- [x] **Step 1: Write the failing tests**

```go
func TestRefreshWritesManifest(t *testing.T) {
    // httptest server: /home/library index (two synthetic bundles) and
    // two detail pages (entitlements fixtures from Task 4 shape);
    // hbdl.LibraryURL = server.URL + "/home/library"; HOME = t.TempDir().
    // Run(["--refresh","--cookie","ory_session_a=V","--manifest",p]) ->
    // 0; LoadManifest(p): Version 2, rows match fixtures.
}
func TestRefreshEmptyLibraryExits2(t *testing.T) {
    // Index handler returns "<html>Sign in</html>" -> 2, output mentions
    // the cookie.
}
```

- [x] **Step 2: Run, expect failure**

Run: `go test ./internal/hbdl -run TestRefresh -v`
Expected: FAIL, `undefined: Run`.

- [x] **Step 3: Implement `run.go` (flags + refresh) and rewire `main.go`**

- [x] **Step 4: Run, expect pass**

Run: `go build ./... && go test ./internal/hbdl -run TestRefresh -v`
Expected: PASS.

- [x] **Step 5: Commit**

```bash
git add internal/hbdl/run.go internal/hbdl/run_test.go cmd/hbdl/main.go
git commit -m "feat: Run entry point; --refresh writes manifest v2"
```

### Task 9: Offline modes + selection

**Files:**
- Modify: `internal/hbdl/run.go`
- Test: `internal/hbdl/run_test.go` (append)

**Interfaces:**
- Consumes: `LoadManifest`, `Bundle.View`, `ScanFound`, `Product.Complete`, `Product.Remaining`.
- `--dry-run`: load manifest (missing -> 2, print `run --refresh first`); apply selection; print `dry run: N bundles -> <out>, formats=[...]` plus one line per bundle `<name>  key=<key>  {FMT:N ...}`; return 0. No cookie, no tool check, no network.
- `--status`: load manifest; apply selection and `--formats`; per bundle `ScanFound(<out>/<name>)`; print `<name>: D/T files` plus one `  remaining: <file>` line per remaining file; return 0 iff every selected bundle is complete, else 1. Honors `--bundle` and `--formats`.
- Selection (`--bundle`): exact key, else case-insensitive name substring; no match -> 2; ambiguous -> 2 listing the names.
- `--formats`: split on comma, trim, lowercase; empty -> 2.

- [x] **Step 1: Write the failing tests**

```go
func TestDryRunOffline(t *testing.T) {
    // HOME = fresh tempdir (no cookie file), PATH stripped, manifest in
    // tempdir. Run(["--dry-run","--manifest",p]) -> 0; bundle name printed.
    // Ports test_dry_run_offline_without_cookie.
}
func TestMissingManifestExits2(t *testing.T) {
    // --dry-run with nonexistent manifest -> 2, output contains
    // "--refresh".
}
func TestBundleSelection(t *testing.T) {
    // Substring selects one of two bundles; unknown -> 2; ambiguous
    // substring -> 2 with "matches 2". Ports three Python tests.
}
func TestFormatsEmptyExits2(t *testing.T) {
    // --formats " , " -> 2.
}
func TestStatusReportsRemaining(t *testing.T) {
    // Temp out root: bundle A's expected files pre-created at exact
    // sizes; bundle B empty. --status -> exit 1; output has
    // "A: 2/2 files", "B: 0/2 files", "  remaining: <name>" lines.
    // With --bundle A -> exit 0. With --formats pdf on a pdf-only view
    // -> exit 0.
    // R6 pin: fresh HOME (no cookie file), PATH stripped (no
    // humble-cli) -- status stays offline.
}
```

- [x] **Step 2: Run, expect failure**

Run: `go test ./internal/hbdl -run 'TestDryRun|TestMissingManifest|TestBundle|TestFormatsEmpty|TestStatus' -v`
Expected: FAIL on the new behaviors.

- [x] **Step 3: Implement the three mode blocks in `run.go`**

- [x] **Step 4: Run, expect pass**

Run: `go test ./internal/hbdl -v`
Expected: PASS.

- [x] **Step 5: Commit**

```bash
git add internal/hbdl/run.go internal/hbdl/run_test.go
git commit -m "feat: offline --dry-run and --status with selection"
```

### Task 10: Normal run loop

**Files:**
- Modify: `internal/hbdl/run.go`
- Test: `internal/hbdl/run_test.go` (append)

**Interfaces:**
- Consumes: `ResolveCookie`, `CheckTool`, `Auth`, `DownloadProduct`, `Bundle.View`, `ScanFound`, `Product.Complete`, `Product.Remaining`, the `fakeTool` helper from Task 7.
- Flow: resolve cookie; `CheckTool` (error -> 2); `Auth(cookie)` (error -> 2 with the fixed message); per selected bundle: `view := b.View(formats)`; empty view -> print `<name>: no downloadable files; skipped`; `os.MkdirAll(<out>/<name>)`; `found := ScanFound(dir)`; per incomplete product in view, serially: `DownloadProduct(b.Key, p.Item, formats, dir)`; after each call `found = ScanFound(dir)`; end of bundle: no remaining files -> `<name>: OK (T/T)`; else `<name>: [FAILED (humble-cli exit N) ]MISSING R (D/T)` followed by one `  remaining: <file>` line per file. Return 0 iff no selected bundle is missing or failed.

- [x] **Step 1: Write the failing tests**

```go
func TestNormalRunCompleteProductGetsNoCall(t *testing.T) {
    // Manifest with 1 product / 1 file (SizeBytes 3); file pre-created
    // with 3 bytes under <out>/<name>/. fakeTool. Run -> 0, FAKE_LOG
    // empty, output "OK (1/1)".
}
func TestNoOpCallStillReportsMissing(t *testing.T) {
    // No files on disk; fake download exits 0 but lands nothing.
    // Run -> 1; output "MISSING 1 (0/1)" and "  remaining: book.pdf".
    // (Review Focus 1: the disk is the truth, not the call's exit code.)
}
func TestFailedProductReportsRemaining(t *testing.T) {
    // FAKE_DOWNLOAD_FAIL -> output has "FAILED" and the missing file
    // name; exit 1. Ports test_failed_download_still_reports_counts.
}
func TestKeysOnlyBundleSkipped(t *testing.T) {
    // Zero-product bundle -> "no downloadable files; skipped", no
    // download call in FAKE_LOG, exit 0.
}
func TestAuthFailureNoCookieLeak(t *testing.T) {
    // FAKE_AUTH_FAIL; --cookie ory_session_x=SECRETCOOKIE -> exit 2;
    // captured stdout contains no "SECRETCOOKIE". Ports the Python
    // leak test.
}
func TestNormalRunDoesNotFetchPages(t *testing.T) {
    // LibraryURL points at a server whose handler fails the test if
    // hit; pre-complete the bundle; Run -> 0. (R4: the loop reads the
    // cache only.)
}
func TestFormatsFilterOK(t *testing.T) {
    // Two PDF rows complete on disk, one EPUB row absent;
    // --formats pdf -> "OK (2/2)", exit 0. Ports
    // test_formats_flag_limits_expected_counts.
}
```

- [x] **Step 2: Run, expect failure**

Run: `go test ./internal/hbdl -run 'TestNormalRun|TestNoOpCall|TestFailedProduct|TestKeysOnly|TestAuthFailure|TestFormatsFilter' -v`
Expected: FAIL on the new behaviors.

- [x] **Step 3: Implement the run loop in `run.go` per the flow above**

- [x] **Step 4: Run, expect pass**

Run: `go test ./internal/hbdl -v && go vet ./...`
Expected: PASS, vet clean.

- [x] **Step 5: Commit**

```bash
git add internal/hbdl/run.go internal/hbdl/run_test.go
git commit -m "feat: per-product download loop with derived record"
```

### Task 11: Live confirmations (verification gate; no code changes)

**Files:** none. Live, serial, with the stored cookie at `~/.config/humblebundle/cookie` (user grant, spec Constraints). The probe bundle is Math for Programmers; read its key from the manifest written in Step 1. No real uuid belongs in this file — the scrub grep runs over the repo.

- [x] **Step 1: Live refresh**

Run: `go run ./cmd/hbdl --refresh`
Expected: `refreshed 14 bundles -> ~/.config/humblebundle/manifest.json`. The v1 cache file is replaced (by design; it is regenerable).

- [x] **Step 2: Cross-check the manifest against humble-cli**

Set `KEY` to the Math for Programmers key from the manifest. Run: `humble-cli details "$KEY"`. Expected: 19 items; the manifest's Math for Programmers bundle has 19 products and 37 files (19 PDF + 18 EPUB). Mismatch: STOP and report.

- [x] **Step 3: `-i` probe — numbering and the name rule**

```bash
mkdir -p /tmp/opencode/hbdl-live && cd /tmp/opencode/hbdl-live
humble-cli download "$KEY" -i 6 -c -f pdf
find . -type f -printf '%s %p\n'
```
Expected: one folder `Classic Computer Science Problems in Python` holding one PDF whose size is at least the manifest's `size_bytes` for that file. Any other folder or file name: STOP and report — the `-i` assumption or the name-match rule broke; do not trust the loop.

- [x] **Step 4: Live status against the real tree**

Run: `go run ./cmd/hbdl --status`
Expected: bundles the old tool verified OK report complete. If a previously-OK bundle reports most files missing: STOP and report — the spec's name-mismatch risk materialized; do not ship.

- [x] **Step 5: Nothing to commit**

No code changes. Tick the outcomes here.

### Task 12: Docs rewrite, Python removal, final verification

**Files:**
- Modify: `AGENTS.md`, `README.md`, `.gitignore`
- Delete: `hb_download.py`, `tests/` (tracked test file via `git rm`; untracked `__pycache__` leftovers via `rm -rf`)

- [x] **Step 1: Rewrite `AGENTS.md`**

What this repo is: `hbdl`, a Go program that orchestrates unchanged humble-cli per product and records every file. Keep every site fact and humble-cli fact (still true). Keep the cookie invariants and the scrub command. Update: build/test commands (`go build ./...`, `go vet ./...`, `go test ./...`), workflow recipes (`hbdl --refresh`, `hbdl --status`, `hbdl`, re-run until OK), exit codes (0/1/2 with `--status`), the manifest v2 shape (`version`, per-product rows, byte-exact `size_bytes`). Remove: the Python stdlib constraint, the unittest command, and the fixed deferred items (broken-binary check now handled by `CheckTool`; the size-regex quirks deleted with the count regex; per-file size verification now real; the two-bundles test pin closed). Keep as deferred: the upstream humble-cli patch action, the escaped-quote title boundary.

- [x] **Step 2: Rewrite `README.md`**

Build (`go build ./cmd/hbdl`), usage with the `hbdl` commands, `--status` in the list, the Go test command. Keep the privacy note and the required-patch section unchanged in substance.

- [x] **Step 3: Update `.gitignore`**

Drop `__pycache__/`; add `/hbdl`.

- [x] **Step 4: Remove the Python program**

```bash
git rm hb_download.py tests/test_hb_download.py
rm -rf tests __pycache__
```
Leave `.hb_download.py.swp` untouched (editor state).

- [x] **Step 5: Full gate**

Run: `go build ./... && go vet ./... && go test ./...`
Expected: all green.

- [x] **Step 6: Personal-data scrub**

Run the grep from AGENTS.md (`[0-9a-f]{8}-...uuid...|ory_session_...=` over the repo, excluding `*.mhtml`, `__pycache__`).
Expected: only the two synthetic uuids and placeholder strings.

- [x] **Step 7: Commit the removal, then the docs**

```bash
git add -A && git commit -m "chore: remove the Python wrapper and its tests"
git add AGENTS.md README.md .gitignore && git commit -m "docs: AGENTS and README for the hbdl Go port"
```

- [x] **Step 8: State check**

Run: `git status`
Expected: clean tree.

## Test port map

Every Python test has a destination. Dropped tests are named with their reason.

| Python test (class) | Destination |
|---|---|
| `test_extracts_rendered_tokens`, `test_ignores_format_without_size`, `test_empty_when_no_tokens` (TestCountsFromHtml) | DROPPED — the count regex and MB/GB math no longer exist; the entitlements parse replaces them (Task 4). The empty-page case survives as `TestParseDetailNoEntitlements`. |
| `test_fill_counts_sets_files` (TestFetchLayer) | Superseded by Task 4 parse tests. |
| `test_http_get_sends_cookie_header` | Task 2 `TestGetPageSendsCookieAndUA`. |
| `test_fetch_library_parses_items_and_unescapes_amp`, `test_fetch_library_sanitizes_colon_for_folder_continuity` | Task 3 `TestParseIndexDecodesAndSanitizes`. |
| `test_fetch_library_empty_on_login_wall` | Task 3 `TestParseIndexEmptyOnLoginWall`. |
| `test_fetch_library_skips_non_bundle_id_title_objects` | Task 3 `TestParseIndexSkipsNonBundleObjects`. |
| `test_save_load_roundtrip`, `test_manifest_contains_no_cookie`, `test_manifest_file_mode_600` | Task 5 `TestManifestRoundtrip`, `TestManifestHasNoCookie`, `TestManifestMode0600`. |
| `test_precedence_arg_over_env`, `test_env_used`, `test_cookie_file_used`, `test_missing_raises`, `test_bare_value_exits_2` (TestCookie) | Task 1 `TestCookiePrecedence`, `TestCookieFileWhitespace`, `TestCookieMissing`, `TestCookieBareValueRejected` (+ foreign-name case). |
| `test_missing_binary_exits_2_with_install_hint`, `test_returns_binary_name` (TestEnsureTool) | Task 7 `TestCheckToolMissing`, `TestCheckToolVersionNonzeroFails` (upgraded: `--version` must exit 0). |
| `test_counts_match`, `test_stray_files_do_not_inflate_counts`, `test_missing_folder_counts_zero`, `test_overcount_does_not_mask_undercount`, `test_empty_file_does_not_count_as_present` (TestVerify + zero-byte) | Task 6 record tests (name-based matching). |
| `test_argv` (TestRunDownload) | Task 7 `TestDownloadProductArgv`. |
| `test_refresh_writes_manifest`, `test_refresh_empty_library_exits_2` | Task 8. |
| `test_dry_run_offline_without_cookie`, `test_missing_manifest_exits_2`, `test_bundle_by_name_substring`, `test_bundle_unknown_exits_2`, `test_bundle_ambiguous_substring_exits_2`, `test_formats_flag_limits_expected_counts` | Task 9 (selection, dry-run) and Task 10 (`TestFormatsFilterOK`). |
| `test_normal_run_does_not_fetch_network`, `test_keys_only_bundle_skipped`, `test_auth_failure_exits_2_without_leaking_cookie`, `test_failed_download_still_reports_counts` | Task 10 `TestNormalRunDoesNotFetchPages`, `TestKeysOnlyBundleSkipped`, `TestAuthFailureNoCookieLeak`, `TestFailedProductReportsRemaining`. |

New Go tests with no Python ancestor: entitlements parse (Task 4), manifest strict-reject and parent-dir creation (Task 5), the derived-record tests (Task 6), the tool version gate (Task 7), `TestNoOpCallStillReportsMissing` and `TestNormalRunCompleteProductGetsNoCall` (Task 10), `TestStatusReportsRemaining` (Task 9).
