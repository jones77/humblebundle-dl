# AGENTS.md — working notes for AI agents and humans

This file records what was learned building and running this tool. None of it
is inferable from the script source. Read it before changing the script, the
tests, or the workflow.

## What this repo is

A thin Python wrapper around the Go CLI
[smbl64/humble-cli](https://github.com/smbl64/humble-cli). The wrapper adds:
a cookie-driven library fetch (`--refresh`) with a manifest cache, cookie
resolution, per-bundle output layout, verification, and a re-run-safe flow.
It deliberately does not reimplement Humble auth or URL signing.

- Python 3 stdlib only. No pip dependencies (design decision — keep it that
  way; `urllib.request`, `json`, `subprocess`, `unittest`).
- Linux. Tested on Python 3.14, `go install` humble-cli at v2 commit
  `8980443` with `patches/0001-*.patch` applied.

## Hard-won facts about the Humble site (Nov 2026 rebuild)

- Humble removed its JSON API (`/api/v1/user/order`) in Nov 2026. Login moved
  to Ory Kratos at `auth.humblebundle.com`. The session cookie is
  `ory_session_<suffix>` (suffix is per-deployment, HttpOnly, ~400 chars).
  `document.cookie` cannot read it — use DevTools Application/Network panels.
- Tools using the old `_simpleauth_sess` cookie are dead. `humble-cli auth`
  accepts a bare value for that reason and silently sends the legacy name —
  always pass the full `name=value` pair. `get_cookie` enforces this; keep it.
- Library URLs are `https://www.humblebundle.com/home/library/<uuid>`.
  The uuid is **per user, per purchase** — not a product id, and different
  for two users who bought the same bundle. Never publish real uuids.
- Library pages are Next.js RSC pages: data rides in
  `self.__next_f.push(...)` script rows. Observed: the payload varies per
  fetch — even product membership. Treat any single fetch as flaky input,
  and design for re-run, not retry-perfect once.
- Download URLs are signed at click time by a server action
  (`getSignedUrlsForEntitlements`); its id changes with each deploy.
  humble-cli discovers it from the page's JS chunks at runtime
  (`createServerReference("<40-64 hex>", ...)` regex). If the site layout
  changes, update humble-cli first — do not move signing logic into this
  wrapper.
- The fetched pages contain **no** download URLs. `--refresh` builds the
  manifest, never fetches files. That is why the wrapper orchestrates
  humble-cli instead of parsing URLs out.

## Hard-won facts about humble-cli

- It persists the cookie to `~/.humble-cli-key` (mode 0600) on `auth`;
  every later command reads it from there. The wrapper runs `auth` once.
- **Never let `subprocess.CalledProcessError` from the auth call propagate or
  print.** Its message contains the full argv, i.e. the live cookie. The
  `main()` auth path catches it and prints a cookie-free message; keep that.
- There is no `--out`/`-o` flag. It writes under its process cwd.
  Default: `<BundleHumanName>/<ProductHumanName>/<file>`. With `-c`
  (cur-dir): `<ProductHumanName>/<file>`. The wrapper uses `-c` and sets cwd
  to a per-bundle folder named from the sanitized bundle title (the index
  title with `:` replaced by `_`). Do not "simplify" this by dropping `-c`:
  the wrapper must own the folder name so verification and folder continuity
  stay deterministic.
- The saved filename is the last path segment of the signed URL, so real
  extensions (`.pdf`, `.cbz`, ...) survive. Verification counts by extension.
- Format filtering (`-f`) is case-insensitive at both the product level
  (`StrVectorsIntersect` lowercases) and the item level. Lowercase names are
  fine from `--formats`.
- Skip/resume is the tool's job: a local file whose size >= server
  `Content-Length` is skipped ("Nothing to do. File already exists."), a
  smaller one resumes via HTTP Range, and a stale partial (416) is deleted
  and restarted. The wrapper must not add its own skip logic.
- Pre-patch: one hard download failure aborts the whole bundle. With the
  patch, still-unsigned files are skipped with a `Skipping ...` line and the
  bundle continues. Either way: re-running converges because the missing
  entries vary per page render.
- A product page can return an empty signed map (`"signedUrls":{"<name>":{}}`)
  with a future `expiresAt`: the site itself refuses to sign those files, so
  no client can fetch them. Verified 2026-12-19 on two Image '10s products
  (holds can lift within a day or two — re-run to catch the lift; otherwise
  use Humble's "Email links" option or support). A whole bundle can be held
  the same way: "European Comics Showcase by Ablaze and NBM" returned "no
  signed URL offered" for all 39 products on 2026-12-19.

- `--version` prints `dev` when installed from source via `go install
  ./cmd/humble-cli`; the release tag injection only runs in the tagged
  build path. Not a problem; do not "fix" version detection on it.

## Fetch and manifest details (why the code looks odd)

- Input is the session cookie only. `--refresh` GETs
  `https://www.humblebundle.com/home/library` (the bundle list) plus each
  `/home/library/<uuid>` detail page, then writes
  `~/.config/humblebundle/manifest.json` (JSON: name/key/files per bundle,
  mode 0600, no cookie inside). Normal runs and offline `--dry-run` read
  that cache; a missing cache exits 2 with a "run `--refresh`" hint.
- The index lists every purchase in its `bundleItems` flight data as
  `\"id\":\"<uuid>\",\"title\":\"...\",\"subTitle` rows. The title capture
  must not cross the `\",\"` field boundary: non-bundle id+title objects
  sit earlier in the page, and a naive capture bridges ~93 KB of flight
  rows and crashes `json.loads` (live evidence 2026-12-19).
- Fetched titles carry `:`. The old snapshot stems and download folders
  have `_` there (Chrome Save-As made that substitution). `fetch_library`
  replaces `:` with `_` so existing folders are detected, not re-downloaded.
- Per-fetch flakiness (previously a snapshot-parser note) now applies to
  `--refresh`: a bad render can undercount a bundle; re-run `--refresh`.
- The old MHTML machinery (boundary split, quoted-printable decode) is
  gone. Counts come from `counts_from_html` on the fetched detail page:
  strip tags, collapse whitespace, run the `FMT (N MB|GB)` regex.
- The page also contains "Select download type EPUB" text without a size —
  the `(N[.N] MB|GB)` requirement is what keeps those out of counts.
- GB sizes exist; they convert x1024 to MB (`size_mb` is always megabytes).
- Keys-only purchases (a detail page with no size tokens — e.g. Capcom
  Cup, the Godot courses, Earthsea) print
  `<name>: no downloadable files; skipped` by design. Do not turn that
  into an error.

## Invariants — breaking these is a bug

1. The cookie never enters git, logs, or printed exception text. Test
   `test_auth_failure_exits_2_without_leaking_cookie` enforces the message
   rule; keep it passing.
2. `*.mhtml` files are personal data (uuids + purchase list). They are
   git-ignored and no longer the input; treat any that remain as a
   personal archive. The manifest cache
   (`~/.config/humblebundle/manifest.json`) is personal data too (uuids +
   purchase list); it lives outside the repo. Tests must not hard-code any
   real bundle key — the suite uses a synthetic uuid (`KEY` in the tests).
3. Output goes outside the repo by default (`~/humblebundle-downloads`).
   Never let downloads land inside a git working tree.
4. Humble's ToS forbid faster-than-human automation. Keep humble-cli serial
   defaults; no parallel bundle or file downloads.
5. Exit codes: 0 fully verified, 1 anything missing/failed, 2 setup errors
   (cookie, tool, bad `--formats`, missing manifest — hint: run
   `--refresh` — empty library fetch from an expired cookie, unknown or
   ambiguous `--bundle`). `--dry-run` returns 0 without auth, cookie, tool
   check, or network (it reads the cache only).
6. Verification caps found at expected per format
   (`min(found, expected)`): extra files must not mask missing ones.
   Verification considers only the formats the user requested via
   `--formats`: a deliberate partial download must report OK, not MISSING.

## Workflow recipes

Add a new purchase:

1. `python3 hb_download.py --refresh` — fetch the live library into the
   cache. The index enumerates new purchases by itself.
2. `python3 hb_download.py --dry-run` — confirm the new bundle and its
   per-format counts appear (offline).
3. `python3 hb_download.py` — downloads; already-present files skip.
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
python3 -m unittest discover -s tests -q
```

Must pass everywhere: 37 tests, 0 failures, 0 skips. No snapshot-dependent
tests remain; the suite builds synthetic fixtures and needs no cookie, no
network, and no `.mhtml` files. Test additions follow strict RED→GREEN: watch
each test fail before implementing.

Before pushing, scrub for personal data:

```bash
grep -rEn "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|ory_session_[A-Za-z0-9]{6,}=" --exclude='*.mhtml' --exclude-dir=__pycache__ .
```

Only the suite's synthetic test keys (`11111111-2222-3333-4444-555555555555`,
`99999999-9999-4999-8999-999999999999`) and their copies in the plan doc may
appear. Placeholder strings like `ory_session_XXXXX=PASTE_VALUE` are fine;
the cookie-file path is not. Anything else is a leak.

## Known deferred items (not bugs to "discover")

- `ensure_humble_cli` reacts only to a missing binary, not to a broken one
  that exits non-zero on `--version`.
- The size regex accepts degenerate tokens like `(1.2.3 MB)`;
  `float()` would crash on one.
- Tag-stripping keeps `<script>` text; a page revision embedding a literal
  "PDF (12 MB)" string in JS would inflate counts. Dropping
  `<script>`/`<style>` text before regexing is the fix if this ever bites.
- Per-file size verification was cut from v1; counts are per format only.
- The index title capture refuses any escaped quote, so a live bundle
  title containing a page-level `\"` would silently drop that bundle from
  the index parse (the capture cannot bridge the `\",\"` field boundary).
  A naive loosening would reintroduce the ~93 KB flight-data bridging
  bug. Accepted boundary; leave it unless a real title ever hits it.
- Test pin: two bundles under one `--out` root count independently; no
  test covers the pair yet.
- Upstream the humble-cli patch (open action, deferred 2026-12-19): file
  an issue/PR on smbl64/humble-cli with `patches/0001-*.patch` and the
  partial-`signedUrls` repro. When merged, bump the tool, drop the local
  patch, and prune the patches/README "Required" wording.
