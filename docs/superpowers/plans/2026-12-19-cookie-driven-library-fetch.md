# Cookie-driven library fetch Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [x]`) syntax for tracking.

**Goal:** Replace the `.mhtml` snapshot input with a cookie-driven fetch of the Humble library, caching a small manifest, while keeping download + verification unchanged.

**Architecture:** `--refresh` fetches the library index and each bundle's detail page with the session cookie, extracts keys + titles + per-format counts, and writes `~/.config/humblebundle/manifest.json`. Normal runs and `--dry-run` read that cache only (offline, no cookie for dry-run). The existing `expected_counts` / `verify_bundle` / `run_download` path is untouched.

**Tech Stack:** Python 3 stdlib only (`urllib.request`, `json`, `re`, `unittest`). No pip dependencies.

**Spec:** `docs/superpowers/specs/2026-12-19-cookie-driven-library-fetch-design.md`

## Global Constraints

- Stdlib only; no pip dependencies.
- Serial and gentle, per Humble ToS (no parallel fetches or downloads).
- The cookie must never reach git, stdout, or exception text.
- Exit codes: 0 fully verified, 1 missing, 2 setup (no/legacy cookie, missing manifest, empty library fetch, unknown bundle).
- Linux, Python 3.14; run tests with `python3 -m unittest discover -s tests -q` (must stay green with zero snapshots).

## Review Focus

1. A keys-only purchase (no `FMT (N MB)` tokens) must be skipped with a note, not downloaded as `OK (0/0)`.
2. A title containing `&` (served as `\u0026`) must parse and name the output folder as `&`.
3. An expired cookie returns a login wall; the fetch must yield zero bundles and exit 2, not parse the login page silently.
4. `--bundle` matching zero bundles or more than one by substring must exit 2 with a clear message.
5. The output folder name must keep matching the old snapshot stems (title continuity) so existing downloads are detected, not re-downloaded.

---

### Task 1: `counts_from_html` — parse counts from raw HTML

**Files:**
- Modify: `hb_download.py` (add function near `_SIZE_RE`)
- Test: `tests/test_hb_download.py` (new test class)

**Interfaces:**
- Produces: `counts_from_html(html: str) -> list[FileEntry]` — strips HTML tags, collapses whitespace, runs the existing `_SIZE_RE`, and returns `FileEntry(fmt, size_mb)` per token (GB converted x1024, as today).

- [x] **Step 1: Write the failing test**

```python
class TestCountsFromHtml(unittest.TestCase):
    def test_extracts_rendered_tokens(self):
        html = ('<span class="truncate">PDF</span><span>(11.8 MB)</span> '
                '<span>EPUB</span><span>(2 GB)</span>')
        files = counts_from_html(html)
        self.assertEqual(expected_counts(
            Bundle("x", "k", files)), {"PDF": 1, "EPUB": 1})
        self.assertAlmostEqual(files[0].size_mb, 11.8)
        self.assertAlmostEqual(files[1].size_mb, 2 * 1024)

    def test_ignores_format_without_size(self):
        html = 'Select download type EPUB <span>PDF</span><span>(5 MB)</span>'
        self.assertEqual(expected_counts(
            Bundle("x", "k", counts_from_html(html))), {"PDF": 1})

    def test_empty_when_no_tokens(self):
        self.assertEqual(counts_from_html("<html>nothing</html>"), [])
```

- [x] **Step 2: Run test to verify it fails**

Run: `python3 -m unittest tests.test_hb_download.TestCountsFromHtml -q`
Expected: FAIL with `NameError: name 'counts_from_html' is not defined`

- [x] **Step 3: Implement `counts_from_html` in `hb_download.py`**

Body mirrors the tag-strip + regex loop currently in `parse_mhtml` (lines 84-91): strip tags with `re.sub(r"<[^>]*>", " ", html)`, collapse with `re.sub(r"\s+", " ", text)`, then `for fmt, size, unit in _SIZE_RE.findall(text)`.

- [x] **Step 4: Run test to verify it passes**

Run: `python3 -m unittest tests.test_hb_download.TestCountsFromHtml -q`
Expected: PASS (3 tests)

- [x] **Step 5: Commit**

```bash
git add hb_download.py tests/test_hb_download.py
git commit -m "feat: counts_from_html parses per-format counts from raw HTML"
```

---

### Task 2: Fetch layer — `_http_get`, `fetch_library`, `fill_counts`

**Files:**
- Modify: `hb_download.py` (add `import urllib.request`, `import json`, constants, three functions)
- Test: `tests/test_hb_download.py` (new test class)

