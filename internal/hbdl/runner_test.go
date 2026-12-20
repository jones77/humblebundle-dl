package hbdl

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeTool writes an executable humble-cli shell script into a temp
// dir, prepends that dir to PATH via t.Setenv (a real humble-cli on
// PATH must never shadow the fake), and returns the dir.
//
// Each invocation appends one line "<cwd> <args>" to the file named by
// the FAKE_LOG env var, so a test can assert the exact working
// directory and argv of a run. Set FAKE_LOG to a per-test temp path
// before calling the runner, then read the log lines after. (The line
// is built with "$*" so one invocation is one line; "$@" inside a
// quoted string would spread the args over several lines.)
//
// Three env vars force failures. Each, when set, makes that
// subcommand exit with the env var's value, so a test can choose the
// exit code (FAKE_DOWNLOAD_FAIL=1 -> exit 1); unset or empty means
// success:
//
//	FAKE_VERSION_FAIL  --version
//	FAKE_AUTH_FAIL     auth
//	FAKE_DOWNLOAD_FAIL download
//
// Task 10's Run tests reuse this helper: fakeTool(t), set FAKE_LOG,
// run Run, read the log lines.
func fakeTool(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	const script = `#!/bin/sh
log="$FAKE_LOG"
if [ -n "$log" ]; then printf '%s\n' "$(pwd) $*" >> "$log"; fi
case "$1" in
--version) if [ -n "$FAKE_VERSION_FAIL" ]; then exit "$FAKE_VERSION_FAIL"; fi ;;
auth)      if [ -n "$FAKE_AUTH_FAIL" ]; then exit "$FAKE_AUTH_FAIL"; fi ;;
download)  if [ -n "$FAKE_DOWNLOAD_FAIL" ]; then exit "$FAKE_DOWNLOAD_FAIL"; fi ;;
esac
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, ToolName), []byte(script), 0o755); err != nil {
		t.Fatalf("write fake %s: %v", ToolName, err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

func TestCheckToolMissing(t *testing.T) {
	// A PATH holding only an empty dir: LookPath finds nothing and the
	// error is the install-hint fixed copy, as in the Python
	// ensure_humble_cli. Ports
	// test_missing_binary_exits_2_with_install_hint; the exit code is
	// main's business, not the checker's.
	t.Setenv("PATH", t.TempDir())
	err := CheckTool()
	if err == nil {
		t.Fatal("CheckTool succeeded with no tool on PATH, want the install-hint error")
	}
	const hint = "go install github.com/smbl64/humble-cli/v2/cmd/humble-cli@latest"
	if !strings.Contains(err.Error(), hint) {
		t.Errorf("error = %q, want it to contain the install hint %q", err, hint)
	}
}

func TestCheckToolVersionNonzeroFails(t *testing.T) {
	// LookPath succeeds but --version exits nonzero: a broken binary
	// must not pass the check. Closes the Python deferred item
	// "ensure_humble_cli reacts only to a missing binary, not to a
	// broken one".
	fakeTool(t)
	t.Setenv("FAKE_VERSION_FAIL", "1")
	err := CheckTool()
	if err == nil {
		t.Fatal("CheckTool succeeded with a tool that fails --version, want an error")
	}
	if !strings.Contains(err.Error(), "--version") {
		t.Errorf("error = %q, want it to mention --version", err)
	}
}

func TestAuthFailureNoCookieLeak(t *testing.T) {
	// The auth argv carries the live cookie, so an error echoing the
	// failure would leak it. The error is fixed copy instead, with no
	// argv and no cookie. Ports the invariant of
	// test_auth_failure_exits_2_without_leaking_cookie (R10); the exit
	// code is main's business.
	fakeTool(t)
	t.Setenv("FAKE_AUTH_FAIL", "1")
	err := Auth("ory_session_x=SECRETCOOKIE")
	if err == nil {
		t.Fatal("Auth succeeded with FAKE_AUTH_FAIL, want the fixed-copy error")
	}
	if strings.Contains(err.Error(), "SECRETCOOKIE") {
		t.Errorf("error leaks the cookie: %q", err)
	}
	const want = "humble-cli auth failed. Check that $HOME is writable " +
		"(the tool stores ~/.humble-cli-key)."
	if err.Error() != want {
		t.Errorf("error = %q, want the fixed copy %q", err, want)
	}
}

func TestDownloadProductArgv(t *testing.T) {
	// Ports test_argv: the exact argv shape and the cwd the tool
	// writes under. -c suppresses the tool's own bundle folder level
	// (there is no --out flag, so the wrapper owns the folder name),
	// -i selects the product within the bundle, and one -f per format
	// keeps the given order.
	fakeTool(t)
	logPath := filepath.Join(t.TempDir(), "fake.log")
	t.Setenv("FAKE_LOG", logPath)
	dir := t.TempDir()
	if err := DownloadProduct(keyA, 3, []string{"pdf", "epub"}, dir); err != nil {
		t.Fatalf("DownloadProduct error: %v", err)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read FAKE_LOG %s: %v", logPath, err)
	}
	want := dir + " download " + keyA + " -i 3 -c -f pdf -f epub\n"
	if string(data) != want {
		t.Errorf("FAKE_LOG = %q, want %q", string(data), want)
	}
}

func TestDownloadProductFailure(t *testing.T) {
	// The failure error names the exit code only. The argv (which
	// carries the bundle key, personal data) never appears in it.
	fakeTool(t)
	t.Setenv("FAKE_DOWNLOAD_FAIL", "1")
	err := DownloadProduct(keyA, 7, []string{"pdf"}, t.TempDir())
	if err == nil {
		t.Fatal("DownloadProduct succeeded with FAKE_DOWNLOAD_FAIL, want an error")
	}
	if got, want := err.Error(), "humble-cli download failed (exit 1)"; got != want {
		t.Errorf("error = %q, want %q", got, want)
	}
	if strings.Contains(err.Error(), keyA) {
		t.Errorf("error leaks argv: %q", err)
	}
}
