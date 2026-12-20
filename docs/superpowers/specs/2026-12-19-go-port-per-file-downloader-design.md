# Design: Go port — per-product downloads, file-level record

Date: 2026-12-19

## Intent

Replace `hb_download.py` with one Go program. The program has one
distinct purpose: it does not use humble-cli's bundle-at-once download.
It invokes humble-cli once per product and keeps a file-level record. The
record shows what is downloaded and what remains.

Decided with the user:

- humble-cli stays unchanged. The program invokes it directly as a
  dependency. Signing, auth persistence, transport, skip, and resume
  stay in humble-cli.
- The less this codebase does, the better.

Why the change: today one hard failure aborts the rest of the bundle
call (an unpatched binary). The only record is a count per format. "What
remains" is a number, not a list.

## Goals

- Port the current feature set: cookie resolution, `--refresh`, the
  manifest cache, `--dry-run`, `--formats`, `--bundle`, verification,
  and the exit codes.
- One humble-cli call per product, not per bundle.
- File-level manifest rows: product, file name, format, size.
- A derived record: manifest (expected) minus disk (found) names every
  remaining file.
- A new offline `--status`: prints downloaded vs remaining per bundle.
- Serial and gentle, per Humble ToS. Go stdlib only. Linux.

## Non-goals

- No signing, auth, or transport code in this repo.
- No humble-cli fork or patch as a requirement. The program must work
  with an upstream binary. The local patch stays an optional
  accelerator.
- No humble-cli code copied into this repo, and no feature that
  replaces or extends what humble-cli provides (user rule). The
  program orchestrates and records; it does not download, sign, or
  authenticate.
- No parallel downloads. No third-party Go modules. No torrent support.

## Anti-goals

- The cookie must never reach git, logs, or error text.
- No real uuids in tests or committed files. Synthetic fixtures only.
- Downloads never land inside a git working tree.

## Constraints

- Go stdlib only (`net/http`, `regexp`, `encoding/json`, `os/exec`).
- humble-cli on PATH. Unpatched is acceptable; the patched build
  converges faster.
- Serial runs, per Humble ToS.
- Live checks: the build may fetch the real Humble pages serially with
  the stored cookie, and read the existing download tree (user grant,
  2026-12-19).

## Approaches

Three ways were laid out in conversation.

### A. Own the signing in Go (copy humble-cli's MIT code)

One binary; no humble-cli. Rejected by the user: always use humble-cli
unchanged; the less this codebase does, the better.

### B. Patch humble-cli with a JSON signer command

Two tools; a thin Go program. Rejected: no fork. The program must run
against an upstream binary.

### C. Go program + unchanged humble-cli, per-product calls (chosen)

The program invokes `humble-cli download <key> -i <n> -c` once per
incomplete product. The record is derived: expected (manifest) minus
found (disk). Accepted trade-offs: item-number drift, and one
bundle-page fetch per product call.

## Decisions

- **CLI surface:** the same flags as the Python program, plus
  `--status`. Auth stays one `humble-cli auth <cookie>` call per run.
- **Manifest v2:** schema below. Mode 0600, no cookie inside, outside
  the repo, same path as today. The file carries a `"version": 2`
  wrapper (my call), and a file that does not match the v2 shape —
  including today's v1 file at the same path — exits 2 with a
  `--refresh` hint (my call). Counts derive from rows; the count regex
  goes away.
- **The record is derived, not stored** (my call): no second state
  file. The disk is the truth. A stored ledger could only disagree with
  it. Rejected for now: a stored ledger with attempt history. Add one
  later only if convergence tracking is wanted.
- **File-tree source: confirmed by live probe (2026-12-19).** The
  detail page `--refresh` already fetches carries one `entitlements`
  block. Each product entry holds `title` and a `downloadStruct[]`;
  each file row holds the file name in `url.web`, the format in `name`,
  and a byte-exact `fileSize` in bytes (probe: `9010728` bytes renders
  as `8.6 MB`). No new requests are needed.
