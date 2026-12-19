# Design: Cookie-driven library fetch (replace `.mhtml` snapshots)

Date: 2026-12-19

## Intent

The tool today takes Chrome "Save as Single File" `.mhtml` snapshots as its
manifest. Saving each snapshot by hand is the only manual step left, and the
files are heavy (~1.4 MB each) and parse-fragile.

A spike (2026-12-19) proved that a plain HTTP GET with the session cookie
returns everything the snapshots provided:

- `GET /home/library` returns the complete bundle list (uuid + title) in the
  page's Next.js flight data. No pagination, no client-side fetch.
- `GET /home/library/<uuid>` returns each bundle's file list server-rendered,
  with the same `PDF (11.8 MB)` size tokens the snapshots hold.

So the cookie becomes the only input. The `.mhtml` workflow goes away.

## Goals

- Replace the `.mhtml` snapshot input with a cookie-driven fetch.
- Keep download + verification (`OK (n/n)` / `MISSING n`) unchanged.
- Keep the tool stdlib-only, serial, and leak-safe.
- Pick up new purchases automatically (the index enumerates them).

## Non-goals

- No headless browser or MHTML downloader.
- No reimplementation of Humble auth or URL signing (humble-cli keeps that).
- No handling of the "Vault" tab (empty for this user) or Steam-key-only
  purchases beyond a graceful skip.

## Anti-goals

- The cookie must never reach git, logs, or exception text.
- Fetched pages (which contain the account email and uuids) must never be
  committed.
- `--dry-run` must not require a cookie or network (it does today — bug).

## Constraints

- Python 3 stdlib only (`urllib.request`, `json`). No pip dependencies.
- Serial and gentle, per Humble ToS.
- Linux; tested on Python 3.14.

## Approaches

### A. URL-list file, keys only
A text file of library URLs; extract keys; download; drop verification.
Rejected: loses the `OK/MISSING` safety net, which is the tool's purpose.

### B. Small manifest file maintained by hand
`name`, `key`, and counts in a tiny file instead of snapshots.
Rejected: still a manual step, and the counts still have to come from a
browser save or hand-editing. The spike shows a fetch can do it for free.

### C. Live fetch + frozen cache (chosen)
`--refresh` fetches the index then each detail page and writes a small cached
manifest. Normal runs and `--dry-run` read the cache only. This removes all
manual input while keeping verification deterministic despite the site's
per-fetch flakiness (the notes warn that even product membership varies
between fetches).

## Decisions

- **Input:** the session cookie only (existing `get_cookie` precedence chain).
- **Manifest cache:** `~/.config/humblebundle/manifest.json`, mode 0600,
  written by `--refresh`. It holds `{name, key, counts}` per bundle. It lives
  outside the repo, next to the cookie, so it never needs git-ignoring.
- **Enumeration:** parse `bundleItems` (id + title) from the index flight data.
- **Counts:** fetch `/home/library/<key>`, strip HTML tags, run the existing
  `_SIZE_RE`. The MHTML boundary split and quoted-printable decode go away;
  the key now comes from the URL, not `Snapshot-Content-Location`.
- **Output folder name:** the bundle title from the index. This matches the
  old snapshot stems (Chrome defaulted filenames to page titles), so existing
  download folders should line up. A rename re-downloads; accepted.
- **`--refresh`:** fetch index once, then each detail page once, serially.
- **Normal run / `--dry-run`:** read the cache only. Missing cache → exit 2
  with "run `--refresh` first".
- **`--bundle`:** match by name substring or by key (fixes the uuid-only quirk).
- **Fetch details:** `urllib.request` with a browser User-Agent and the cookie
  as a `Cookie` header. Redirects followed (default).
- **Bundles with no file tokens** (keys-only purchases): report and skip.

## Requirements

### R1: Bundle enumeration
The tool SHALL fetch `https://www.humblebundle.com/home/library` with the
session cookie and extract every bundle's uuid and title.

Acceptance test: given a valid cookie, `--refresh` finds 14 bundles, each key
matching the uuid shape and a non-empty title.

### R2: Per-bundle counts
For each bundle key, the tool SHALL fetch `/home/library/<key>` and extract
per-format counts from the `FMT (N MB)` tokens after tag-stripping.

Acceptance test: for the "Math for Programmers" bundle, counts are
`{"PDF": 19, "EPUB": 18}`.

### R3: Manifest cache
`--refresh` SHALL write `~/.config/humblebundle/manifest.json` with per-bundle
name, key, and counts, and SHALL NOT store the cookie.

Acceptance test: after `--refresh`, the file exists, parses as JSON, and no
`ory_session_` string appears in it.

### R4: Normal run reads the cache
A normal run SHALL download and verify from the cached manifest without
fetching the index or detail pages.

Acceptance test: with the network mocked to raise on any request, a normal run
against a populated cache still calls humble-cli and reports counts.

### R5: `--dry-run` is offline
`--dry-run` SHALL read the cache, print the plan, and exit 0 without a cookie
or network.

Acceptance test: `main(["--dry-run"])` with no cookie present and a populated
cache returns 0 (this test fails today; it is the fix target).

### R6: Missing manifest is actionable
When the cache is missing and a run needs it, the tool SHALL exit 2 and print
a hint to run `--refresh`.

### R7: `--bundle` by name or key
`--bundle` SHALL accept a case-insensitive substring of the title or an exact
key.

Acceptance test: `--bundle "10s"` selects the Image Comics '10s bundle;
`--bundle <key>` selects by key; an unknown value exits 2.

### R8: Cookie safety (carried over)
The cookie SHALL never appear in stdout, exception text, or committed files.

### R9: Verification unchanged
The download + verify flow and exit codes (0 verified, 1 missing, 2 setup)
SHALL behave as today, using cached counts.

## Risks

- **Site layout change** breaks the index/detail parse. Same fragility class
  as today's snapshot parser; accepted, and `--refresh` can be re-run.
- **Per-fetch flakiness** could undercount a bundle on a bad render, masking a
  truly missing file. Mitigated by `--refresh` re-fetching; the download loop
  already converges by re-running.
- **Title/folder rename** if the index title differs from an old snapshot
  stem would start a fresh download folder. Verify continuity during the plan.

## Open questions

- None blocking. Folder-name continuity is checked in the plan's first task.

## Left to the builder

- Exact regex for the flight-data `bundleItems` extraction (the spike used
  `\\"id\\":\\"<uuid>\\",\\"title\\":\\"...`).
- The shared `counts_from_html(html) -> dict` helper reused by `--refresh`.
