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

from hb_download import load_manifest, expected_counts
from hb_download import save_manifest, DEFAULT_MANIFEST_FILE
from hb_download import counts_from_html
from hb_download import _http_get, fetch_library, fill_counts
from hb_download import get_cookie, ensure_humble_cli
from hb_download import Bundle, FileEntry, verify_bundle
from hb_download import run_download, main
from unittest.mock import patch

# Synthetic bundle key: deliberately not a real purchase uuid, so the suite
# hard-codes no personal data and runs without the .mhtml snapshots.
KEY = "11111111-2222-3333-4444-555555555555"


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
        self.assertEqual(req.full_url, "https://example.com/x")
        self.assertEqual(urlopen.call_args.kwargs["timeout"], 30)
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
            with open(p) as fh:
                self.assertNotIn("ory_session_", fh.read())

    def test_manifest_file_mode_600(self):
        # Design decision: the manifest cache holds purchase uuids; keep it
        # private next to the cookie (mode 0600).
        with tempfile.TemporaryDirectory() as d:
            p = os.path.join(d, "manifest.json")
            save_manifest(p, [Bundle("n", "k", [])])
            self.assertEqual(os.stat(p).st_mode & 0o777, 0o600)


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
        b = Bundle("Math", KEY,
                   [FileEntry("EPUB", 1.0)])
        run_download(b, "/tmp/out", ["pdf", "epub"])
        cmd = run.call_args.args[0]
        self.assertEqual(cmd[:2], ["humble-cli", "download"])
        self.assertIn(KEY, cmd)
        self.assertEqual(cmd.count("-f"), 2)
        self.assertEqual(run.call_args.kwargs["cwd"], "/tmp/out")