- **Product numbering:** the manifest keeps, in `entitlements` payload
  order, every product entry that carries `downloadStruct` content.
  Probe evidence: that order matched `humble-cli details` item numbers
  1:1 on the Math for Programmers bundle (19 products). Key-tier and
  "No Content" entries carry no files and are not numbered.
- **Complete product:** every expected file (in the requested formats)
  exists, and its size on disk is at least the byte-exact `size_bytes`.
  Only byte-exact sizes gate completeness (user rule); the payload
  provides them, so rounded display numbers never enter the manifest.
  A zero-byte file is never complete.
- **Download loop:** per bundle: scan the folder; per incomplete
  product: one call, serial, cwd = the per-bundle folder; rescan after
  each call. A failed call costs one product, not the bundle.
- **Drift:** `-i` numbers come from humble-cli's own page render at
  call time. That render can differ from the manifest fetch
  (per-fetch flakiness, AGENTS.md). The rescan is the truth. A drifted
  call at worst re-selects a complete product; humble-cli skips
  existing files by itself.
- **Verification:** by file name anywhere under the per-bundle folder
  (my call: the payload carries no product-folder name, and humble-cli
  owns folder naming). This replaces the extension-count walk. The old
  properties carry over: extra files cannot mask missing ones (name
  match ignores extras), and a deliberate partial download
  (`--formats pdf`) reports OK (rows are filtered first).
- **Tool check:** a missing humble-cli, or a `--version` that exits
  nonzero, exits 2 with the install hint. This fixes a known deferred
  item; it is trivial in Go.
- **Keys-only purchases:** report and skip. Never an error.
- **Folder naming:** the index title with `:` replaced by `_`. Folder
  continuity with existing downloads is kept.
- **Cookie handling:** the same precedence chain and the same
  `ory_session_` validation. The argv of the auth call is never
  printed.
- **Module and command (my call):** module `humblebundle-dl`, command
  `hbdl`.
- **Repo becomes Go-only:** `hb_download.py` and its test file are
  deleted. `patches/` stays. `AGENTS.md` and `README.md` are rewritten
  in the plan.

Manifest v2 sketch:

```json
{
  "version": 2,
  "bundles": [
    {
      "name": "Bundle Title_ Vol 2",
      "key": "<uuid>",
      "products": [
        {
          "name": "Product Name",
          "item": 3,
          "files": [
            {"name": "file.cbz", "fmt": "CBZ", "size_bytes": 12362287}
          ]
        }
      ]
    }
  ]
}
```

`item` is the product's position in the payload order. It is the
`-i` number (probe-confirmed against `details`; the plan keeps one
live confirmation).

## Requirements

### R1: Cookie resolution

The program SHALL resolve the cookie from `--cookie`, `HB_COOKIE`,
`--cookie-file`, then `~/.config/humblebundle/cookie`. A value that is
not `ory_session_<suffix>=<value>` SHALL exit 2.

Acceptance test: the four sources resolve in that order; a bare value
and a foreign cookie name exit 2 with the legacy-cookie explanation.

### R2: Refresh

`--refresh` SHALL fetch the index and every detail page with the
cookie, and write the manifest. An empty index SHALL exit 2 with the
cookie hint.

Acceptance test: synthetic index and detail fixtures served by an
httptest server produce the manifest rows. Live: 14 bundles.

### R3: Manifest v2

