"""Tests for hb_download (Humble Bundle re-runnable downloader wrapper)."""

import contextlib
import io
import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent.parent))

from hb_download import parse_mhtml, load_manifest, expected_counts
from hb_download import save_manifest, DEFAULT_MANIFEST_FILE
from hb_download import counts_from_html
from hb_download import _http_get, fetch_library, fill_counts
from hb_download import get_cookie, ensure_humble_cli
from hb_download import Bundle, FileEntry, verify_bundle
from hb_download import run_download, main
from unittest.mock import patch

MHTML = Path(__file__).resolve().parent.parent / \
    "Humble Tech Book Bundle_ Math for Programmers 2024 by Manning.mhtml"
HAS_SNAPSHOTS = MHTML.exists()  # personal .mhtml snapshots are not committed

# The real bundle key is derived from the snapshot, never hard-coded here,
# so this test file stays safe to publish.
_MATH = parse_mhtml(str(MHTML)) if HAS_SNAPSHOTS else None
MATH_KEY = _MATH.key if _MATH else "no-snapshot-key"


def synth_mhtml(key, html_body):
    """Minimal Chrome-style MHTML: one quoted-printable text/html part."""
    return (
        "Subject: snap\r\n"
        "MIME-Version: 1.0\r\n"
        'Content-Type: multipart/related; type="text/html"; '
        'boundary="----TestBoundary----"\r\n'
        "Snapshot-Content-Location: https://www.humblebundle.com/home/library/"
        + key + "\r\n"
        "\r\n"
        "------TestBoundary----\r\n"
        "Content-Type: text/html; charset=UTF-8\r\n"
        "Content-Transfer-Encoding: quoted-printable\r\n"
        "\r\n"
        + html_body + "\r\n"
        "------TestBoundary------\r\n"
    )


@unittest.skipUnless(HAS_SNAPSHOTS, "personal .mhtml snapshots not present")
class TestParseMhtml(unittest.TestCase):
    def test_key(self):
        b = parse_mhtml(str(MHTML))
        self.assertRegex(b.key, r"^[0-9a-fA-F]{8}-[0-9a-fA-F-]{27}$")

    def test_counts(self):
        b = parse_mhtml(str(MHTML))
        self.assertEqual(expected_counts(b), {"PDF": 19, "EPUB": 18})

    def test_manifest_length(self):
        bs = load_manifest(str(MHTML.parent))
        self.assertEqual(len(bs), 9)   # 9 committed .mhtml files


class TestParseMhtmlEdgeCases(unittest.TestCase):
    def test_no_download_section_gives_empty_files(self):
        # Review focus 1: a page without any FMT (SIZE) token must not crash.
        with tempfile.TemporaryDirectory() as d:
            p = os.path.join(d, "empty.mhtml")
            with open(p, "w") as f:
                f.write(synth_mhtml("deadbeef-0000", "<html><body>Nothing here</body></html>"))
            b = parse_mhtml(p)
            self.assertEqual(b.files, [])
            self.assertEqual(expected_counts(b), {})

    def test_gb_size_converts_to_mb(self):
        # Review focus 2: 1.2 GB must convert (x1024), not drop the unit.
        with tempfile.TemporaryDirectory() as d:
            p = os.path.join(d, "gb.mhtml")
            with open(p, "w") as f:
                f.write(synth_mhtml("deadbeef-0001",
                                    "<html><body>Book PDF (1.2 GB)</body></html>"))
            b = parse_mhtml(p)
            self.assertEqual(len(b.files), 1)
            self.assertEqual(b.files[0].fmt, "PDF")
            self.assertAlmostEqual(b.files[0].size_mb, 1.2 * 1024)


