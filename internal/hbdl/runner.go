package hbdl

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
)

// ToolName is the wrapped binary. The program never reimplements what
// humble-cli does (auth persistence, URL signing, transport, skip,
// resume); the functions below only invoke the binary and report
// results.
const ToolName = "humble-cli"

// CheckTool verifies the humble-cli binary is usable.
//
// A missing binary yields the install hint, the same fixed copy as the
// Python ensure_humble_cli. A binary that is present but exits nonzero
// on --version is just as unusable, so that is an error too; this
// closes the Python deferred item "reacts only to a missing binary,
// not to a broken one". The probe's output is a check artifact, not
// user-facing output, so it is discarded.
func CheckTool() error {
	path, err := exec.LookPath(ToolName)
	if err != nil {
		return errors.New("'" + ToolName + "' not found on PATH.\n" +
			"Install it with: go install " +
			"github.com/smbl64/humble-cli/v2/cmd/humble-cli@latest")
	}
	cmd := exec.Command(path, "--version")
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return fmt.Errorf("%s --version failed (exit %d)", ToolName, ee.ExitCode())
		}
		return fmt.Errorf("%s --version failed: %v", ToolName, err)
	}
	return nil
}

// Auth stores the session cookie with humble-cli (the tool persists it
// to ~/.humble-cli-key; later commands read it from there).
//
// The child's own output passes through to the parent's stdout and
// stderr, as the Python did (no capture): the wrapper neither captures
// nor logs it. On ANY failure the error is the fixed copy below. An
// error built from the failure would echo the argv, which carries the
// live cookie. So the error contains no argv and no cookie, ever.
func Auth(cookie string) error {
	cmd := exec.Command(ToolName, "auth", cookie)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return errors.New("humble-cli auth failed. Check that $HOME is " +
			"writable (the tool stores ~/.humble-cli-key).")
	}
	return nil
}

// DownloadProduct downloads one product of a bundle with humble-cli.
//
// The argv is exactly "download <key> -i <item> -c" plus one "-f <fmt>"
// per format, in the given order. There is no --out flag; -c keeps the
// tool writing directly under its cwd, and dir becomes that cwd, so
// the wrapper owns the folder name and verification stays
// deterministic. Download progress is user-facing, so the child's
// stdout and stderr pass through. Skip and resume are the tool's job;
// the wrapper adds none of its own. A failure error names the exit code
// only, never the argv. Each call is one synchronous subprocess;
// callers keep runs serial (Humble's ToS forbid faster-than-human
// automation).
func DownloadProduct(key string, item int, formats []string, dir string) error {
	argv := []string{"download", key, "-i", strconv.Itoa(item), "-c"}
	for _, f := range formats {
		argv = append(argv, "-f", f)
	}
	cmd := exec.Command(ToolName, argv...)
	cmd.Dir = dir
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return fmt.Errorf("%s download failed (exit %d)", ToolName, ee.ExitCode())
		}
		return fmt.Errorf("%s download failed: %v", ToolName, err)
	}
	return nil
}