**Interfaces:**
- Consumes: `counts_from_html` (Task 1), `Bundle`, `FileEntry`, `replace` (already imported).
- Produces:
  - `_http_get(url: str, cookie: str) -> str` — GET with browser User-Agent and `Cookie` header; returns decoded text.
  - `fetch_library(cookie: str) -> list[Bundle]` — GET the index, return `Bundle(name=title, key=id, files=[])` per `bundleItems` entry.
  - `fill_counts(cookie: str, bundle: Bundle) -> Bundle` — GET the detail page, return `replace(bundle, files=counts_from_html(html))`.

Constants to add:
```python
_LIBRARY_URL = "https://www.humblebundle.com/home/library"
_UA = ("Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 "
       "(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
_UUID_RE = r"[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}"
_ITEM_RE = re.compile(r'\\"id\\":\\"(' + _UUID_RE + r')\\",\\"title\\":\\"(.*?)\\",\\"subTitle')
```

- [x] **Step 1: Write the failing test**

```python
class TestFetchLayer(unittest.TestCase):
    def test_http_get_sends_cookie_header(self):
        with mock.patch("hb_download.urllib.request.urlopen") as urlopen:
            urlopen.return_value.__enter__.return_value.read.return_value = \
                b"<html>ok</html>"
            out = _http_get("https://example.com/x", "ory_session_a=VAL")
        self.assertEqual(out, "<html>ok</html>")
        req = urlopen.call_args.args[0]
        self.assertEqual(req.headers["Cookie"], "ory_session_a=VAL")
        self.assertIn("Mozilla", req.headers["User-Agent"])

    def test_fetch_library_parses_items_and_unescapes_amp(self):
        body = (r'self.__next_f.push([1,"x\":\"bundleItems\":[{\"id\":\"'
                r'11111111-2222-3333-4444-555555555555\",\"title\":'
                r'\"Fighters \u0026 Arcade\",\"subTitle\":\"$undefined\"}]"])')
        with mock.patch("hb_download._http_get", return_value=body):
            bundles = fetch_library("ory_session_a=VAL")
        self.assertEqual(len(bundles), 1)
        self.assertEqual(bundles[0].key, "11111111-2222-3333-4444-555555555555")
        self.assertEqual(bundles[0].name, "Fighters & Arcade")

    def test_fetch_library_empty_on_login_wall(self):
        with mock.patch("hb_download._http_get", return_value="<html>Sign in</html>"):
            self.assertEqual(fetch_library("ory_session_a=VAL"), [])

    def test_fill_counts_sets_files(self):
        with mock.patch("hb_download._http_get",
                        return_value="<span>PDF</span><span>(3 MB)</span>"):
            b = fill_counts("c", Bundle("n", "k", []))
        self.assertEqual(expected_counts(b), {"PDF": 1})
```

- [x] **Step 2: Run test to verify it fails**

Run: `python3 -m unittest tests.test_hb_download.TestFetchLayer -q`
Expected: FAIL with `ImportError`/`NameError` on the new names

- [x] **Step 3: Implement the three functions in `hb_download.py`**

`_http_get` builds `urllib.request.Request(url, headers={"User-Agent": _UA, "Accept": "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8", "Accept-Language": "en-US,en;q=0.9", "Cookie": cookie})`, opens with `timeout=30`, and returns `resp.read().decode("utf-8", "replace")`. `fetch_library` returns `[Bundle(name=json.loads('"' + t + '"'), key=k, files=[]) for k, t in _ITEM_RE.findall(_http_get(_LIBRARY_URL, cookie))]` — the `json.loads` decodes the `\u0026` and `\"` escapes the flight data uses in titles. `fill_counts` returns `replace(bundle, files=counts_from_html(_http_get(_LIBRARY_URL + "/" + bundle.key, cookie)))`.

- [x] **Step 4: Run test to verify it passes**

Run: `python3 -m unittest tests.test_hb_download.TestFetchLayer -q`
Expected: PASS (4 tests)

- [x] **Step 5: Commit**

```bash
git add hb_download.py tests/test_hb_download.py
git commit -m "feat: fetch library index and bundle detail counts over HTTP"
```

---

### Task 3: Manifest cache — `save_manifest`, `load_manifest`, default path

**Files:**
- Modify: `hb_download.py` (add `import json`, `DEFAULT_MANIFEST_FILE`, two functions)
- Test: `tests/test_hb_download.py` (new test class)