class TestMain(unittest.TestCase):
    def _manifest(self, d, bundles):
        p = os.path.join(d, "manifest.json")
        save_manifest(p, bundles)
        return p

    def test_refresh_writes_manifest(self):
        with mock.patch("hb_download.fetch_library",
                        return_value=[Bundle("Math", KEY, [])]) as fl, \
             mock.patch("hb_download.fill_counts",
                        return_value=Bundle("Math", KEY, [FileEntry("PDF", 1.0)])) as fc:
            with tempfile.TemporaryDirectory() as d:
                p = os.path.join(d, "manifest.json")
                buf = io.StringIO()
                with contextlib.redirect_stdout(buf):
                    rc = main(["--refresh", "--cookie", "ory_session_a=B", "--manifest", p])
                # Read the cache back inside the with: TemporaryDirectory
                # deletes the manifest at with-exit, so asserting after the
                # block (as the task brief's draft did) can never pass.
                self.assertEqual(expected_counts(load_manifest(p)[0]), {"PDF": 1})
        self.assertEqual(rc, 0)
        fl.assert_called_once_with("ory_session_a=B")
        fc.assert_called_once()

    def test_dry_run_offline_without_cookie(self):
        # The fix target: dry-run must not require a cookie or network.
        with mock.patch.dict(os.environ, {}, clear=True):
            with mock.patch("hb_download.DEFAULT_COOKIE_FILE", "/nonexistent/cookie"):
                with tempfile.TemporaryDirectory() as d:
                    p = self._manifest(d, [Bundle("Math", KEY, [FileEntry("PDF", 1.0)])])
                    buf = io.StringIO()
                    with contextlib.redirect_stdout(buf):
                        rc = main(["--dry-run", "--manifest", p])
        self.assertEqual(rc, 0)
        self.assertIn("Math", buf.getvalue())

    def test_missing_manifest_exits_2(self):
        buf = io.StringIO()
        with contextlib.redirect_stdout(buf):
            rc = main(["--dry-run", "--manifest", "/nonexistent/manifest.json"])
        self.assertEqual(rc, 2)
        self.assertIn("--refresh", buf.getvalue())

    def test_bundle_by_name_substring(self):
        with tempfile.TemporaryDirectory() as d:
            p = self._manifest(d, [
                Bundle("Image Comics in the '10s", KEY, [FileEntry("PDF", 1.0)]),
                Bundle("Other Bundle", "99999999-9999-4999-8999-999999999999", [])])
            buf = io.StringIO()
            with contextlib.redirect_stdout(buf):
                rc = main(["--bundle", "10s", "--dry-run", "--manifest", p])
        self.assertEqual(rc, 0)
        self.assertIn("Image Comics in the '10s", buf.getvalue())
        self.assertNotIn("Other Bundle", buf.getvalue())

    def test_bundle_unknown_exits_2(self):
        with tempfile.TemporaryDirectory() as d:
            p = self._manifest(d, [Bundle("Math", KEY, [])])
            buf = io.StringIO()
            with contextlib.redirect_stdout(buf):
                rc = main(["--bundle", "zzz", "--dry-run", "--manifest", p])
        self.assertEqual(rc, 2)

    def test_refresh_empty_library_exits_2(self):
        with mock.patch("hb_download.fetch_library", return_value=[]):
            with tempfile.TemporaryDirectory() as d:
                buf = io.StringIO()
                with contextlib.redirect_stdout(buf):
                    rc = main(["--refresh", "--cookie", "ory_session_a=B",
                               "--manifest", os.path.join(d, "m.json")])
        self.assertEqual(rc, 2)

    def test_normal_run_does_not_fetch_network(self):
        # R4: a normal run reads the cache, never the index/detail pages.
        with mock.patch("hb_download.get_cookie", return_value="ory_session_a=B"), \
             mock.patch("hb_download.ensure_humble_cli"), \
             mock.patch("hb_download.subprocess.run",
                        return_value=mock.Mock(returncode=0)), \
             mock.patch("hb_download.fetch_library") as fl:
            with tempfile.TemporaryDirectory() as d:
                p = self._manifest(d, [Bundle("Math", KEY, [])])  # keys-only: skipped
                buf = io.StringIO()
                with contextlib.redirect_stdout(buf):
                    rc = main(["--manifest", p, "--out", d])
        fl.assert_not_called()
        self.assertEqual(rc, 0)

    def test_keys_only_bundle_skipped(self):
        # Review Focus 1: a bundle with no files is skipped, not OK (0/0).
        with mock.patch("hb_download.get_cookie", return_value="ory_session_a=B"), \
             mock.patch("hb_download.ensure_humble_cli"), \
             mock.patch("hb_download.subprocess.run",
                        return_value=mock.Mock(returncode=0)) as run:
            with tempfile.TemporaryDirectory() as d:
                p = self._manifest(d, [Bundle("Games", KEY, [])])
                buf = io.StringIO()
                with contextlib.redirect_stdout(buf):
                    rc = main(["--manifest", p, "--out", d])
        self.assertEqual(rc, 0)
        self.assertIn("no downloadable files", buf.getvalue())
        self.assertFalse(any("download" in c.args[0] for c in run.call_args_list))

    def test_bundle_ambiguous_substring_exits_2(self):
        # Review Focus 4: a substring matching two bundles must error.
        with tempfile.TemporaryDirectory() as d:
            p = self._manifest(d, [
                Bundle("Humble Comics: A", KEY, []),
                Bundle("Humble Comics: B", "99999999-9999-4999-8999-999999999999", [])])
            buf = io.StringIO()
            with contextlib.redirect_stdout(buf):
                rc = main(["--bundle", "Comics", "--dry-run", "--manifest", p])
        self.assertEqual(rc, 2)
        self.assertIn("matches 2", buf.getvalue())

    def test_auth_failure_exits_2_without_leaking_cookie(self):
        # R8: keep the existing cookie-leak invariant.
        def fake_run(cmd, **kw):
            if "auth" in cmd:
                raise subprocess.CalledProcessError(1, cmd)
            return mock.Mock(returncode=0)
        with mock.patch("hb_download.get_cookie",
                        return_value="ory_session_a=SECRETCOOKIE"), \
             mock.patch("hb_download.ensure_humble_cli"), \
             mock.patch("hb_download.subprocess.run", side_effect=fake_run):
            with tempfile.TemporaryDirectory() as d:
                p = self._manifest(d, [Bundle("Math", KEY, [FileEntry("PDF", 1.0)])])
                buf = io.StringIO()
                with contextlib.redirect_stdout(buf):
                    rc = main(["--manifest", p])
        self.assertEqual(rc, 2)
        self.assertNotIn("SECRETCOOKIE", buf.getvalue())

    def test_failed_download_still_reports_counts(self):
        def fake_run(cmd, **kw):
            if "download" in cmd:
                raise subprocess.CalledProcessError(1, cmd)
            return mock.Mock(returncode=0)
        with mock.patch("hb_download.get_cookie", return_value="ory_session_a=B"), \
             mock.patch("hb_download.ensure_humble_cli"), \
             mock.patch("hb_download.subprocess.run", side_effect=fake_run):
            with tempfile.TemporaryDirectory() as d:
                p = self._manifest(d, [Bundle("Math", KEY,
                                              [FileEntry("PDF", 1.0), FileEntry("PDF", 2.0)])])
                buf = io.StringIO()
                with contextlib.redirect_stdout(buf):
                    rc = main(["--manifest", p, "--out", d])
        self.assertEqual(rc, 1)
        self.assertIn("FAILED", buf.getvalue())
        self.assertIn("MISSING 2", buf.getvalue())

    def test_formats_flag_limits_expected_counts(self):
        def fake_run(cmd, **kw):
            if "download" in cmd:
                for i in range(2):
                    with open(os.path.join(kw["cwd"], f"book{i}.pdf"), "w") as f:
                        f.write("x")
            return mock.Mock(returncode=0)
        with mock.patch("hb_download.get_cookie", return_value="ory_session_a=B"), \
             mock.patch("hb_download.ensure_humble_cli"), \
             mock.patch("hb_download.subprocess.run", side_effect=fake_run):
            with tempfile.TemporaryDirectory() as d:
                p = self._manifest(d, [Bundle("Math", KEY,
                                              [FileEntry("PDF", 1.0), FileEntry("PDF", 2.0),
                                               FileEntry("EPUB", 3.0)])])
                buf = io.StringIO()
                with contextlib.redirect_stdout(buf):
                    rc = main(["--formats", "pdf", "--manifest", p, "--out", d])
        self.assertEqual(rc, 0)
        self.assertIn("OK (2/2)", buf.getvalue())




class TestVerifyZeroByte(unittest.TestCase):
    def test_empty_file_does_not_count_as_present(self):
        # humble-cli creates the target before its first HEAD: a run killed
        # at that moment leaves a 0-byte file. Counting it could report OK
        # for a file that never arrives.
        b = Bundle("x", "k", [FileEntry("PDF", 1.0), FileEntry("EPUB", 2.0)])
        with tempfile.TemporaryDirectory() as d:
            with open(os.path.join(d, "real.pdf"), "w") as fh:
                fh.write("x")
            with open(os.path.join(d, "stub.epub"), "w"):
                pass   # created-but-never-filled stub from a killed run
            found, expected = verify_bundle(b, d)
            self.assertEqual((found, expected), (1, 2))


if __name__ == "__main__":
    unittest.main()
