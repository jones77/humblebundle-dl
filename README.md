# humblebundle-dl

Re-runnable Humble Bundle downloader. `hbdl` is a Go program that
drives the [humble-cli](https://github.com/smbl64/humble-cli) Go CLI
and verifies every DRM-free file (PDF, EPUB, CBZ, CBR, CB7, MOBI)
against your own Humble library, file by file.

Works with Humble's post-Nov-2026 site (Next.js rebuild, Ory Kratos
login). The old `_simpleauth_sess` API tools are dead; this tool uses
the `ory_session_<suffix>` cookie.

## How it works

1. You supply the session cookie. `--refresh` fetches the library index
   and every bundle page with that cookie, then writes a manifest cache
   (`~/.config/humblebundle/manifest.json`) with every product, file
   name, format, and exact size. No pages to save by hand.
2. A normal run scans your download folders, then calls
   `humble-cli download <key> -i <n> -c` once per incomplete product.
   humble-cli handles auth, signed-URL discovery, skipping complete
   files, and resuming partial ones.
3. After every product call, hbdl rescans the folder. At the end it
   prints `OK (n/n)` or `MISSING n` per bundle and names every file
   that remains.
4. Run it again any time: it is safe and fast. A new purchase shows up
   on the next `--refresh`; complete products get no call.

> **Privacy note:** library URLs look like
> `https://www.humblebundle.com/home/library/<your-item-uuid>`. The uuid
> is per user and per purchase, and the page requires your login. The
> cookie and the manifest cache are personal data: the cache stores
> those uuids and your purchase list. Never commit or share them. The
> cache lives outside the repo, next to the cookie, with mode 0600.
> Old `.mhtml` snapshots, if you kept any, are personal data too; this
> repository ignores `*.mhtml`.

## Setup

Install humble-cli (read the patches note below first):

```bash
go install github.com/smbl64/humble-cli/v2/cmd/humble-cli@latest
```

Get your session cookie from a logged-in browser:
F12 -> Application -> Cookies -> `https://www.humblebundle.com` -> the
row named `ory_session_<suffix>`. Store the exact `name=value` pair,
never the bare value:

```bash
mkdir -p ~/.config/humblebundle
printf '%s\n' 'ory_session_XXXXX=PASTE_VALUE' > ~/.config/humblebundle/cookie
chmod 600 ~/.config/humblebundle/cookie
```

Build hbdl, then build the manifest cache once, and again after any
new purchase:

```bash
go build ./cmd/hbdl
./hbdl --refresh
```

## Use

```bash
./hbdl --refresh                # fetch the library; rebuild the cache
./hbdl --status                 # offline: done/total counts, plus remaining file names
./hbdl --dry-run                # offline: show the plan from the cache
./hbdl                          # download + verify, one call per product
./hbdl --bundle <key-or-name>   # one bundle (exact key or name substring)
./hbdl --formats pdf,epub       # restrict to these formats
./hbdl --out ~/books            # alternate output root
./hbdl --manifest <path>        # alternate cache path
```

Cookie resolution order: `--cookie`, `HB_COOKIE`, `--cookie-file`,
`~/.config/humblebundle/cookie`. `--refresh` needs the cookie. A normal
run takes the plan from the cache and uses the cookie only for
humble-cli auth. `--status` and `--dry-run` need no cookie, no
humble-cli, and no network. Key-only purchases (no downloadable files)
are reported and skipped. Exit codes: 0 everything complete, 1
something missing or a call failed, 2 bad setup (no/legacy cookie, tool
absent or broken, missing or stale cache — run `--refresh` first —
unknown or ambiguous `--bundle`, empty `--formats`, empty library
fetch).

## Required local patch to humble-cli (as of 2026-12-19, v2 commit 8980443)

Humble's bundle pages sometimes carry `signedUrls` maps that are
missing entries for individual files. Upstream humble-cli only falls
back when the map is completely empty, so one missing entry makes it
try the relative filename as a URL and hard-fail the whole call.

`patches/0001-*.patch` fixes both sides: a per-file fallback plus
skip-instead-of-abort. Apply it before the first run:

```bash
git clone https://github.com/smbl64/humble-cli /tmp/humble-cli
cd /tmp/humble-cli && git am <path-to>/patches/0001-*.patch
go install ./cmd/humble-cli
```

Details and repro notes: [patches/README.md](patches/README.md).

## Tests

Go stdlib only:

```bash
go build ./... && go vet ./... && go test ./...
```

48 tests. They build synthetic index and detail fixtures, serve them
with httptest, and drive a fake humble-cli; they need no cookie, no
network, and no snapshots.

## Humble ToS

The tool is deliberately serial and gentle (humble-cli defaults, no
parallelism). Keep it that way.
