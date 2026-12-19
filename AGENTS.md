# AGENTS.md — working notes for AI agents and humans

This file records what was learned building and running this tool. None of it
is inferable from the script source. Read it before changing the script, the
tests, or the workflow.

## What this repo is

A thin Python wrapper around the Go CLI
[smbl64/humble-cli](https://github.com/smbl64/humble-cli). The wrapper adds:
manifest parsing from saved library pages, cookie resolution, per-bundle
output layout, verification, and a re-run-safe flow. It deliberately does not
reimplement Humble auth or URL signing.

- Python 3 stdlib only. No pip dependencies (design decision — keep it that
  way; `subprocess`, `quopri`, `unittest`).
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
- Library pages are Next.js RSC pages (~1.4 MB): data rides in
  `self.__next_f.push(...)` script rows with quoted-printable-safe bytes.
  Observed: the payload varies per fetch — even product membership. Treat any
  single fetch as flaky input, and design for re-run, not retry-perfect once.
- Download URLs are signed at click time by a server action
  (`getSignedUrlsForEntitlements`); its id changes with each deploy.
  humble-cli discovers it from the page's JS chunks at runtime
  (`createServerReference("<40-64 hex>", ...)` regex). If the site layout
  changes, update humble-cli first — do not move signing logic into this
  wrapper.
- The saved pages contain **no** download URLs. A script run against an
  `.mhtml` snapshot can build the manifest, never fetch files. That is why
  the wrapper orchestrates humble-cli instead of parsing URLs out.

## Hard-won facts about humble-cli

- It persists the cookie to `~/.humble-cli-key` (mode 0600) on `auth`;
  every later command reads it from there. The wrapper runs `auth` once.
- **Never let `subprocess.CalledProcessError` from the auth call propagate or
  print.** Its message contains the full argv, i.e. the live cookie. The
  `main()` auth path catches it and prints a cookie-free message; keep that.
- There is no `--out`/`-o` flag. It writes under its process cwd.
  Default: `<BundleHumanName>/<ProductHumanName>/<file>`. With `-c`
  (cur-dir): `<ProductHumanName>/<file>`. The wrapper uses `-c` and sets cwd
  to a per-bundle folder named from the `.mhtml` stem. Do not "simplify" this
  by dropping `-c`: the site's bundle name is not ours and may contain
  characters that differ from the snapshot stem.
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
  use Humble's "Email links" option or support).

- `--version` prints `dev` when installed from source via `go install
  ./cmd/humble-cli`; the release tag injection only runs in the tagged
  build path. Not a problem; do not "fix" version detection on it.

## MHTML parsing details (why the parser looks odd)

- Chrome snapshots are `multipart/related` with a quoted
  `boundary="..."` header. The manifest lives in the *largest*
  `text/html` part whose `Content-Transfer-Encoding` is `quoted-printable`.
- Format+size tokens ("PDF (11.8 MB)") only appear after QP-decoding and
  stripping HTML tags. A regex on the raw file matches nothing. QP soft line
  breaks (`=` at EOL) are why `quopri.decodestring` is mandatory, not
  optional cleanup.
- The page also contains "Select download type EPUB" text without a size —
  the `(N[.N] MB|GB)` requirement is what keeps those out of counts.
- GB sizes exist; they convert x1024 to MB (`size_mb` is always megabytes).

## Invariants — breaking these is a bug

1. The cookie never enters git, logs, or printed exception text. Test
   `test_auth_failure_exits_2_without_leaking_cookie` enforces the message
   rule; keep it passing.
2. `*.mhtml` files are personal data (uuids + purchase list). They are
   git-ignored, and tests must not hard-code any bundle key — derive keys
   from a parsed snapshot (see `MATH_KEY` in the tests). When adding tests
   against real snapshots, `skipUnless(HAS_SNAPSHOTS, ...)` them so the
   public repo still runs green.
3. Output goes outside the repo by default (`~/humblebundle-downloads`).
   Never let downloads land inside a git working tree.
4. Humble's ToS forbid faster-than-human automation. Keep humble-cli serial
   defaults; no parallel bundle or file downloads.
5. Exit codes: 0 fully verified, 1 anything missing/failed, 2 setup errors
   (cookie, tool, bad `--bundle`/`--formats`). `--dry-run` returns 0 without
   auth or network (it only probes `humble-cli --version`, locally).
6. Verification caps found at expected per format
   (`min(found, expected)`): extra files must not mask missing ones.
   Verification considers only the formats the user requested via
   `--formats`: a deliberate partial download must report OK, not MISSING.

## Workflow recipes

Add a new purchase:

1. Browser -> `/home/library/<uuid>` of the purchase -> Ctrl+S -> "Webpage,
   Single File" -> save as `<Bundle Name>.mhtml` next to `hb_download.py`.
2. `python3 hb_download.py --dry-run` — confirm the new bundle and its
   per-format counts appear.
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

Must pass with zero snapshots present (public CI expectation: 15 tests run,
8 skip) and fully with snapshots (all 23 run). Test additions follow strict
RED→GREEN: watch each test fail before implementing.

## Known deferred items (not bugs to "discover")

- `ensure_humble_cli` reacts only to a missing binary, not to a broken one
  that exits non-zero on `--version`.
- The size regex accepts degenerate tokens like `(1.2.3 MB)`;
  `float()` would crash on one.
- Tag-stripping keeps `<script>` text; a future page revision embedding a
  literal "PDF (12 MB)" string in JS would inflate a manifest. The email
  module (`email.message_from_bytes`) would be the robust parser if this
  ever bites.
- Per-file size verification was cut from v1; counts are per format only.
