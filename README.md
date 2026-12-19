# humblebundle-dl

Re-runnable Humble Bundle downloader. `hb_download.py` wraps the
[humble-cli](https://github.com/smbl64/humble-cli) Go CLI and verifies every
DRM-free file (PDF, EPUB, CBZ, CBR, CB7, MOBI) against your own library-page
snapshots.

Works with Humble's post-Nov-2026 site (Next.js rebuild, Ory Kratos login).
The old `_simpleauth_sess` API tools are dead; this tool uses the
`ory_session_<suffix>` cookie.

## How it works

1. You save each purchased bundle's library page as an `.mhtml` snapshot.
   The snapshot is the manifest: the script reads the bundle key and the
   item/format list from it. No separate manifest to maintain.
2. The script runs `humble-cli download <key>` per bundle. humble-cli
   handles auth, signed-URL discovery, skipping complete files, and
   resuming partial ones.
3. After each bundle, the script counts downloaded files per format against
   the snapshot and prints `OK (n/n)` or `MISSING n`.
4. Run it again any time: it is safe and fast. New snapshot added to the
   directory -> downloaded on the next run.

> **Privacy note:** library URLs look like
> `https://www.humblebundle.com/home/library/<your-item-uuid>`. The uuid is
> per user and per purchase, and the page requires your login. It is not a
> shared identifier — never commit or share real `.mhtml` snapshots. This
> repository ignores `*.mhtml` and its tests run without any snapshot.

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

Save your bundle pages as `<Bundle Name>.mhtml` in this directory (Chrome:
Ctrl+S -> "Web Page, Single File (MHTML)"; the file must land next to
`hb_download.py`).

## Use

```bash
python3 hb_download.py --dry-run          # show the plan, no network
python3 hb_download.py                    # download + verify everything
python3 hb_download.py --bundle <KEY>     # one bundle
python3 hb_download.py --formats pdf,epub --out ~/books
```

Cookie resolution order: `--cookie`, `HB_COOKIE`, `--cookie-file`,
`~/.config/humblebundle/cookie`. Exit codes: 0 everything verified,
1 something missing, 2 bad setup (no/legacy cookie, tool absent).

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

Tests build synthetic MHTML fixtures on the fly; if you have real snapshots
present, extra tests run against them and skip automatically otherwise.

## Humble ToS

The tool is deliberately serial and gentle (humble-cli defaults, no
parallelism). Keep it that way.
