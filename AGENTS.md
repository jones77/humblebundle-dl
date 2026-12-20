# AGENTS.md — working notes for AI agents and humans

This file records what was learned building and running this tool. Most
of it is live evidence about Humble's site and humble-cli; the Go
source carries its own design comments, but not these facts. Read it
before changing the code, the tests, or the workflow.

## What this repo is

`hbdl`, a Go program (module `humblebundle-dl`, command `hbdl`) that
orchestrates the unchanged Go CLI
[smbl64/humble-cli](https://github.com/smbl64/humble-cli) and keeps a
file-level record. hbdl adds: a cookie-driven library fetch
(`--refresh`) with a manifest v2 cache, cookie resolution, per-bundle
output layout, a derived record (expected files minus files on disk),
and a re-run-safe flow. It deliberately does not reimplement Humble
auth or URL signing, and it never downloads a file itself — every
transfer belongs to one humble-cli call per product.

- Go stdlib only. No third-party modules (design decision — keep it
  that way: `net/http`, `encoding/json`, `os/exec`, `regexp`).
- Build: `go build ./cmd/hbdl`. Gate: `go build ./... && go vet ./...
  && go test ./...` (48 tests; strict RED→GREEN TDD was the rule for
  the whole port).
- Linux, Go 1.27. Live-verified 2026-12-19 against humble-cli at v2
  commit `8980443` with `patches/0001-*.patch` applied: `--refresh`
  rebuilt 14 bundles, an `-i` probe landed the manifest-expected file
  at the byte-exact size, and `--status` read the real download tree.

## Hard-won facts about the Humble site (Nov 2026 rebuild)

- Humble removed its JSON API (`/api/v1/user/order`) in Nov 2026. Login
  moved to Ory Kratos at `auth.humblebundle.com`. The session cookie is
  `ory_session_<suffix>` (suffix is per-deployment, HttpOnly, ~400
  chars). `document.cookie` cannot read it — use DevTools
  Application/Network panels.
- Tools using the old `_simpleauth_sess` cookie are dead. `humble-cli
  auth` accepts a bare value for that reason and silently sends the
  legacy name — always pass the full `name=value` pair. `ResolveCookie`
  rejects a bare value and a foreign cookie name; keep that.
- Library URLs are `https://www.humblebundle.com/home/library/<uuid>`.
  The uuid is **per user, per purchase** — not a product id, and
  different for two users who bought the same bundle. Never publish
  real uuids.
- Library pages are Next.js RSC pages: data rides in
  `self.__next_f.push(...)` script rows. Observed: the payload varies
  per fetch — even product membership. Treat any single fetch as flaky
  input, and design for re-run, not retry-perfect once.
- Download URLs are signed at click time by a server action
  (`getSignedUrlsForEntitlements`); its id changes with each deploy.
  humble-cli discovers it from the page's JS chunks at runtime
  (`createServerReference("<40-64 hex>", ...)` regex). If the site
  layout changes, update humble-cli first — do not move signing logic
  into this repo.
- The fetched pages contain **no** download URLs. `--refresh` builds
  the manifest, never fetches files. That is why hbdl orchestrates
  humble-cli instead of parsing URLs out.

## Hard-won facts about humble-cli

- It persists the cookie to `~/.humble-cli-key` (mode 0600) on `auth`;
  every later command reads it from there. hbdl runs `auth` once per
  normal run.
- **Never print the argv of the auth call.** It carries the live
  cookie. `Auth` returns fixed copy on any failure, and `runNormal`
  prints that copy only. `TestRunAuthFailureNoCookieLeak` enforces the
  rule; keep it passing.
- There is no `--out`/`-o` flag. It writes under its process cwd.
  Without `-c` it nests `<BundleHumanName>/<ProductHumanName>/<file>`.
  With `-c` (cur-dir): `<ProductHumanName>/<file>`. hbdl uses `-c` and
  sets cwd to a per-bundle folder named from the sanitized bundle title
  (the index title with `:` replaced by `_`). Do not "simplify" this by
  dropping `-c`: hbdl must own the folder name so verification and
  folder continuity stay deterministic.
- The saved filename is the last path segment of the signed URL, so
  real extensions (`.pdf`, `.cbz`, ...) survive. Live probe
  (2026-12-19): that name equals the manifest's file name, byte-exact.
  This holds even for Humble's own quirk — the "Classic Computer
  Science Problems in Python" product carries
  `classiccomputerscienceproblemsinjava.pdf`, and the disk file matched
  by name anyway. Name-based verification rests on this.
- Format filtering (`-f`) is case-insensitive at both the product level
  (`StrVectorsIntersect` lowercases) and the item level. Lowercase
  names are fine from `--formats`.
- Skip/resume is the tool's job: a local file whose size >= server
  `Content-Length` is skipped, a smaller one resumes via HTTP Range,
  and a stale partial (416) is deleted and restarted. hbdl adds no skip
  logic of its own; it only rescans the folder.
- Pre-patch: one hard download failure fails the whole call. With the
  patch, still-unsigned files are skipped with a `Skipping ...` line
  and the call continues. Either way: hbdl records the missing files,
  and a re-run converges, because the missing entries vary per page
  render.
- A product page can return an empty signed map
  (`"signedUrls":{"<name>":{}}`) with a future `expiresAt`: the site
  itself refuses to sign those files, so no client can fetch them.
  Verified 2026-12-19 on two Image '10s products (holds can lift within
  a day or two — re-run to catch the lift; otherwise use Humble's
  "Email links" option or support). A whole bundle can be held the same
  way: "European Comics Showcase by Ablaze and NBM" returned "no
  signed URL offered" for all 39 products on 2026-12-19.
