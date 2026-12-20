package hbdl

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Run is the hbdl entry point. It parses args as a fresh flag set on
// every call, then dispatches to the mode the flags select. Every
// user-facing line goes through stdout; Run never writes to os.Stdout
// or os.Stderr itself, so the caller owns all output.
//
// Exit codes follow the Python contract: 0 success, 2 setup errors
// (cookie, flag parse, empty index).
func Run(args []string, stdout io.Writer) int {
	// The --out default derives from the home directory at call time,
	// not at package init, so tests steer it via HOME.
	home, _ := os.UserHomeDir()
	outDefault := filepath.Join(home, "humblebundle-downloads")

	fs := flag.NewFlagSet("hbdl", flag.ContinueOnError)
	// A parse failure is a setup error. Silence the flag package's own
	// diagnostics (they default to stderr and dump the full usage) and
	// let Run report one short line through stdout instead.
	fs.SetOutput(io.Discard)
	cookie := fs.String("cookie", "", "ory_session_<suffix>=<value>")
	cookieFile := fs.String("cookie-file", "", "file containing the cookie")
	out := fs.String("out", outDefault, "output directory")
	formats := fs.String("formats", "pdf,epub,cbz,cbr,cb7,mobi", "comma-separated formats")
	dryRun := fs.Bool("dry-run", false, "print the plan; no auth, no network")
	bundle := fs.String("bundle", "", "handle only this bundle (exact key, or a "+
		"case-insensitive name substring)")
	manifest := fs.String("manifest", DefaultManifestPath(), "manifest cache path")
	refresh := fs.Bool("refresh", false, "fetch the live library into the "+
		"manifest cache, then exit")
	status := fs.Bool("status", false, "report per-bundle download progress from disk")
	if err := fs.Parse(args); err != nil {
		fmt.Fprintf(stdout, "error: %v\n", err)
		return 2
	}

	// The five flags above pin the full CLI surface now; the offline
	// modes and the run loop consume them (Tasks 9 and 10).
	_ = out
	_ = formats
	_ = dryRun
	_ = bundle
	_ = status

	if *refresh {
		return runRefresh(*cookie, *cookieFile, *manifest, stdout)
	}
	// Interim stub: Tasks 9 and 10 implement the remaining modes. Until
	// then a non-refresh invocation stays a setup error, so the
	// exit-code contract holds.
	fmt.Fprintln(stdout, "error: no mode implemented yet")
	return 2
}

// runRefresh fetches the live library into the manifest cache: the
// index page for the purchase list, then each detail page serially.
// Humble's ToS forbid faster-than-human automation, so the pages go
// one at a time in a plain loop. Any failure aborts before the save;
// a re-run re-reads the pages, so repeats converge. The saved Version
// is ManifestVersion — SaveManifest marshals the caller's value.
func runRefresh(cookieArg, cookieFile, manifestPath string, stdout io.Writer) int {
	cookie, err := ResolveCookie(cookieArg, cookieFile)
	if err != nil {
		fmt.Fprintf(stdout, "error: %v\n", err)
		return 2
	}
	html, err := GetPage(LibraryURL, cookie)
	if err != nil {
		fmt.Fprintf(stdout, "error: %v\n", err)
		return 2
	}
	bundles := ParseIndex(html)
	if len(bundles) == 0 {
		// An empty fetch is a login wall, not an empty library: a
		// logged-out index page carries no bundleItems rows. Fixed
		// copy from hb_download.py.
		fmt.Fprintln(stdout, "error: library fetch returned no bundles (cookie expired?)")
		return 2
	}
	for i := range bundles {
		detail, err := GetPage(LibraryURL+"/"+bundles[i].Key, cookie)
		if err != nil {
			// Serial abort: a re-run converges on the pages that remain.
			fmt.Fprintf(stdout, "error: %v\n", err)
			return 2
		}
		bundles[i].Products = ParseDetail(detail)
	}
	if err := SaveManifest(manifestPath, Manifest{
		Version: ManifestVersion,
		Bundles: bundles,
	}); err != nil {
		fmt.Fprintf(stdout, "error: %v\n", err)
		return 2
	}
	fmt.Fprintf(stdout, "refreshed %d bundles -> %s\n", len(bundles), manifestPath)
	return 0
}