**Interfaces:**
- Produces:
  - `DEFAULT_MANIFEST_FILE = os.path.expanduser("~/.config/humblebundle/manifest.json")`
  - `save_manifest(path: str, bundles: list[Bundle]) -> None` — write JSON list of `{"name", "key", "files": [{"fmt", "size_mb"}]}`.
  - `load_manifest(path: str) -> list[Bundle]` — read and rebuild `Bundle`/`FileEntry` objects.

- [x] **Step 1: Write the failing test**

```python
class TestManifest(unittest.TestCase):
    def test_save_load_roundtrip(self):
        bundles = [Bundle("Math", "11111111-2222-3333-4444-555555555555",
                          [FileEntry("PDF", 11.8), FileEntry("EPUB", 8.6)])]
        with tempfile.TemporaryDirectory() as d:
            p = os.path.join(d, "manifest.json")
            save_manifest(p, bundles)
            loaded = load_manifest(p)
        self.assertEqual(loaded[0].name, "Math")
        self.assertEqual(loaded[0].key, bundles[0].key)
        self.assertEqual(expected_counts(loaded[0]), {"PDF": 1, "EPUB": 1})

    def test_manifest_contains_no_cookie(self):
        with tempfile.TemporaryDirectory() as d:
            p = os.path.join(d, "manifest.json")
            save_manifest(p, [Bundle("n", "k", [])])
            self.assertNotIn("ory_session_", open(p).read())
```

- [x] **Step 2: Run test to verify it fails**

Run: `python3 -m unittest tests.test_hb_download.TestManifest -q`
Expected: FAIL with `NameError` on `save_manifest`

- [x] **Step 3: Implement both functions in `hb_download.py`**

`save_manifest` writes `json.dump([{"name": b.name, "key": b.key, "files": [{"fmt": f.fmt, "size_mb": f.size_mb} for f in b.files]} for b in bundles], fh)`. `load_manifest` reads and reconstructs. Use `default=str` is not needed; floats and strings serialize directly.

- [x] **Step 4: Run test to verify it passes**

Run: `python3 -m unittest tests.test_hb_download.TestManifest -q`
Expected: PASS (2 tests)

- [x] **Step 5: Commit**

```bash
git add hb_download.py tests/test_hb_download.py
git commit -m "feat: JSON manifest cache save/load"
```

---

### Task 4: Rewire `main` — `--refresh`, offline `--dry-run`, `--bundle` by name, manifest arg

**Files:**
- Modify: `hb_download.py` (replace `main` argument parsing and control flow)
- Test: `tests/test_hb_download.py` (rewrite `TestMain` to be snapshot-independent)

**Interfaces:**
- Consumes: `get_cookie`, `ensure_humble_cli`, `run_download`, `verify_bundle`, `expected_counts`, `fetch_library`, `fill_counts`, `save_manifest`, `load_manifest`, `DEFAULT_MANIFEST_FILE` (Tasks 1-3).
- Produces: `main(argv: list[str]) -> int` with new flags `--manifest` (default `DEFAULT_MANIFEST_FILE`) and `--refresh`.

Control flow to implement, in order:

1. `args = ap.parse_args(argv)`.
2. If `args.refresh`: `cookie = get_cookie(...)`; `bundles = [fill_counts(cookie, b) for b in fetch_library(cookie)]`; if empty, print `error: library fetch returned no bundles (cookie expired?)` and `return 2`; `save_manifest(args.manifest, bundles)`; print `refreshed N bundles -> <path>`; `return 0`.
3. If `not os.path.exists(args.manifest)`: print `error: no manifest at <path>. Run --refresh first.`; `return 2`.
4. `bundles = load_manifest(args.manifest)`.
5. `--bundle` filter: exact `b.key == args.bundle` wins; else case-insensitive `args.bundle.lower() in b.name.lower()`; zero matches → exit 2 `bundle '<x>' not found`; more than one → exit 2 listing names.
6. Parse `formats` (as today).
7. `--dry-run`: print the plan (as today) and `return 0` — **before** any cookie resolution.
8. `cookie = get_cookie(...)`; `ensure_humble_cli()`; auth; download loop (as today), but skip a bundle whose `b.files` is empty (a keys-only purchase) with `print(f"{b.name}: no downloadable files; skipped")` and `continue`, before `os.makedirs`.

- [x] **Step 1: Rewrite `TestMain` (delete snapshot-dependent tests, add these)**