- `--version` prints `dev` when installed from source via `go install
  ./cmd/humble-cli`; the release tag injection only runs in the tagged
  build path. `CheckTool` requires `--version` to exit 0, and `dev`
  does. Not a problem; do not "fix" version detection on it.

## Manifest and parse details (why the code looks the way it does)

- Input is the session cookie only. `--refresh` GETs
  `https://www.humblebundle.com/home/library` (the bundle list) plus
  each `/home/library/<uuid>` detail page, then writes
  `~/.config/humblebundle/manifest.json`:
  `{"version":2,"bundles":[...]}` — per bundle name (`:` -> `_`), key,
  products in payload order; per product name, `item` number, files;
  per file name, fmt, and byte-exact `size_bytes`. Mode 0600, tmp file
  plus rename (no half-written window), outside the repo, and no
  cookie inside (the struct has no field for one).
- The manifest is personal data (uuids + purchase list). It lives
  outside the repo. A file at the path that is not the v2 shape —
  including the retired v1 array from the Python era — exits 2 with a
  `--refresh` hint. The decode is strict (`DisallowUnknownFields`), so
  a drifted shape rejects instead of silently dropping data.
- The detail page's `entitlements` payload is the file-tree source
  (probe-confirmed 2026-12-19): product entries sit in
  `entitlements.downloads[]`; each entry's files sit in its
  `downloads[].downloadStruct[]` rows — row `name` is the format,
  `url.web` is the file name, and `fileSize` is byte-exact bytes
  (9010728 renders as "8.6 MB" on the page). The old
  `FMT (N MB|GB)` count regex is gone; do not bring it back.
- Item numbering: the payload order of entries **with** downloadStruct
  content matches `humble-cli details` item numbers 1:1. Live-probed on
  Math for Programmers: 19 products, 37 files, items 1..19; an `-i 6`
  probe landed exactly the manifest-expected file at the byte-exact
  size. Key-tier entries and "No Content" entries carry no files and
  get no number. `-i` on hbdl's command line is that number.
- The index lists every purchase in its `bundleItems` flight data as
  `\"id\":\"<uuid>\",\"title\":\"...\",\"subTitle` rows. The title
  capture must not cross the `\",\"` field boundary: non-bundle
  id+title objects sit earlier in the page, and a naive capture
  bridges ~93 KB of flight rows into one garbage title (live evidence
  2026-12-19).
- Fetched titles carry `:`. The old snapshot stems and download folders
  have `_` there (Chrome Save-As made that substitution). The manifest
  keeps the `_` form so existing folders are detected, not
  re-downloaded.
- Per-fetch flakiness applies to `--refresh`: a bad render can drop a
  product's rows entirely, and a product with zero rows gets no call
  and looks complete. Re-run `--refresh`. Convergence by re-run is the
  design.

## Download and record details

- A normal run scans each bundle folder first. A complete product gets
  no call. An incomplete product gets exactly one call:
  `humble-cli download <key> -i <n> -c` plus one `-f <fmt>` per
  requested format, serially, with cwd set to the per-bundle folder.
- The disk is the truth. After every call — success or failure — the
  folder is rescanned. A call that lands nothing therefore reports
  MISSING, never OK.
- A failed call costs one product, not the bundle: the loop records
  the failure and moves on. The run still exits 1, even when every
  file landed.
- `-i` drift: humble-cli re-renders the product page at call time, and
  that render can number items differently from the manifest fetch.
  The rescan bounds the damage — a drifted call at worst re-selects a
  complete product, and humble-cli skips complete files by itself.
- Verification is name-based anywhere under the per-bundle folder: the
  payload carries no product-folder name, and humble-cli owns folder
  naming. Extra files cannot mask missing ones — a name match ignores
  extras by construction.