The manifest SHALL hold a `"version": 2` wrapper, and per bundle: name
(`:` -> `_`), key, products in payload order; per product: name, item
number; per file: name, format, and the byte-exact size in bytes. Mode
0600. No cookie inside. A file at the path that does not match the v2
shape SHALL exit 2 with a `--refresh` hint (today's v1 file included).

Acceptance test: after `--refresh` against fixtures, the file parses
with version 2 and no `ory_session_` string appears in it; a v1-format
file at the path exits 2.

### R4: Per-product download

A normal run SHALL scan each bundle folder, then invoke
`humble-cli download <key> -i <n> -c` with the requested `-f` flags
once per incomplete product, serially, with cwd set to the per-bundle
folder. A complete product SHALL get no call.

Acceptance test: a fake humble-cli on PATH records its calls; a folder
pre-filled with the expected files yields zero calls; an empty folder
yields one call per product.

### R5: Derived record

After each product call, the program SHALL rescan the folder and update
the record. At the end, the run SHALL print per bundle the files that
remain, by name.

Acceptance test: synthetic bundle; the fake tool completes one product
and fails on another; the report names the missing files of the failed
product; exit code 1.

### R6: `--status` offline

`--status` SHALL read the manifest and the disk only. It needs no
cookie, no network, and no humble-cli. It prints per bundle: downloaded
count, remaining count, and the remaining file names.

Acceptance test: with no cookie present and no humble-cli on PATH, the
command prints the record and exits 0 when complete, 1 when not.

### R7: `--dry-run` offline

`--dry-run` SHALL read the manifest and print the plan. No cookie, no
tool check, no network. Exit 0.

### R8: `--bundle`

`--bundle` SHALL accept an exact key or a case-insensitive name
substring. Unknown exits 2. Ambiguous exits 2 with the matching names.

### R9: `--formats`

The program SHALL pass one `-f` per requested format and SHALL restrict
expected rows to those formats. An empty `--formats` exits 2.

### R10: Cookie safety

The cookie SHALL never appear in stdout or error text. The argv of the
auth call SHALL never be printed.

Acceptance test: the ported
`test_auth_failure_exits_2_without_leaking_cookie`: a fake auth that
fails; the output carries no cookie.

### R11: Keys-only purchases

A bundle or product with no expected files in the requested formats
SHALL print a skip note and SHALL NOT be an error.

### R12: Tool check

A missing humble-cli, or a `--version` that exits nonzero, SHALL exit 2
with the install hint.

### R13: Exit codes

0: every requested file of every selected bundle is complete. 1:
anything missing or failed. 2: setup errors (cookie, tool, manifest,
bundle, formats).

### R14: Hygiene

`go build ./...`, `go vet ./...`, and `go test ./...` SHALL pass. No
third-party imports. Tests use synthetic uuids only.

## Risks

- **`-i` semantics.** Probe evidence: the payload product order matched
  `details` item numbers 1:1. The plan still confirms `-i` with one
  live call before the loop is trusted; the rescan bounds any drift
  damage to one wasted page fetch.
- **Name mismatch.** The saved name is the last path segment of the
  signed URL. It should equal the payload's `url.web` file name. The
  plan checks this against the existing completed folders (the
  14-bundle test bed).
- **Undercount on a bad render.** A product with zero parsed rows gets
  no call and looks complete. Same class as today's undercount risk;
  same mitigation: re-run `--refresh`. Convergence by re-run is the
  design.
- **Cost.** One bundle-page fetch per product call. Serial and gentle;
  accepted.

## Open questions

- None blocking. OQ1 and OQ2 are answered by live probe (2026-12-19):
  the payload product order matches `details` numbering, and each file
  row carries a byte-exact `fileSize`. The plan keeps one live `-i`
  confirmation call before the download loop is trusted.

## Left to the builder

- The extraction code over the detail-page `entitlements` flight rows.
  The fields are known: product `title`, `downloadStruct[].name`
  (format), `downloadStruct[].url.web` (file name),
  `downloadStruct[].fileSize` (bytes).
- The Go package layout and the command wiring.
- The test port: httptest fixtures, a fake humble-cli PATH shim, and
  synthetic uuids. The 37 Python tests map to the requirements above;
  every dropped test is named in the plan with its reason.
- The `AGENTS.md` and `README.md` rewrites: the Python-only constraints
  go; the site facts and the humble-cli facts stay true.