```python
KEY = "11111111-2222-3333-4444-555555555555"

class TestMain(unittest.TestCase):
    def _manifest(self, d, bundles):
        p = os.path.join(d, "manifest.json")
        save_manifest(p, bundles)
        return p

    def test_refresh_writes_manifest(self):
        with mock.patch("hb_download.fetch_library",
                        return_value=[Bundle("Math", KEY, [])]) as fl, \
             mock.patch("hb_download.fill_counts",
                        return_value=Bundle("Math", KEY, [FileEntry("PDF", 1.0)])) as fc:
            with tempfile.TemporaryDirectory() as d:
                p = os.path.join(d, "manifest.json")
                rc = main(["--refresh", "--cookie", "ory_session_a=B", "--manifest", p])
        self.assertEqual(rc, 0)
        fl.assert_called_once_with("ory_session_a=B")
        fc.assert_called_once()
        self.assertEqual(expected_counts(load_manifest(p)[0]), {"PDF": 1})

    def test_dry_run_offline_without_cookie(self):
        # The fix target: dry-run must not require a cookie or network.
        with mock.patch.dict(os.environ, {}, clear=True):
            with mock.patch("hb_download.DEFAULT_COOKIE_FILE", "/nonexistent/cookie"):
                with tempfile.TemporaryDirectory() as d:
                    p = self._manifest(d, [Bundle("Math", KEY, [FileEntry("PDF", 1.0)])])
                    buf = io.StringIO()
                    with contextlib.redirect_stdout(buf):
                        rc = main(["--dry-run", "--manifest", p])
        self.assertEqual(rc, 0)
        self.assertIn("Math", buf.getvalue())

    def test_missing_manifest_exits_2(self):
        buf = io.StringIO()
        with contextlib.redirect_stdout(buf):
            rc = main(["--dry-run", "--manifest", "/nonexistent/manifest.json"])
        self.assertEqual(rc, 2)
        self.assertIn("--refresh", buf.getvalue())

    def test_bundle_by_name_substring(self):
        with tempfile.TemporaryDirectory() as d:
            p = self._manifest(d, [
                Bundle("Image Comics in the '10s", KEY, [FileEntry("PDF", 1.0)]),
                Bundle("Other Bundle", "99999999-9999-4999-8999-999999999999", [])])
            buf = io.StringIO()
            with contextlib.redirect_stdout(buf):
                rc = main(["--bundle", "10s", "--dry-run", "--manifest", p])
        self.assertEqual(rc, 0)
        self.assertIn("Image Comics in the '10s", buf.getvalue())
        self.assertNotIn("Other Bundle", buf.getvalue())

    def test_bundle_unknown_exits_2(self):
        with tempfile.TemporaryDirectory() as d:
            p = self._manifest(d, [Bundle("Math", KEY, [])])
            rc = main(["--bundle", "zzz", "--dry-run", "--manifest", p])
        self.assertEqual(rc, 2)

    def test_refresh_empty_library_exits_2(self):
        with mock.patch("hb_download.fetch_library", return_value=[]):
            rc = main(["--refresh", "--cookie", "ory_session_a=B",
                       "--manifest", "/tmp/m.json"])
        self.assertEqual(rc, 2)

    def test_normal_run_does_not_fetch_network(self):
        # R4: a normal run reads the cache, never the index/detail pages.
        with mock.patch("hb_download.get_cookie", return_value="ory_session_a=B"), \
             mock.patch("hb_download.ensure_humble_cli"), \
             mock.patch("hb_download.subprocess.run",
                        return_value=mock.Mock(returncode=0)), \
             mock.patch("hb_download.fetch_library") as fl:
            with tempfile.TemporaryDirectory() as d:
                p = self._manifest(d, [Bundle("Math", KEY, [])])  # keys-only: skipped
                rc = main(["--manifest", p])
        fl.assert_not_called()
        self.assertEqual(rc, 0)

    def test_keys_only_bundle_skipped(self):
        # Review Focus 1: a bundle with no files is skipped, not OK (0/0).
        with mock.patch("hb_download.get_cookie", return_value="ory_session_a=B"), \
             mock.patch("hb_download.ensure_humble_cli"), \
             mock.patch("hb_download.subprocess.run",
                        return_value=mock.Mock(returncode=0)) as run:
            with tempfile.TemporaryDirectory() as d:
                p = self._manifest(d, [Bundle("Games", KEY, [])])
                buf = io.StringIO()
                with contextlib.redirect_stdout(buf):
                    rc = main(["--manifest", p])
        self.assertEqual(rc, 0)
        self.assertIn("no downloadable files", buf.getvalue())
        self.assertFalse(any("download" in c.args[0] for c in run.call_args_list))

    def test_bundle_ambiguous_substring_exits_2(self):
        # Review Focus 4: a substring matching two bundles must error.
        with tempfile.TemporaryDirectory() as d:
            p = self._manifest(d, [
                Bundle("Humble Comics: A", KEY, []),
                Bundle("Humble Comics: B", "99999999-9999-4999-8999-999999999999", [])])
            buf = io.StringIO()
            with contextlib.redirect_stdout(buf):
                rc = main(["--bundle", "Comics", "--dry-run", "--manifest", p])
        self.assertEqual(rc, 2)
        self.assertIn("matches 2", buf.getvalue())

    def test_auth_failure_exits_2_without_leaking_cookie(self):
        # R8: keep the existing cookie-leak invariant.
        def fake_run(cmd, **kw):
            if "auth" in cmd:
                raise subprocess.CalledProcessError(1, cmd)
            return mock.Mock(returncode=0)
        with mock.patch("hb_download.get_cookie",
                        return_value="ory_session_a=SECRETCOOKIE"), \
             mock.patch("hb_download.ensure_humble_cli"), \
             mock.patch("hb_download.subprocess.run", side_effect=fake_run):
            with tempfile.TemporaryDirectory() as d:
                p = self._manifest(d, [Bundle("Math", KEY, [FileEntry("PDF", 1.0)])])
                buf = io.StringIO()
                with contextlib.redirect_stdout(buf):
                    rc = main(["--manifest", p])
        self.assertEqual(rc, 2)
        self.assertNotIn("SECRETCOOKIE", buf.getvalue())

    def test_failed_download_still_reports_counts(self):
        def fake_run(cmd, **kw):
            if "download" in cmd:
                raise subprocess.CalledProcessError(1, cmd)
            return mock.Mock(returncode=0)
        with mock.patch("hb_download.get_cookie", return_value="ory_session_a=B"), \
             mock.patch("hb_download.ensure_humble_cli"), \
             mock.patch("hb_download.subprocess.run", side_effect=fake_run):
            with tempfile.TemporaryDirectory() as d:
                p = self._manifest(d, [Bundle("Math", KEY,
                                              [FileEntry("PDF", 1.0), FileEntry("PDF", 2.0)])])
                buf = io.StringIO()
                with contextlib.redirect_stdout(buf):
                    rc = main(["--manifest", p])
        self.assertEqual(rc, 1)
        self.assertIn("FAILED", buf.getvalue())
        self.assertIn("MISSING 2", buf.getvalue())

    def test_formats_flag_limits_expected_counts(self):
        def fake_run(cmd, **kw):
            if "download" in cmd:
                for i in range(2):
                    with open(os.path.join(kw["cwd"], f"book{i}.pdf"), "w") as f:
                        f.write("x")
            return mock.Mock(returncode=0)
        with mock.patch("hb_download.get_cookie", return_value="ory_session_a=B"), \
             mock.patch("hb_download.ensure_humble_cli"), \
             mock.patch("hb_download.subprocess.run", side_effect=fake_run):
            with tempfile.TemporaryDirectory() as d:
                p = self._manifest(d, [Bundle("Math", KEY,
                                              [FileEntry("PDF", 1.0), FileEntry("PDF", 2.0),
                                               FileEntry("EPUB", 3.0)])])
                buf = io.StringIO()
                with contextlib.redirect_stdout(buf):
                    rc = main(["--formats", "pdf", "--manifest", p])
        self.assertEqual(rc, 0)
        self.assertIn("OK (2/2)", buf.getvalue())
```