- Only byte-exact sizes gate completeness: the file on disk must reach
  `size_bytes`. A zero-byte file never counts (humble-cli creates the
  target before its first request, so a killed run leaves a 0-byte
  stub). A row without a usable size completes when a nonzero file of
  that name exists.
- `--formats` filters the rows first. A deliberate partial download
  must report OK, not MISSING.
- Keys-only purchases (a view with no files — e.g. Capcom Cup, the
  Godot courses, Earthsea) print `<name>: no downloadable files;
  skipped` by design. Do not turn that into an error.
- `--status` is offline: manifest plus disk only. No cookie, no
  network, no humble-cli check. It prints per bundle the done and total
  counts, then each remaining file by name. Exit 0 only when every
  selected bundle is complete.
- `--dry-run` is offline too: it prints the plan from the cache and
  returns 0.

## Invariants — breaking these is a bug

1. The cookie never enters git, logs, or printed error text. The argv
   of the auth call is never printed. `TestRunAuthFailureNoCookieLeak`
   enforces the message rule; keep it passing.
2. `*.mhtml` files are personal data (uuids + purchase list). They are
   git-ignored; treat any that remain as a personal archive. The
   manifest cache (`~/.config/humblebundle/manifest.json`) is personal
   data too (uuids + purchase list); it lives outside the repo. Tests
   must not hard-code any real bundle key — the suite uses synthetic
   uuids only.
3. Output goes outside the repo by default (`~/humblebundle-downloads`).
   Never let downloads land inside a git working tree.
4. Humble's ToS forbid faster-than-human automation. Keep every page
   fetch and every humble-cli call serial; no parallel bundle or file
   downloads.
5. Exit codes: 0 complete, 1 anything missing or failed (a failed
   product call fails the run even when every file lands), 2 setup
   errors (cookie, tool missing or broken — `--version` must exit 0 —
   manifest missing or not v2, unknown or ambiguous `--bundle`, empty
   `--formats`, flag parse errors, empty library fetch from an expired
   cookie). `--dry-run` and `--status` return without auth, cookie, tool
   check, or network (they read the cache, and `--status` also reads
   the disk).
6. Verification properties: extra files cannot mask missing ones;
   zero-byte files never count; only the formats the user requested
   via `--formats` are verified.

## Workflow recipes

Add a new purchase:

1. `hbdl --refresh` — fetch the live library into the cache. The index
   enumerates new purchases by itself.
2. `hbdl --status` — confirm the new bundle and its remaining files
   appear (offline).
3. `hbdl` — download per incomplete product; complete products get no
   call.
4. Re-run until `OK` for every bundle (per-file signature gaps vary per
   render, so repeats converge).

Rebuild the patched humble-cli:

```bash
git clone https://github.com/smbl64/humble-cli /tmp/humble-cli
cd /tmp/humble-cli && git checkout 8980443
git am <repo>/patches/0001-*.patch
go install ./cmd/humble-cli
```

Before a major update of upstream humble-cli, re-check whether the
partial-`signedUrls` fix landed upstream (search its issues for
"unsupported protocol scheme"); if so, drop the local patch and retest.

## Testing

```bash
go build ./... && go vet ./... && go test ./...
```

Must pass everywhere: 48 tests, 0 failures, 0 skips. The suite builds
synthetic flight-data fixtures, serves them from httptest servers, and
drives a fake humble-cli shim — no cookie, no network, no `.mhtml`
files, no live uuids. Test additions follow strict RED→GREEN: watch
each test fail before implementing.

Before pushing, scrub for personal data:

```bash
grep -rEn "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|ory_session_[A-Za-z0-9]{6,}=" --exclude='*.mhtml' --exclude-dir=__pycache__ .
```

Only the suite's synthetic test keys (`11111111-2222-3333-4444-555555555555`,
`99999999-9999-4999-8999-999999999999`) may appear — in
`internal/hbdl/parse_test.go` and in their copies under
`docs/superpowers/`. A placeholder like `ory_session_XXXXX=PASTE_VALUE`
is fine. A path such as `~/.config/humblebundle/cookie` is fine. Any
other uuid or cookie value is a leak.

## Known deferred items (not bugs to "discover")

- The index title capture refuses any escaped quote, so a live bundle
  title containing a page-level `\"` would silently drop that bundle
  from the index parse (the capture cannot bridge the `\",\"` field
  boundary). A naive loosening would reintroduce the ~93 KB
  flight-data bridging bug. Accepted boundary; leave it unless a real
  title ever hits it.
- Upstream the humble-cli patch (open action, deferred 2026-12-19):
  file an issue/PR on smbl64/humble-cli with `patches/0001-*.patch` and
  the partial-`signedUrls` repro. When merged, bump the tool, drop the
  local patch, and prune the patches/README "Required" wording.