class TestCountsFromHtml(unittest.TestCase):
    def test_extracts_rendered_tokens(self):
        html = ('<span class="truncate">PDF</span><span>(11.8 MB)</span> '
                '<span>EPUB</span><span>(2 GB)</span>')
        files = counts_from_html(html)
        self.assertEqual(expected_counts(
            Bundle("x", "k", files)), {"PDF": 1, "EPUB": 1})
        self.assertAlmostEqual(files[0].size_mb, 11.8)
        self.assertAlmostEqual(files[1].size_mb, 2 * 1024)

    def test_ignores_format_without_size(self):
        html = 'Select download type EPUB <span>PDF</span><span>(5 MB)</span>'
        self.assertEqual(expected_counts(
            Bundle("x", "k", counts_from_html(html))), {"PDF": 1})

    def test_empty_when_no_tokens(self):
        self.assertEqual(counts_from_html("<html>nothing</html>"), [])


class TestFetchLayer(unittest.TestCase):
    def test_http_get_sends_cookie_header(self):
        with mock.patch("hb_download.urllib.request.urlopen") as urlopen:
            urlopen.return_value.__enter__.return_value.read.return_value = \
                b"<html>ok</html>"
            out = _http_get("https://example.com/x", "ory_session_a=VAL")
        self.assertEqual(out, "<html>ok</html>")
        req = urlopen.call_args.args[0]
        self.assertEqual(req.headers["Cookie"], "ory_session_a=VAL")
        # urllib.request.Request stores capitalized header keys, so the
        # User-Agent header lands in req.headers as "User-agent" (verified
        # on Python 3.14.8).
        self.assertIn("Mozilla", req.headers["User-agent"])

    def test_fetch_library_parses_items_and_unescapes_amp(self):
        body = (r'self.__next_f.push([1,"x\":\"bundleItems\":[{\"id\":\"'
                r'11111111-2222-3333-4444-555555555555\",\"title\":'
                r'\"Fighters \u0026 Arcade\",\"subTitle\":\"$undefined\"}]"])')
        with mock.patch("hb_download._http_get", return_value=body):
            bundles = fetch_library("ory_session_a=VAL")
        self.assertEqual(len(bundles), 1)
        self.assertEqual(bundles[0].key, "11111111-2222-3333-4444-555555555555")
        self.assertEqual(bundles[0].name, "Fighters & Arcade")

    def test_fetch_library_empty_on_login_wall(self):
        with mock.patch("hb_download._http_get", return_value="<html>Sign in</html>"):
            self.assertEqual(fetch_library("ory_session_a=VAL"), [])

    def test_fill_counts_sets_files(self):
        with mock.patch("hb_download._http_get",
                        return_value="<span>PDF</span><span>(3 MB)</span>"):
            b = fill_counts("c", Bundle("n", "k", []))
        self.assertEqual(expected_counts(b), {"PDF": 1})

    def test_fetch_library_skips_non_bundle_id_title_objects(self):
        # Live evidence 2026-12-19: the index page contains other id+title
        # objects (no adjacent subTitle) before bundleItems; a plain (.*?)
        # title capture bridges ~93 KB across flight-data rows and crashes
        # json.loads. The capture must not cross the `\",\"` field boundary.
        body = (r'self.__next_f.push([1,"x\":\"something\":[{\"id\":'
                r'\"99999999-9999-4999-8999-999999999999\",\"title\":'
                r'\"Not A Bundle\",\"somethingElse\":\"$undefined\"}]"]) '
                r'self.__next_f.push([1,"x\":\"bundleItems\":[{\"id\":\"'
                r'11111111-2222-3333-4444-555555555555\",\"title\":'
                r'\"Fighters \u0026 Arcade\",\"subTitle\":\"$undefined\"}]"])')
        with mock.patch("hb_download._http_get", return_value=body):
            bundles = fetch_library("ory_session_a=VAL")
        self.assertEqual([b.name for b in bundles], ["Fighters & Arcade"])

    def test_fetch_library_sanitizes_colon_for_folder_continuity(self):
        # Review Focus 5 / live evidence 2026-12-19: old snapshot stems (and
        # thus existing download folders) replace ":" with "_" (Chrome's
        # Save-As substitution). Bundle.name must keep matching them.
        body = (r'self.__next_f.push([1,"x\":\"bundleItems\":[{\"id\":\"'
                r'11111111-2222-3333-4444-555555555555\",\"title\":'
                r'\"Capcom Cup: Fighters\",\"subTitle\":\"$undefined\"}]"])')
        with mock.patch("hb_download._http_get", return_value=body):
            bundles = fetch_library("ory_session_a=VAL")
        self.assertEqual(bundles[0].name, "Capcom Cup_ Fighters")