Also delete from the test file: `MHTML`, `HAS_SNAPSHOTS`, `_MATH`, `MATH_KEY`, `synth_mhtml`, and the classes `TestParseMhtml`, `TestParseMhtmlEdgeCases`, `TestManifestSynthetic`; update the module import line to import the new names. Keep `TestCookie`, `TestEnsureTool`, `TestVerify`, `TestRunDownload`, `TestVerifyZeroByte` but replace `MATH_KEY` in `TestRunDownload` with `KEY`.

- [x] **Step 2: Run the suite to verify failures**

Run: `python3 -m unittest discover -s tests -q`
Expected: FAIL — `TestMain` methods error on the old `main` behavior (dry-run demands a cookie, no `--refresh`/`--manifest`).

- [x] **Step 3: Implement the new `main` control flow in `hb_download.py`**

Add `--manifest` and `--refresh` arguments; implement the eight-step flow above. Keep `get_cookie`, `ensure_humble_cli`, `run_download`, and `verify_bundle` unchanged.

- [x] **Step 4: Run the suite to verify it passes**

Run: `python3 -m unittest discover -s tests -q`
Expected: PASS with zero snapshots (roughly 20 tests; no skips).

- [x] **Step 5: Commit**

```bash
git add hb_download.py tests/test_hb_download.py
git commit -m "feat: main uses cached manifest; --refresh, offline dry-run, --bundle by name"
```

