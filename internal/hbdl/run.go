package hbdl

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Run is the hbdl entry point. It parses args as a fresh flag set on
// every call, then dispatches to the mode the flags select. Run's own
// user-facing lines all go through stdout; Run never writes to
// os.Stdout or os.Stderr itself. The humble-cli child process is the
// one exception by design: its stdout/stderr pass through to this
// process's own os.Stdout/os.Stderr, because download progress is
// user-facing (production main passes os.Stdout, so nothing diverges).
//
// Exit codes follow the Python contract: 0 fully verified, 1 anything
// missing or failed, 2 setup errors (cookie, tool, flags, cache).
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
		if errors.Is(err, flag.ErrHelp) {
			// --help is a request, not an error (Ruling K): print
			// the flag defaults through the caller's writer and
			// return 0. SetOutput(io.Discard) above silenced the
			// flag package's own usage dump, so point the output
			// at the writer before PrintDefaults.
			fs.SetOutput(stdout)
			fs.PrintDefaults()
			return 0
		}
		fmt.Fprintf(stdout, "error: %v\n", err)
		return 2
	}
	// A positional token is a setup error: the flag package stops
	// parsing at the first non-flag argument, so no flag after it
	// takes effect, and the run must not fall through to a mode —
	// a mistyped subcommand ("hbdl status") would otherwise start a
	// real download run. The Python predecessor exited 2 on
	// unrecognized arguments; keep that contract.
	if fs.NArg() > 0 {
		fmt.Fprintf(stdout, "error: unexpected argument(s): %s\n",
			strings.Join(fs.Args(), " "))
		return 2
	}

	// The five flags above pin the full CLI surface; the offline modes
	// below and the download run (Task 10) consume them.

	if *refresh {
		return runRefresh(*cookie, *cookieFile, *manifest, stdout)
	}
	if !*dryRun && !*status {
		return runNormal(*cookie, *cookieFile, *manifest, *bundle, *formats, *out, stdout)
	}

	// Offline modes (--dry-run, --status): both work from the cached
	// manifest and the download folders, so neither resolves a
	// cookie, checks for humble-cli, or touches the network. The
	// check order is fixed — manifest, selection, formats — and the
	// empty-formats rejection must fire before any View is built:
	// View on an empty format list filters every file out, so a
	// status run would report 0/0 across the board and read as
	// success.
	m, err := LoadManifest(*manifest)
	if err != nil {
		fmt.Fprintf(stdout, "error: %v\n", err)
		return 2
	}
	bundles, err := selectBundles(m.Bundles, *bundle)
	if err != nil {
		fmt.Fprintf(stdout, "error: %v\n", err)
		return 2
	}
	formatList := parseFormats(*formats)
	if len(formatList) == 0 {
		fmt.Fprintln(stdout, "error: --formats must name at least one format")
		return 2
	}
	if *dryRun {
		return runDryRun(bundles, formatList, *out, stdout)
	}
	return runStatus(bundles, formatList, *out, stdout)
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