class TestManifest(unittest.TestCase):
    def test_save_load_roundtrip(self):
        bundles = [Bundle("Math", "11111111-2222-3333-4444-555555555555",
                          [FileEntry("PDF", 11.8), FileEntry("EPUB", 8.6)])]
        with tempfile.TemporaryDirectory() as d:
            p = os.path.join(d, "manifest.json")
            save_manifest(p, bundles)
            loaded = load_manifest(p)
        self.assertEqual(loaded[0].name, "Math")
        self.assertEqual(loaded[0].key, bundles[0].key)
        self.assertEqual(expected_counts(loaded[0]), {"PDF": 1, "EPUB": 1})

    def test_manifest_contains_no_cookie(self):
        with tempfile.TemporaryDirectory() as d:
            p = os.path.join(d, "manifest.json")
            save_manifest(p, [Bundle("n", "k", [])])
            self.assertNotIn("ory_session_", open(p).read())

    def test_manifest_file_mode_600(self):
        # Design decision: the manifest cache holds purchase uuids; keep it
        # private next to the cookie (mode 0600).
        with tempfile.TemporaryDirectory() as d:
            p = os.path.join(d, "manifest.json")
            save_manifest(p, [Bundle("n", "k", [])])
            self.assertEqual(os.stat(p).st_mode & 0o777, 0o600)


class TestManifestSynthetic(unittest.TestCase):
    def test_load_manifest_sorts_and_parses(self):
        # Runs anywhere: builds a two-bundle manifest from synthetic mhtml.
        with tempfile.TemporaryDirectory() as d:
            with open(os.path.join(d, "B Bundle.mhtml"), "w") as f:
                f.write(synth_mhtml("bbbb1111", "<html>One PDF (1.5 MB)</html>"))
            with open(os.path.join(d, "A Bundle.mhtml"), "w") as f:
                f.write(synth_mhtml("aaaa2222",
                                    "<html>Two EPUB (2 GB) EPUB (3 MB)</html>"))
            bs = load_manifest(d)
            self.assertEqual([b.name for b in bs], ["A Bundle", "B Bundle"])
            self.assertEqual(bs[1].key, "bbbb1111")
            self.assertEqual(expected_counts(bs[0]), {"EPUB": 2})
            self.assertAlmostEqual(bs[0].files[0].size_mb, 2 * 1024)


class TestCookie(unittest.TestCase):
    def test_precedence_arg_over_env(self):
        self.assertEqual(
            get_cookie("ory_session_a=VAL1", None, {"HB_COOKIE": "ory_session_b=VAL2"}),
            "ory_session_a=VAL1")

    def test_env_used(self):
        self.assertEqual(
            get_cookie(None, None, {"HB_COOKIE": "ory_session_b=VAL2"}),
            "ory_session_b=VAL2")

    def test_missing_raises(self):
        with mock.patch("hb_download.DEFAULT_COOKIE_FILE", "/nonexistent/cookie"):
            with contextlib.redirect_stdout(io.StringIO()):
                with self.assertRaises(SystemExit):
                    get_cookie(None, None, {})

    def test_cookie_file_used(self):
        with tempfile.TemporaryDirectory() as d:
            p = os.path.join(d, "cookie")
            with open(p, "w") as f:
                f.write("ory_session_x=FILEVAL\n")
            self.assertEqual(get_cookie(None, p, {}), "ory_session_x=FILEVAL")

    def test_bare_value_exits_2(self):
        # Review focus 3: a legacy bare cookie must be rejected, not passed on.
        with contextlib.redirect_stdout(io.StringIO()):
            with self.assertRaises(SystemExit) as cm:
                get_cookie("abc123noseparator", None, {})
        self.assertEqual(cm.exception.code, 2)


