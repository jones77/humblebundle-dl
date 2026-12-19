# HANDOFF — state and next tasks (2026-12-19)

This file is transient state for whoever picks this repo up next (human or
agent). AGENTS.md holds the durable knowledge; this file holds "where we
stopped". Delete or replace the sections that go stale.

## Where things stand

- Input: the session cookie, not snapshots. `--refresh` builds
  `~/.config/humblebundle/manifest.json`; the live index lists 14 bundles
  (the 9 previously-known ones plus 5 new — see Task 1). The old `.mhtml`
  snapshots may still sit next to `hb_download.py`; they are a personal
  archive now, no longer the input.
- Downloads (state recorded before the 2026-12-19 fetch rework):
  `~/humblebundle-downloads/` — 1,422 files, ~206 GB.
- Verification (same recorded state): 8/9 then-known bundles report
  `OK (n/n)`.
- "Image Comics in the '10s" is `488/493`: 5 files (The Autumnlands Vol. 2
  x3, Descender Vol. 3: Singularities x2) sit under a site-side signing
  hold — Humble returns empty `signedUrls` maps for those products. See the
  AGENTS.md bullet on holds.
- Download pass run 2026-12-19 (after the docs task), exit code 1:
  - 8/9 existing bundles `OK (n/n)`, all re-detected in their old folders,
    zero files re-downloaded: Jinxworld 27/27, RPG Game Master 11/11,
    Math for Programmers 37/37, Image Comics Showcase 114/114, Judge
    Dredd 155/155, Love and Rockets 72/72, Front End Web Dev 51/51, Boys
    Versus The Girls 465/465.
  - "Image Comics in the '10s" still `488/493` — the known 5-file
    site-side signing hold.
  - NEW "European Comics Showcase by Ablaze and NBM": `0/39` — every
    product returned "no signed URL offered", a FULL site-side signing
    hold (same class as the '10s holds; re-run to catch the lift).
  - The four keys-only bundles (both Godot courses, Earthsea, Capcom Cup)
    printed "no downloadable files; skipped".
  - Exit 1 correctly reported the 44 missing held files (39 + 5).
- Tooling: humble-cli in `~/go/bin` is built from upstream `8980443` +
  `patches/0001-*.patch`. Rebuild recipe: patches/README.md.
- Cookie: `~/.config/humblebundle/cookie` (currently mode 664 — tighten to
  600). Origin repo: private Bitbucket `jones77/scratch` under
  `humblebundle/` + `docs/superpowers/plans/` (plan, runbook, 9 commits;
  its master was intentionally left unpushed to Bitbucket).

## Task 1 — New purchase flow (cookie-driven; live check done 2026-12-19)

The `.mhtml` step is gone. The cookie is the only input. Recipe for any new
purchase:

1. `python3 hb_download.py --refresh` — fetch the live library into
   `~/.config/humblebundle/manifest.json`. The index enumerates new
   purchases by itself.
2. `python3 hb_download.py --dry-run` — confirm the bundle list and
   per-format counts (offline).
3. `python3 hb_download.py` — downloads; old bundles skip.
4. Re-run until every line reads `OK`, then update the "Where things stand"
   counts above.

Live results from the 2026-12-19 refresh (confirmed):

- The index lists 14 bundles: the 9 previously-known ones plus 5 new.
- New and downloadable: "Humble Comics Bundle: European Comics Showcase by
  Ablaze and NBM" (39 PDFs).
- Keys-only (no size tokens on the detail page; skipped by design):
  "Learn To Make Games in Godot 4 by GameDev.tv 2025", "Humble Book Bundle:
  A Wizard of Earthsea and More by Ursula K. Le Guin" (its page shows a
  "Key Downloads" section and zero size tokens, stable across two
  fetches), "Learn Godot 4.3: Complete Course Bundle", "Capcom Cup:
  Fighters & Arcade Classics Pack".
- Folder-name continuity: all 9 existing download folders match the
  fetched titles exactly after the tool's `:` -> `_` sanitization
  (Chrome's Save-As had made the same substitution in the old snapshot
  filenames). Confirmed by the 2026-12-19 download pass: it re-verified
  all 9 existing bundles inside their old folders, humble-cli skipping
  every file with "Nothing to do. File already exists." — zero files
  re-downloaded.
- Math for Programmers counts read PDF 19 / EPUB 18 from the live detail
  page.

## Task 2 — Chase the 5 held files

Periodically (once a day or two):

    python3 hb_download.py --bundle "10s"

`--bundle` takes a case-insensitive name substring now; the old embedded
`load_manifest` snippet went away with the MHTML parser. Expect `MISSING 5`
to shrink on some pass. If still `MISSING 5` after a week: try Humble's
"Email links" download type in the browser, then support. When complete,
record totals here and close.

## Task 3 — Upstream the humble-cli patch

File an issue/PR on smbl64/humble-cli with `patches/0001-*.patch` and the
repro (bundle page with a partial `signedUrls` product map -> relative-URL
GET -> whole-bundle abort). Watch it; when merged/released, bump the tool,
drop the local patch, and prune the patches/README "Required" wording.

## Task 4 — Optional polish (review minors, deferred 2026-12-19)

Each is small; TDD them (watch each test fail first):

- `ensure_humble_cli`: also treat a non-zero `--version` exit as "tool
  unusable" (actionable message, exit 2).
- Size regex: accept only `[0-9]+(\.[0-9]+)?` or guard `float()` so a
  degenerate token cannot crash a whole run.
- Test pin still open: two bundles under one `--out` root count
  independently. (The `--bundle` error pins landed: unknown and ambiguous
  values exit 2.)
- Parser hardening (only if a fetched page ever miscounts): drop
  `<script>`/`<style>` text before regexing.

## Housekeeping for the next session

- Run the suite before and after any change:
  `python3 -m unittest discover -s tests -q` (must stay green: 37 tests,
  0 skips; the suite needs no snapshots and no cookie).
- Never commit `.mhtml` files, the manifest cache, real bundle keys, cookie
  values, or absolute paths that identify the owner. Scrub with
  `grep -rE "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|ory_session_[A-Za-z0-9]{6,}=" --exclude='*.mhtml' .` before pushing (placeholder strings like `ory_session_XXXXX=PASTE_VALUE` are fine; the cookie-file path is not).
- The patched binary is host state, not repo state: a new machine needs the
  patches/README rebuild before first run.