// runNormal is the download run. It resolves the cookie, proves the
// tool, and auths it — each failure is a setup error — then loads the
// cache with the same manifest/selection/formats checks as the
// offline modes and walks the selected bundles. Per bundle it builds
// the --formats view, makes the output folder, scans it, and calls
// DownloadProduct once per incomplete product, serially (Humble's ToS
// forbid faster-than-human automation); a complete product gets no
// call. After every call, success or failure, the folder is rescanned
// so the verdict always comes from the disk, never from an exit code:
// a call that lands nothing cannot read as OK. A failed call costs
// one product, not the bundle — the failure is recorded and the loop
// moves on — but it fails the run even when every file lands. A
// bundle with an empty view (keys-only purchase, or --formats that
// match nothing) is reported and skipped, never an error, and gets no
// output folder.
func runNormal(cookieArg, cookieFile, manifestPath, bundle, formatsSpec, out string, stdout io.Writer) int {
	cookie, err := ResolveCookie(cookieArg, cookieFile)
	if err != nil {
		fmt.Fprintf(stdout, "error: %v\n", err)
		return 2
	}
	if err := CheckTool(); err != nil {
		fmt.Fprintf(stdout, "error: %v\n", err)
		return 2
	}
	if err := Auth(cookie); err != nil {
		// The runner's error is fixed copy: it never echoes the argv,
		// which carries the live cookie.
		fmt.Fprintf(stdout, "error: %v\n", err)
		return 2
	}
	m, err := LoadManifest(manifestPath)
	if err != nil {
		fmt.Fprintf(stdout, "error: %v\n", err)
		return 2
	}
	bundles, err := selectBundles(m.Bundles, bundle)
	if err != nil {
		fmt.Fprintf(stdout, "error: %v\n", err)
		return 2
	}
	formats := parseFormats(formatsSpec)
	if len(formats) == 0 {
		fmt.Fprintln(stdout, "error: --formats must name at least one format")
		return 2
	}

	allOK := true
	for _, b := range bundles {
		view := b.View(formats)
		if len(view) == 0 {
			fmt.Fprintf(stdout, "%s: no downloadable files; skipped\n", b.Name)
			continue
		}
		dir := filepath.Join(out, b.Name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			// An output root that cannot hold the bundle folder is a
			// setup error, not a download failure.
			fmt.Fprintf(stdout, "error: %v\n", err)
			return 2
		}
		found := ScanFound(dir)
		var failErr error
		for _, p := range view {
			if p.Complete(found) {
				continue
			}
			if err := DownloadProduct(b.Key, p.Item, formats, dir); err != nil {
				// Serial continue: one failed product must not abort
				// the rest of the bundle.
				failErr = err
			}
			// The disk is the truth. Rescanning after each call is
			// what makes a no-op call report MISSING.
			found = ScanFound(dir)
		}
		total, done := 0, 0
		var remaining []File
		for _, p := range view {
			for _, f := range p.Files {
				total++
				if f.Complete(found) {
					done++
				}
			}
			remaining = append(remaining, p.Remaining(found)...)
		}
		if len(remaining) == 0 {
			fmt.Fprintf(stdout, "%s: OK (%d/%d)\n", b.Name, done, total)
		} else {
			prefix := ""
			if failErr != nil {
				prefix = failedPrefix(failErr)
			}
			fmt.Fprintf(stdout, "%s: %sMISSING %d (%d/%d)\n",
				b.Name, prefix, len(remaining), done, total)
			for _, f := range remaining {
				fmt.Fprintf(stdout, "  remaining: %s\n", f.Name)
			}
		}
		if len(remaining) > 0 || failErr != nil {
			allOK = false
		}
	}
	if allOK {
		return 0
	}
	return 1
}

// failedPrefix renders the verdict-line prefix for a failed
// DownloadProduct call. The runner's error text is the only channel
// that carries the exit code ("humble-cli download failed (exit N)"),
// so the number is extracted here rather than in the runner; an error
// without a parseable code (the binary never started) still flags the
// failure, just without the number.
func failedPrefix(err error) string {
	var code int
	if n, _ := fmt.Sscanf(err.Error(), "humble-cli download failed (exit %d)", &code); n == 1 {
		return fmt.Sprintf("[FAILED (humble-cli exit %d) ]", code)
	}
	return "[FAILED ]"
}