class TestEnsureTool(unittest.TestCase):
    def test_missing_binary_exits_2_with_install_hint(self):
        # Review focus 4: cleared PATH -> actionable message, exit 2.
        buf = io.StringIO()
        with mock.patch.dict(os.environ, {"PATH": ""}):
            with contextlib.redirect_stdout(buf):
                with self.assertRaises(SystemExit) as cm:
                    ensure_humble_cli()
        self.assertEqual(cm.exception.code, 2)
        self.assertIn("go install", buf.getvalue())

    def test_returns_binary_name(self):
        with mock.patch("hb_download.subprocess.run") as run:
            run.return_value = mock.Mock(returncode=0)
            self.assertEqual(ensure_humble_cli(), "humble-cli")


class TestVerify(unittest.TestCase):
    def setUp(self):
        self.bundle = Bundle("x", "k", [FileEntry("PDF", 1.0), FileEntry("PDF", 2.0),
                                        FileEntry("EPUB", 3.0)])

    def test_counts_match(self):
        with tempfile.TemporaryDirectory() as d:
            os.mkdir(os.path.join(d, "sub"))
            for name in ["a.pdf", "b.pdf", "c.epub"]:
                with open(os.path.join(d, "sub", name), "w") as f:
                    f.write("x")   # non-empty: a real download has bytes
            found, expected = verify_bundle(self.bundle, d)
            self.assertEqual((found, expected), (3, 3))

    def test_stray_files_do_not_inflate_counts(self):
        # .txt is outside the bundle's formats: not counted.
        with tempfile.TemporaryDirectory() as d:
            for name in ["a.pdf", "notes.txt", "b.pdf", "junk.epub"]:
                with open(os.path.join(d, name), "w") as f:
                    f.write("x")
            found, expected = verify_bundle(self.bundle, d)
            self.assertEqual((found, expected), (3, 3))

    def test_missing_folder_counts_zero(self):
        found, expected = verify_bundle(self.bundle, "/nonexistent/out")
        self.assertEqual((found, expected), (0, 3))

    def test_overcount_does_not_mask_undercount(self):
        # Review fix: extra PDFs must not cancel a missing EPUB.
        with tempfile.TemporaryDirectory() as d:
            for name in ["a.pdf", "b.pdf", "extra1.pdf", "extra2.pdf"]:
                with open(os.path.join(d, name), "w") as f:
                    f.write("x")
            found, expected = verify_bundle(self.bundle, d)
            self.assertEqual((found, expected), (2, 3))


class TestRunDownload(unittest.TestCase):
    @patch("hb_download.subprocess.run")
    def test_argv(self, run):
        b = Bundle("Math", MATH_KEY,
                   [FileEntry("EPUB", 1.0)])
        run_download(b, "/tmp/out", ["pdf", "epub"])
        cmd = run.call_args.args[0]
        self.assertEqual(cmd[:2], ["humble-cli", "download"])
        self.assertIn(MATH_KEY, cmd)
        self.assertEqual(cmd.count("-f"), 2)
        self.assertEqual(run.call_args.kwargs["cwd"], "/tmp/out")