---

### Task 5: Remove dead MHTML code

**Files:**
- Modify: `hb_download.py` (delete `parse_mhtml`, `_split_mhtml`, `_html_part`, old `load_manifest`, and the `mhtml_dir` line; update the module docstring)
- Modify: `tests/test_hb_download.py` (remove any remaining `parse_mhtml`/`load_manifest` imports already covered in Task 4)

**Interfaces:**
- Produces: no remaining `*.mhtml` input path; the module imports `quopri` and `glob` are removed if now unused.

- [x] **Step 1: Verify no references remain**

Run: `grep -rn "parse_mhtml\|_split_mhtml\|_html_part\|quopri\|glob\|mhtml_dir" hb_download.py tests/`
Expected: only the deletion targets; after editing, zero matches in `hb_download.py`.

- [x] **Step 2: Delete the dead code and unused imports**

Remove `parse_mhtml`, `_split_mhtml`, `_html_part`, the `glob.glob`-based `load_manifest`, the `mhtml_dir = ...` line in `main`, and the `import glob`, `import quopri` lines. Rewrite the module docstring to describe the cookie-driven fetch (reference the new spec path).

- [x] **Step 3: Run the full suite**

Run: `python3 -m unittest discover -s tests -q`
Expected: PASS with zero snapshots.

- [x] **Step 4: Commit**

```bash
git add hb_download.py tests/test_hb_download.py
git commit -m "refactor: drop MHTML snapshot parsing"
```

---

### Task 6: Update docs (README, AGENTS.md, HANDOFF)

**Files:**
- Modify: `README.md` (Setup + Use sections)
- Modify: `AGENTS.md` (retire the `.mhtml`-as-manifest facts; record the fetch/cache facts)
- Modify: `HANDOFF.md` (replace the snapshot-based Task 1 with the new workflow)

**Interfaces:**
- None (docs only). Must not commit any real uuid, cookie, or account email.

- [x] **Step 1: Rewrite README "How it works" and "Setup"/"Use"**

New flow: save only the cookie; `python3 hb_download.py --refresh` builds the manifest; `python3 hb_download.py` downloads+verifies; `--dry-run` is offline. Remove the `.mhtml` saving instructions and the "snapshot next to the script" sentence.

- [x] **Step 2: Update AGENTS.md**

Replace the "MHTML parsing details" and "What this repo is" sections with: the index URL and `bundleItems`/`subTitle` regex fact; the detail-page `FMT (N MB)` tokens fact; the `~/.config/humblebundle/manifest.json` location; the per-fetch flakiness note now applied to `--refresh`. Keep the cookie-leak and serial ToS invariants.

- [x] **Step 3: Update HANDOFF.md**

Replace "Task 1 — New purchase end-to-end test" with a `--refresh`-based recipe (run `--refresh`, then `--dry-run`, then download). Note the five new bundles the index now shows. Record the title-continuity check (compare index titles to old snapshot stems).

- [x] **Step 4: Verify no secrets staged**

Run: `grep -rE "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|ory_session_[A-Za-z0-9]{6,}=" --exclude='*.mhtml' README.md AGENTS.md HANDOFF.md`
Expected: no matches.

- [x] **Step 5: Commit**

```bash
git add README.md AGENTS.md HANDOFF.md
git commit -m "docs: cookie-driven library fetch workflow"
```

---

## Final verification (after all tasks)

- [x] `python3 -m unittest discover -s tests -q` — PASS with zero snapshots.
- [x] `python3 hb_download.py --dry-run` (no cookie) — prints the plan from the cache, exit 0.
- [x] `python3 hb_download.py --refresh` — rebuilds `~/.config/humblebundle/manifest.json` from the live library; confirm 14 bundles appear and the counts for Math read `PDF 19 / EPUB 18`.
- [x] `python3 hb_download.py` — downloads the five new bundles and verifies existing ones (old folders re-used if titles match the old stems).
