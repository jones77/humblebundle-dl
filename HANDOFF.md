# HANDOFF — state and next tasks (2026-12-19)

This file is transient state for whoever picks this repo up next (human or
agent). AGENTS.md holds the durable knowledge; this file holds "where we
stopped". Delete or replace the sections that go stale.

## Where things stand

- Library: 9 `.mhtml` snapshots live next to `hb_download.py` (git-ignored).
- Downloads: `~/humblebundle-downloads/` — 1,422 files, ~206 GB.
- Verification: 8/9 bundles report `OK (n/n)`.
- "Image Comics in the '10s" is `488/493`: 5 files (The Autumnlands Vol. 2
  x3, Descender Vol. 3: Singularities x2) sit under a site-side signing
  hold — Humble returns empty `signedUrls` maps for those products. See the
  AGENTS.md bullet on holds.
- Tooling: humble-cli in `~/go/bin` is built from upstream `8980443` +
  `patches/0001-*.patch`. Rebuild recipe: patches/README.md.
- Cookie: `~/.config/humblebundle/cookie` (currently mode 664 — tighten to
  600). Origin repo: private Bitbucket `jones77/scratch` under
  `humblebundle/` + `docs/superpowers/plans/` (plan, runbook, 9 commits;
  its master was intentionally left unpushed to Bitbucket).

## Task 1 — New purchase end-to-end test (blocked: needs the snapshot)

The user bought another Humble Bundle. When its `.mhtml` is placed next to
`hb_download.py`:

1. `python3 hb_download.py --dry-run` — confirm the new bundle appears with
   plausible per-format counts (this exercises the design's core claim: add
   a snapshot, zero code changes).
2. `python3 hb_download.py` — downloads only the new bundle (old ones skip).
3. Re-run until every line reads `OK`.
4. Update the "Where things stand" counts above, or delete this task.

## Task 2 — Chase the 5 held files

Periodically (once a day or two):

    python3 hb_download.py --bundle "$(python3 - <<'EOF'
import sys; sys.path.insert(0, '.')
from hb_download import load_manifest
print([b for b in load_manifest('.') if "10s" in b.name][0].key)
EOF
)"

Expect `MISSING 5` to shrink on some pass. If still `MISSING 5` after a
week: try Humble's "Email links" download type in the browser, then support.
When complete, record totals here and close.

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
- Test pins: two bundles under one `--out` root count independently;
  `--bundle <unknown-key>` exits 2.
- Parser hardening (only if a real snapshot ever miscounts): use the
  `email` module for MIME structure; drop `<script>`/`<style>` text before
  regexing.

## Housekeeping for the next session

- Run the suite before and after any change:
  `python3 -m unittest discover -s tests -q` (must stay green with zero
  snapshots present).
- Never commit `.mhtml` files, real bundle keys, cookie values, or absolute
  paths that identify the owner. Scrub with
  `grep -rE "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|ory_session_[A-Za-z0-9]{6,}=" --exclude='*.mhtml' .` before pushing (placeholder strings like `ory_session_XXXXX=PASTE_VALUE` are fine; the cookie-file path is not).
- The patched binary is host state, not repo state: a new machine needs the
  patches/README rebuild before first run.