@unittest.skipUnless(HAS_SNAPSHOTS, "personal .mhtml snapshots not present")
class TestMain(unittest.TestCase):
    def test_dry_run_prints_plan_and_skips_network(self):
        with tempfile.TemporaryDirectory() as d:
            with mock.patch("hb_download.subprocess.run") as run:
                buf = io.StringIO()
                with contextlib.redirect_stdout(buf):
                    rc = main(["--dry-run", "--cookie", "ory_session_a=B",
                               "--out", d])
            self.assertEqual(rc, 0)
            out = buf.getvalue()
            self.assertIn("Math for Programmers", out)
            self.assertIn(MATH_KEY, out)
            # No auth and no download invocations (only the --version probe).
            for call in run.call_args_list:
                self.assertNotIn("auth", call.args[0])
                self.assertNotIn("download", call.args[0])

    def test_incomplete_bundle_exits_1(self):
        with tempfile.TemporaryDirectory() as d:
            with mock.patch("hb_download.subprocess.run") as run:
                buf = io.StringIO()
                with contextlib.redirect_stdout(buf):
                    rc = main(["--bundle", MATH_KEY,
                               "--cookie", "ory_session_a=B", "--out", d])
            self.assertEqual(rc, 1)
            self.assertIn("MISSING", buf.getvalue())
            # auth + download ran for exactly this bundle
            cmds = [c.args[0] for c in run.call_args_list]
            self.assertTrue(any("auth" in c for c in cmds))
            self.assertEqual(sum(1 for c in cmds if "download" in c), 1)


    def test_auth_failure_exits_2_without_leaking_cookie(self):
        # Review fix: a failing auth must exit 2 with a message, not a
        # traceback that echoes argv (argv contains the live cookie).
        def fake_run(cmd, **kw):
            if "auth" in cmd:
                raise subprocess.CalledProcessError(1, cmd)
            return mock.Mock(returncode=0)
        with tempfile.TemporaryDirectory() as d:
            with mock.patch("hb_download.subprocess.run", side_effect=fake_run):
                buf = io.StringIO()
                with contextlib.redirect_stdout(buf):
                    rc = main(["--bundle", MATH_KEY,
                               "--cookie", "ory_session_a=SECRETCOOKIE", "--out", d])
        self.assertEqual(rc, 2)
        self.assertNotIn("SECRETCOOKIE", buf.getvalue())

    def test_failed_download_still_reports_counts(self):
        # Review fix: a FAILED bundle must still show how many files landed.
        def fake_run(cmd, **kw):
            if "download" in cmd:
                raise subprocess.CalledProcessError(1, cmd)
            return mock.Mock(returncode=0)
        with tempfile.TemporaryDirectory() as d:
            with mock.patch("hb_download.subprocess.run", side_effect=fake_run):
                buf = io.StringIO()
                with contextlib.redirect_stdout(buf):
                    rc = main(["--bundle", MATH_KEY,
                               "--cookie", "ory_session_a=B", "--out", d])
        out = buf.getvalue()
        self.assertEqual(rc, 1)
        self.assertIn("FAILED", out)
        self.assertIn("MISSING 37", out)

    def test_formats_flag_limits_expected_counts(self):
        # Review fix: --formats pdf verifies against the PDF manifest only,
        # so a deliberate partial download reports OK instead of MISSING.
        def fake_run(cmd, **kw):
            if "download" in cmd:
                for i in range(19):  # the bundle's 19 PDFs
                    with open(os.path.join(kw["cwd"], f"book{i}.pdf"), "w") as f:
                        f.write("x")
            return mock.Mock(returncode=0)
        with tempfile.TemporaryDirectory() as d:
            with mock.patch("hb_download.subprocess.run", side_effect=fake_run):
                buf = io.StringIO()
                with contextlib.redirect_stdout(buf):
                    rc = main(["--bundle", MATH_KEY,
                               "--cookie", "ory_session_a=B", "--formats", "pdf",
                               "--out", d])
        out = buf.getvalue()
        self.assertEqual(rc, 0)
        self.assertIn("OK (19/19)", out)




class TestVerifyZeroByte(unittest.TestCase):
    def test_empty_file_does_not_count_as_present(self):
        # humble-cli creates the target before its first HEAD: a run killed
        # at that moment leaves a 0-byte file. Counting it could report OK
        # for a file that never arrives.
        b = Bundle("x", "k", [FileEntry("PDF", 1.0), FileEntry("EPUB", 2.0)])
        with tempfile.TemporaryDirectory() as d:
            open(os.path.join(d, "real.pdf"), "w").write("x")
            open(os.path.join(d, "stub.epub"), "w").close()
            found, expected = verify_bundle(b, d)
            self.assertEqual((found, expected), (1, 2))


if __name__ == "__main__":
    unittest.main()
