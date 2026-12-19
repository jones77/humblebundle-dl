#!/usr/bin/env python3
"""Re-runnable Humble Bundle downloader (wrapper around humble-cli).

See docs/superpowers/plans/2026-12-18-humble-bundle-script.md for the design
and the Task 1 spike findings on humble-cli behavior.

Note (Task 1 evidence): humble-cli aborts the CURRENT bundle at the first
file that still fails after its retries; later items in that bundle wait for
the next run. Re-running resumes, and `humble-cli download -i 1-5` can skip
a permanently broken item manually. The wrapper still reports how many files
landed before the abort.
"""

from __future__ import annotations

import argparse
import glob
import json
import os
import quopri
import re
import subprocess
import sys
import urllib.request
from collections import Counter
from dataclasses import dataclass, field, replace

DEFAULT_COOKIE_FILE = os.path.expanduser("~/.config/humblebundle/cookie")
DEFAULT_MANIFEST_FILE = os.path.expanduser("~/.config/humblebundle/manifest.json")
HUMBLE_CLI = "humble-cli"


@dataclass
class FileEntry:
    fmt: str          # "PDF" | "EPUB" | "CBZ" | "CBR" | "CB7" | "MOBI" | ...
    size_mb: float


@dataclass
class Bundle:
    name: str         # mhtml filename without ".mhtml"
    key: str          # library uuid from Snapshot-Content-Location
    files: list[FileEntry] = field(default_factory=list)


# "PDF (11.8 MB)" / "EPUB (1.2 GB)" tokens, the exact shape seen in the
# library pages (Task 1/2 evidence).
_SIZE_RE = re.compile(
    r"(\bPDF|\bEPUB|\bCBZ|\bCBR|\bCB7|\bMOBI)\s+\(\s*([0-9.]+)\s*(MB|GB)"
)


def counts_from_html(html: str) -> list[FileEntry]:
    """Extract one FileEntry per "FMT (N MB|GB)" token in raw page HTML.

    Strips tags, collapses whitespace, and runs the same _SIZE_RE loop as
    parse_mhtml (GB sizes convert to MB x1024). The fetch layer will feed
    the live library page here; parse_mhtml keeps its own copy for now.
    """
    text = re.sub(r"<[^>]*>", " ", html)
    text = re.sub(r"\s+", " ", text)
    files: list[FileEntry] = []
    for fmt, size, unit in _SIZE_RE.findall(text):
        mb = float(size) * (1024.0 if unit == "GB" else 1.0)
        files.append(FileEntry(fmt=fmt, size_mb=mb))
    return files