// selectBundles applies the --bundle flag to the manifest rows. An
// empty needle keeps every bundle. Otherwise an exact key match wins;
// with no key match the needle is a case-insensitive name substring.
// Zero matches and several matches are both setup errors — an
// ambiguous substring must never pick silently. The error text is
// fixed copy from hb_download.py.
func selectBundles(all []Bundle, needle string) ([]Bundle, error) {
	if needle == "" {
		return all, nil
	}
	var matches []Bundle
	for _, b := range all {
		if b.Key == needle {
			matches = append(matches, b)
		}
	}
	if len(matches) == 0 {
		lower := strings.ToLower(needle)
		for _, b := range all {
			if strings.Contains(strings.ToLower(b.Name), lower) {
				matches = append(matches, b)
			}
		}
	}
	if len(matches) == 0 {
		return nil, fmt.Errorf("bundle '%s' not found", needle)
	}
	if len(matches) > 1 {
		names := make([]string, len(matches))
		for i, b := range matches {
			names[i] = b.Name
		}
		return nil, fmt.Errorf("bundle '%s' matches %d bundles: %s",
			needle, len(matches), strings.Join(names, ", "))
	}
	return matches, nil
}

// parseFormats splits the --formats flag: comma-separated, trimmed,
// lowercased, empties dropped. View membership already lowercases on
// both sides; the tokens are lowercased here too so the dry-run
// header prints what the request effectively asks for.
func parseFormats(spec string) []string {
	var formats []string
	for _, f := range strings.Split(spec, ",") {
		f = strings.ToLower(strings.TrimSpace(f))
		if f != "" {
			formats = append(formats, f)
		}
	}
	return formats
}

// runDryRun prints the download plan from the cache and returns 0.
// Ruling H: the per-bundle counts cover ALL manifest rows, not the
// --formats view — the header already shows the request, and the plan
// must stay a faithful picture of the whole cache. Offline by
// construction: no cookie, no tool check, no network. Ports the
// --dry-run block of hb_download.py's main.
func runDryRun(bundles []Bundle, formats []string, out string, stdout io.Writer) int {
	fmt.Fprintf(stdout, "dry run: %d bundles -> %s, formats=[%s]\n",
		len(bundles), out, strings.Join(formats, " "))
	for _, b := range bundles {
		// First-seen order keeps the count line deterministic; a Go
		// map alone would iterate in random order.
		var order []string
		counts := make(map[string]int)
		for _, p := range b.Products {
			for _, f := range p.Files {
				if counts[f.Fmt] == 0 {
					order = append(order, f.Fmt)
				}
				counts[f.Fmt]++
			}
		}
		if len(order) > 0 {
			var tokens []string
			for _, f := range order {
				tokens = append(tokens, fmt.Sprintf("%s:%d", f, counts[f]))
			}
			fmt.Fprintf(stdout, "  %s  key=%s  %s\n", b.Name, b.Key, strings.Join(tokens, " "))
		} else {
			// Keys-only purchase: no files to count, so the line
			// ends at the key.
			fmt.Fprintf(stdout, "  %s  key=%s\n", b.Name, b.Key)
		}
	}
	return 0
}

// runStatus reports per-bundle progress from the disk. For each
// selected bundle it scans <out>/<name> (Name is already the
// ":"->"_" folder-continuity form), counts the view files that are
// Complete, prints the D/T line, then lists each remaining file in
// Product.Remaining order, product by product. A bundle whose view
// is empty — a keys-only purchase, or --formats that match nothing —
// prints its 0/0 line and never fails the run (R11: never an error).
// Exit 0 iff every selected bundle is complete. Offline by
// construction: no cookie, no tool check, no network.
func runStatus(bundles []Bundle, formats []string, out string, stdout io.Writer) int {
	allComplete := true
	for _, b := range bundles {
		view := b.View(formats)
		found := ScanFound(filepath.Join(out, b.Name))
		done, total := 0, 0
		for _, p := range view {
			for _, f := range p.Files {
				total++
				if f.Complete(found) {
					done++
				}
			}
		}
		fmt.Fprintf(stdout, "%s: %d/%d files\n", b.Name, done, total)
		for _, p := range view {
			for _, f := range p.Remaining(found) {
				fmt.Fprintf(stdout, "  remaining: %s\n", f.Name)
			}
		}
		if done < total {
			allComplete = false
		}
	}
	if allComplete {
		return 0
	}
	return 1
}
