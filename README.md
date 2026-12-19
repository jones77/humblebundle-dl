# humblebundle-dl

Re-runnable Humble Bundle downloader. `hb_download.py` wraps the
[humble-cli](https://github.com/smbl64/humble-cli) Go CLI and verifies every
DRM-free file (PDF, EPUB, CBZ, CBR, CB7, MOBI) against your own Humble
library.

Works with Humble's post-Nov-2026 site (Next.js rebuild, Ory Kratos login).
The old `_simpleauth_sess` API tools are dead; this tool uses the
`ory_session_<suffix>` cookie.

## How it works

1. You supply the session cookie. `--refresh` fetches the library index and
   every bundle page with that cookie, then writes a manifest cache
   (`~/.config/humblebundle/manifest.json`). No pages to save by hand.
2. The script runs `humble-cli download <key>` per bundle. humble-cli
   handles auth, signed-URL discovery, skipping complete files, and
   resuming partial ones.
3. After each bundle, the script counts downloaded files per format against
   the cache and prints `OK (n/n)` or `MISSING n`.
4. Run it again any time: it is safe and fast. A new purchase shows up on
   the next `--refresh`; already-complete files skip.

> **Privacy note:** library URLs look like
> `https://www.humblebundle.com/home/library/<your-item-uuid>`. The uuid is
> per user and per purchase, and the page requires your login. The cookie
> and the manifest cache are personal data: the cache stores those uuids
> and your purchase list. Never commit or share them. The cache lives
> outside the repo, next to the cookie, with mode 0600. Old `.mhtml`
> snapshots, if you kept any, are personal data too; this repository
> ignores `*.mhtml`.

## Setup

Install humble-cli (read the patches note below first):

```bash
go install github.com/smbl64/humble-cli/v2/cmd/humble-cli@latest
```

Get your session cookie from a logged-in browser:
F12 -> Application -> Cookies -> `https://www.humblebundle.com` -> the row
named `ory_session_<suffix>`. Store the exact `name=value` pair, never the
bare value:

```bash
mkdir -p ~/.config/humblebundle
printf '%s\n' 'ory_session_XXXXX=PASTE_VALUE' > ~/.config/humblebundle/cookie
chmod 600 ~/.config/humblebundle/cookie
```

Build the manifest cache once, and again after any new purchase:

```bash
python3 hb_download.py --refresh
```

## Use

```bash
python3 hb_download.py --refresh               # fetch the library; rebuild the cache
python3 hb_download.py --dry-run               # show the plan; offline, no cookie
python3 hb_download.py                         # download + verify everything
python3 hb_download.py --bundle <key-or-name>  # one bundle (exact key or name substring)
python3 hb_download.py --formats pdf,epub --out ~/books
```

Cookie resolution order: `--cookie`, `HB_COOKIE`, `--cookie-file`,
`~/.config/humblebundle/cookie`. `--refresh` needs the cookie. A normal run
takes the plan from the cache and uses the cookie only for humble-cli auth.
`--dry-run` needs no cookie and no network. Key-only purchases (no
downloadable files) are reported and skipped. Exit codes: 0 everything
verified, 1 something missing, 2 bad setup (no/legacy cookie, tool absent,
missing cache — run `--refresh` first — unknown or ambiguous `--bundle`,
empty library fetch).

## Required local patch to humble-cli (as of 2026-12-19, v2 commit 8980443)

Humble's bundle pages sometimes carry `signedUrls` maps that are missing
entries for individual files. Upstream humble-cli only falls back when the
map is completely empty, so one missing entry makes it try the relative
filename as a URL, hard-fail, and abort the whole bundle.

`patches/0001-*.patch` fixes both sides: a per-file fallback plus
skip-instead-of-abort. Apply it before the first run:

```bash
git clone https://github.com/smbl64/humble-cli /tmp/humble-cli
cd /tmp/humble-cli && git am <path-to>/patches/0001-*.patch
go install ./cmd/humble-cli
```

Details and repro notes: [patches/README.md](patches/README.md).

## Tests

Stdlib only:

```bash
python3 -m unittest discover -s tests -q
```

37 tests, 0 skips. They build synthetic HTML and flight-data fixtures on
the fly; they need no cookie, no network, and no snapshots.

## Humble ToS

The tool is deliberately serial and gentle (humble-cli defaults, no
parallelism). Keep it that way.