# Fetch layer (Task 2, live evidence 2026-12-19). The library index is a
# Next.js RSC page. Its bundle rows ride in self.__next_f.push(...) script
# rows as escaped JSON. Other id+title objects (flight data) sit before
# bundleItems and carry no adjacent "subTitle" field. The title capture
# therefore cannot cross the `\",\"` field boundary. A plain (.*?)
# capture bridges ~93 KB of flight rows and crashes json.loads.
_LIBRARY_URL = "https://www.humblebundle.com/home/library"
_UA = ("Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 "
       "(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
_UUID_RE = r"[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}"
_ITEM_RE = re.compile(
    r'\\"id\\":\\"(' + _UUID_RE +
    r')\\",\\"title\\":\\"((?:[^\\]|\\(?!"))*?)\\",\\"subTitle')


def _http_get(url: str, cookie: str) -> str:
    """GET url with browser headers and the session cookie; return text.

    The cookie is the full "ory_session_<suffix>=<value>" pair. Humble's
    Nov 2026 rebuild removed the JSON API, so this session cookie is the
    only working auth. Decode with errors="replace": the RSC pages carry
    a few stray bytes around their script rows.
    """
    req = urllib.request.Request(url, headers={
        "User-Agent": _UA,
        "Accept": ("text/html,application/xhtml+xml,"
                   "application/xml;q=0.9,*/*;q=0.8"),
        "Accept-Language": "en-US,en;q=0.9",
        "Cookie": cookie,
    })
    with urllib.request.urlopen(req, timeout=30) as resp:
        return resp.read().decode("utf-8", "replace")


def fetch_library(cookie: str) -> list[Bundle]:
    """GET the library index; return one empty Bundle per bundleItems row.

    Live evidence 2026-12-19: bundle rows ride in self.__next_f.push(...)
    script rows as escaped JSON. json.loads decodes the quote and \\uXXXX
    escapes the flight data uses in titles. A login wall carries no
    bundleItems row, so [] means "check the cookie", not "empty library".
    """
    # Folder continuity (Review Focus 5, live evidence 2026-12-19):
    # Chrome's Save-As wrote the old snapshot stems with ":" replaced by
    # "_" (9/9 existing download folders match a decoded title only after
    # that substitution). Bundle.name keeps that form so runs detect
    # already-downloaded files instead of re-downloading them.
    return [
        Bundle(name=json.loads('"' + t + '"').replace(":", "_"), key=k, files=[])
        for k, t in _ITEM_RE.findall(_http_get(_LIBRARY_URL, cookie))
    ]


def fill_counts(cookie: str, bundle: Bundle) -> Bundle:
    """GET the bundle's detail page and attach its per-format file counts.

    The detail page carries the "FMT (N MB|GB)" tokens that
    counts_from_html parses. The pages contain no download URLs (Task 1
    spike); humble-cli signs and fetches those itself.
    """
    return replace(bundle,
                   files=counts_from_html(
                       _http_get(_LIBRARY_URL + "/" + bundle.key, cookie)))


def _split_mhtml(raw: bytes) -> list[bytes]:
    """Split an MHTML snapshot on its declared MIME boundary."""
    m = re.search(rb'boundary="([^"]+)"', raw)
    if not m:
        return [raw]
    return raw.split(b"--" + m.group(1))


def _html_part(parts: list[bytes]) -> bytes:
    """Return the largest text/html part with quoted-printable encoding."""
    best = b""
    for part in parts:
        head, sep, body = part.partition(b"\r\n\r\n")
        if not sep:
            head, sep, body = part.partition(b"\n\n")
        head_l = head.lower()
        if b"text/html" in head_l and b"quoted-printable" in head_l:
            if len(body) > len(best):
                best = body
    return best


def parse_mhtml(path: str) -> Bundle:
    """Parse a saved library-page snapshot into a Bundle manifest entry."""
    name = os.path.basename(path)
    if name.endswith(".mhtml"):
        name = name[: -len(".mhtml")]
    with open(path, "rb") as fh:
        raw = fh.read()

    m = re.search(rb"Snapshot-Content-Location:\s*\S*/([0-9a-fA-F-]+)", raw)
    key = m.group(1).decode() if m else ""

    body = _html_part(_split_mhtml(raw))
    html = quopri.decodestring(body).decode("utf-8", "replace")
    text = re.sub(r"<[^>]*>", " ", html)
    text = re.sub(r"\s+", " ", text)

    files: list[FileEntry] = []
    for fmt, size, unit in _SIZE_RE.findall(text):
        mb = float(size) * (1024.0 if unit == "GB" else 1.0)
        files.append(FileEntry(fmt=fmt, size_mb=mb))
    return Bundle(name=name, key=key, files=files)


def save_manifest(path: str, bundles: list[Bundle]) -> None:
    """Write the manifest cache: one {"name", "key", "files"} row per bundle.

    The cache holds purchase uuids, so it is private like the cookie file
    (design decision, spec 2026-12-19-cookie-driven-library-fetch): the
    file is created with mode 0600 via os.open (no transient world-readable
    window), then chmod'd again to correct a pre-existing file with a wrong
    mode. The parent directory is created on demand because
    ~/.config/humblebundle/ may not exist on a fresh machine.
    """
    os.makedirs(os.path.dirname(path) or ".", exist_ok=True)
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as fh:
        json.dump([{"name": b.name, "key": b.key,
                    "files": [{"fmt": f.fmt, "size_mb": f.size_mb}
                              for f in b.files]}
                   for b in bundles], fh)
    os.chmod(path, 0o600)


def load_manifest(path: str) -> list[Bundle]:
    """Read the JSON manifest cache written by save_manifest.

    Rebuilds real Bundle/FileEntry objects. Replaces the old
    glob-over-*.mhtml loader of the same name (Task 3 ruling: one
    load_manifest, the JSON one). A corrupt cache tracebacks on purpose;
    the user re-runs --refresh to rebuild it.
    """
    with open(path, encoding="utf-8") as fh:
        data = json.load(fh)
    return [Bundle(name=b["name"], key=b["key"],
                   files=[FileEntry(fmt=f["fmt"], size_mb=f["size_mb"])
                          for f in b["files"]])
            for b in data]


def expected_counts(bundle: Bundle) -> dict[str, int]:
    """Tally the bundle's manifest by format: {"PDF": 19, "EPUB": 18}."""
    return dict(Counter(f.fmt for f in bundle.files))


def _read_cookie_file(path: str) -> str:
    try:
        with open(path, encoding="utf-8") as fh:
            return fh.read().strip()
    except OSError:
        print(f"error: cannot read cookie file: {path}")
        sys.exit(2)


def get_cookie(cookie_arg: str | None, cookie_file: str | None,
               env: dict[str, str]) -> str:
    """Resolve the session cookie.

    Precedence: cookie_arg > env["HB_COOKIE"] > cookie_file >
    ~/.config/humblebundle/cookie. The value must be "NAME=VALUE" with the
    ory_session_ prefix: Task 1 evidence (humble-cli auth --help) shows a
    bare value is sent as the dead legacy _simpleauth_sess cookie.
    """
    value = None
    if cookie_arg:
        value = cookie_arg
    elif env.get("HB_COOKIE"):
        value = env["HB_COOKIE"]
    elif cookie_file:
        value = _read_cookie_file(cookie_file)
    elif os.path.exists(DEFAULT_COOKIE_FILE):
        value = _read_cookie_file(DEFAULT_COOKIE_FILE)

    if not value:
        print("error: no cookie found. Supply --cookie, --cookie-file, "
              "HB_COOKIE, or " + DEFAULT_COOKIE_FILE)
        sys.exit(2)

    value = value.strip()
    if "=" not in value or not value.startswith("ory_session_"):
        print("error: cookie must be 'ory_session_<suffix>=<value>'.")
        print("humble-cli sends a bare value as the legacy _simpleauth_sess "
              "cookie, which Humble retired with the Nov 2026 site rebuild.")
        sys.exit(2)
    return value


def verify_bundle(bundle: Bundle, outdir: str) -> tuple[int, int]:
    """Count downloaded files in the bundle's output folder vs the manifest.

    outdir is the per-bundle folder (main composes <out>/<bundle name>; the
    Task 1 spike shows humble-cli writes <Product>/<file> trees under its
    cwd). Counts consider only extensions among the bundle's formats, so
    stray files never inflate a result. Returns (found, expected).
    """
    expected = expected_counts(bundle)
    found: Counter = Counter()
    for root, _dirs, files in os.walk(outdir):
        for fn in files:
            ext = os.path.splitext(fn)[1].lstrip(".").upper()
            if ext not in expected:
                continue
            try:
                if os.path.getsize(os.path.join(root, fn)) == 0:
                    continue  # created-but-never-filled stub from a killed run
            except OSError:
                continue
            found[ext] += 1
    # Cap each format at its expected count: over-downloaded files (stray or
    # renamed products) must not mask missing files in another format.
    return (sum(min(found[fmt], expected[fmt]) for fmt in expected),
            sum(expected.values()))


def ensure_humble_cli() -> str:
    """Check humble-cli is installed; print the install hint and exit 2 if not."""
    try:
        subprocess.run([HUMBLE_CLI, "--version"], capture_output=True, check=True)
    except FileNotFoundError:
        print(f"error: '{HUMBLE_CLI}' not found on PATH.")
        print("Install it with: go install "
              "github.com/smbl64/humble-cli/v2/cmd/humble-cli@latest")
        sys.exit(2)
    return HUMBLE_CLI


def run_download(bundle: Bundle, outdir: str, formats: list[str]) -> None:
    """Download one bundle with humble-cli, rooted at outdir.

    Task 1 spike evidence (github.com/smbl64/humble-cli):
    - No --out flag exists; the tool writes under its cwd. -c (--cur-dir)
      suppresses the extra <BundleHumanName> level, so outdir stays the
      per-bundle folder the wrapper chose (deterministic for verification).
    - Idempotency is the tool's: files at full size are skipped
      ("Nothing to do. File already exists."), partial ones resume via
      Range, stale partials (HTTP 416) restart. Re-running is safe.
    - -f is case-insensitive; one -f per format.
    """
    cmd = [HUMBLE_CLI, "download", bundle.key, "-c"]
    for fmt in formats:
        cmd += ["-f", fmt]
    subprocess.run(cmd, cwd=outdir, check=True)


def main(argv: list[str]) -> int:
    ap = argparse.ArgumentParser(
        description="Re-runnable Humble Bundle downloader (humble-cli wrapper). "
                    "The cached manifest (default ~/.config/humblebundle/"
                    "manifest.json, built by --refresh) is the manifest.")
    ap.add_argument("--cookie", help="ory_session_<suffix>=<value>")
    ap.add_argument("--cookie-file", help="file containing the cookie")
    ap.add_argument("--out", default="~/humblebundle-downloads",
                    help="output directory (default %(default)s)")
    ap.add_argument("--formats", default="pdf,epub,cbz,cbr,cb7,mobi",
                    help="comma-separated formats (default %(default)s)")
    ap.add_argument("--dry-run", action="store_true",
                    help="print the plan; no auth, no network")
    ap.add_argument("--bundle",
                    help="handle only this bundle (exact key, or a "
                         "case-insensitive name substring)")
    ap.add_argument("--manifest", default=DEFAULT_MANIFEST_FILE,
                    help="manifest cache path (default %(default)s)")
    ap.add_argument("--refresh", action="store_true",
                    help="fetch the live library into the manifest cache, "
                         "then exit")
    args = ap.parse_args(argv)

    if args.refresh:
        cookie = get_cookie(args.cookie, args.cookie_file, os.environ)
        # An empty fetch is a login wall, not an empty library (Task 2
        # evidence: a logged-out index page carries no bundleItems rows).
        bundles = [fill_counts(cookie, b) for b in fetch_library(cookie)]
        if not bundles:
            print("error: library fetch returned no bundles (cookie expired?)")
            return 2
        save_manifest(args.manifest, bundles)
        print(f"refreshed {len(bundles)} bundles -> {args.manifest}")
        return 0

    if not os.path.exists(args.manifest):
        print(f"error: no manifest at {args.manifest}. Run --refresh first.")
        return 2
    bundles = load_manifest(args.manifest)

    if args.bundle:
        # Exact key wins; otherwise a case-insensitive name substring. An
        # ambiguous substring is a setup error (exit 2), not a guess.
        matches = [b for b in bundles if b.key == args.bundle]
        if not matches:
            needle = args.bundle.lower()
            matches = [b for b in bundles if needle in b.name.lower()]
        if not matches:
            print(f"error: bundle '{args.bundle}' not found")
            return 2
        if len(matches) > 1:
            names = ", ".join(b.name for b in matches)
            print(f"error: bundle '{args.bundle}' matches {len(matches)} "
                  f"bundles: {names}")
            return 2
        bundles = matches

    formats = [f.strip() for f in args.formats.split(",") if f.strip()]
    if not formats:
        ap.error("--formats must name at least one format")

    if args.dry_run:
        # Offline by design: the plan comes from the cached manifest, so
        # dry-run resolves no cookie, checks no tool, touches no network.
        print(f"dry run: {len(bundles)} bundles -> {args.out}, "
              f"formats={formats}")
        for b in bundles:
            print(f"  {b.name}  key={b.key}  {expected_counts(b)}")
        return 0

    cookie = get_cookie(args.cookie, args.cookie_file, os.environ)
    ensure_humble_cli()

    out = os.path.expanduser(args.out)
    try:
        subprocess.run([HUMBLE_CLI, "auth", cookie], check=True)
    except subprocess.CalledProcessError:
        # Never print the exception: its message echoes argv, which carries
        # the live cookie.
        print("error: humble-cli auth failed. Check that $HOME is writable "
              "(the tool stores ~/.humble-cli-key).")
        return 2

    requested = {f.lower() for f in formats}
    all_ok = True
    for b in bundles:
        if not b.files:
            # Keys-only purchase (its detail page has no "FMT (N MB)"
            # tokens): humble-cli would have nothing to fetch, so no output
            # folder either. Report and move on.
            print(f"{b.name}: no downloadable files; skipped")
            continue
        bundle_out = os.path.join(out, b.name)
        os.makedirs(bundle_out, exist_ok=True)
        # Verify only the formats the user asked for: a deliberate partial
        # download (--formats pdf) must not report MISSING for the rest.
        view = replace(b, files=[e for e in b.files if e.fmt.lower() in requested])
        failed = None
        try:
            run_download(b, bundle_out, formats)
        except subprocess.CalledProcessError as exc:
            failed = exc.returncode
            all_ok = False
        found, expected = verify_bundle(view, bundle_out)
        prefix = f"FAILED (humble-cli exit {failed}) " if failed is not None else ""
        if found >= expected:
            print(f"{b.name}: {prefix}OK ({found}/{expected})")
        else:
            print(f"{b.name}: {prefix}MISSING {expected - found} "
                  f"({found}/{expected})")
            all_ok = False
    return 0 if all_ok else 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
