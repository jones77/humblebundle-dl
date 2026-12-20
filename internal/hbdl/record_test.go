package hbdl

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// writeFound creates dir on demand and writes a file of exactly size
// bytes under it. The record gates on byte-exact sizes, so a fixture
// at the manifest size is the only honest "downloaded" stand-in, and
// size 0 is the killed-run stub: humble-cli creates the target before
// its first HEAD, so a run killed at that moment leaves a 0-byte
// file.
func writeFound(t *testing.T, dir, name string, size int64) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("MkdirAll(%q) error: %v", dir, err)
	}
	body := bytes.Repeat([]byte("x"), int(size))
	if err := os.WriteFile(filepath.Join(dir, name), body, 0o600); err != nil {
		t.Fatalf("WriteFile(%q, %d bytes) error: %v", name, size, err)
	}
}

func TestFileCompleteByteExact(t *testing.T) {
	// Only byte-exact sizes gate completeness. A zero-byte file is
	// never complete on either rule, and a manifest row without a
	// size (SizeBytes <= 0) is complete when a nonzero file of that
	// name exists.
	big := File{Name: "goinaction.pdf", Fmt: "PDF", SizeBytes: 9010728}
	cases := []struct {
		desc  string
		file  File
		found map[string]int64
		want  bool
	}{
		{"at size is complete", big,
			map[string]int64{"goinaction.pdf": 9010728}, true},
		{"one byte under is not", big,
			map[string]int64{"goinaction.pdf": 9010727}, false},
		{"zero-byte stub is not", big,
			map[string]int64{"goinaction.pdf": 0}, false},
		{"absent is not", big, map[string]int64{}, false},
		{"no size, nonzero file is", File{Name: "goinaction.pdf", Fmt: "PDF"},
			map[string]int64{"goinaction.pdf": 4466033}, true},
		{"no size, zero-byte file is not", File{Name: "goinaction.pdf", Fmt: "PDF"},
			map[string]int64{"goinaction.pdf": 0}, false},
	}
	for _, c := range cases {
		if got := c.file.Complete(c.found); got != c.want {
			t.Errorf("%s: Complete = %v, want %v", c.desc, got, c.want)
		}
	}
}

func TestProductRemainingNames(t *testing.T) {
	// Three files, three disk states: a.pdf at size, b.epub a
	// zero-byte stub (ports test_empty_file_does_not_count_as_present),
	// c.cbz absent. Remaining names the not-complete files in manifest
	// order.
	p := Product{Name: "Go in Action", Item: 1, Files: []File{
		{Name: "goinaction.pdf", Fmt: "PDF", SizeBytes: 10},
		{Name: "goinaction.epub", Fmt: "EPUB", SizeBytes: 10},
		{Name: "goinaction.cbz", Fmt: "CBZ", SizeBytes: 10},
	}}
	dir := t.TempDir()
	writeFound(t, dir, "goinaction.pdf", 10)
	writeFound(t, dir, "goinaction.epub", 0)
	found := ScanFound(dir)
	if p.Complete(found) {
		t.Errorf("Complete = true with a stub and an absent file, want false")
	}
	rem := p.Remaining(found)
	if len(rem) != 2 {
		t.Fatalf("Remaining has %d files, want 2", len(rem))
	}
	for i, want := range []string{"goinaction.epub", "goinaction.cbz"} {
		if rem[i].Name != want {
			t.Errorf("Remaining[%d].Name = %q, want %q (manifest order)",
				i, rem[i].Name, want)
		}
	}
}

func TestStrayFilesIgnored(t *testing.T) {
	// Extra files — a foreign format and same-format strays — match
	// no expected row, so they cannot mask a missing file, and their
	// presence never breaks an otherwise complete product. d.pdf and
	// c.epub stay absent while extra1.pdf/extra2.pdf sit on disk at
	// full size: a lenient same-extension matcher would wrongly read
	// those strays as the missing pdf row — the disk name comes from
	// the signed URL, the manifest name from the page parse, so lenient
	// matching is a plausible future refactor this test must survive.
	// b.pdf sits in a subfolder: the record matches by name anywhere
	// under the bundle folder, as humble-cli writes under product
	// subfolders. Ports test_stray_files_do_not_inflate_counts and
	// test_overcount_does_not_mask_undercount.
	p := Product{Name: "Go in Action", Item: 1, Files: []File{
		{Name: "a.pdf", Fmt: "PDF", SizeBytes: 10},
		{Name: "b.pdf", Fmt: "PDF", SizeBytes: 10},
		{Name: "d.pdf", Fmt: "PDF", SizeBytes: 10},
		{Name: "c.epub", Fmt: "EPUB", SizeBytes: 10},
	}}
	dir := t.TempDir()
	writeFound(t, dir, "a.pdf", 10)
	writeFound(t, filepath.Join(dir, "Go in Action"), "b.pdf", 10)
	writeFound(t, dir, "extra1.pdf", 10)
	writeFound(t, dir, "extra2.pdf", 10)
	writeFound(t, dir, "notes.txt", 3)
	found := ScanFound(dir)
	if p.Complete(found) {
		t.Errorf("Complete = true with d.pdf and c.epub missing, want false")
	}
	rem := p.Remaining(found)
	if len(rem) != 2 {
		t.Fatalf("Remaining has %d files, want 2", len(rem))
	}
	for i, want := range []string{"d.pdf", "c.epub"} {
		if rem[i].Name != want {
			t.Errorf("Remaining[%d].Name = %q, want %q (manifest order): same-format strays must not complete the missing rows",
				i, rem[i].Name, want)
		}
	}
	writeFound(t, dir, "d.pdf", 10)
	writeFound(t, dir, "c.epub", 10)
	if !p.Complete(ScanFound(dir)) {
		t.Errorf("Complete = false with every expected file at size, want true despite strays")
	}
}

func TestBundleViewFormatFilter(t *testing.T) {
	// --formats pdf drops the epub-only product from the view and
	// filters the kept product's files to pdf. The view carries Item
	// unchanged (the download loop passes it as humble-cli's -i
	// number), and it is a copy: the receiver's own files stay
	// unfiltered for later views.
	b := Bundle{Name: "Math for Programmers", Key: keyA, Products: []Product{
		{Name: "Go in Action", Item: 1, Files: []File{
			{Name: "goinaction.pdf", Fmt: "PDF", SizeBytes: 9010728},
			{Name: "goinaction.epub", Fmt: "EPUB", SizeBytes: 4466033},
		}},
		{Name: "Epub Only", Item: 2, Files: []File{
			{Name: "epubonly.epub", Fmt: "EPUB", SizeBytes: 100},
		}},
	}}
	view := b.View([]string{"pdf"})
	if len(view) != 1 {
		t.Fatalf("View(formats pdf) kept %d products, want 1 (epub-only drops)", len(view))
	}
	if view[0].Name != "Go in Action" || view[0].Item != 1 {
		t.Errorf("view product = {Name: %q, Item: %d}, want {Go in Action, 1}",
			view[0].Name, view[0].Item)
	}
	if len(view[0].Files) != 1 || view[0].Files[0].Name != "goinaction.pdf" {
		t.Errorf("view files = %v, want only goinaction.pdf", view[0].Files)
	}
	if n := len(b.Products[0].Files); n != 2 {
		t.Errorf("receiver product now has %d files, want 2: the view must copy, not filter in place", n)
	}
	// The set lowercases both sides, so an upper-case request matches
	// the same rows.
	if v := b.View([]string{"PDF"}); len(v) != 1 || len(v[0].Files) != 1 {
		t.Errorf(`View(["PDF"]) = %v, want the same single pdf row as View(["pdf"])`, v)
	}
}

func TestScanFoundMissingDir(t *testing.T) {
	// A bundle never downloaded has no folder. The scan reports an
	// empty map, never an error: an absent folder reads as "nothing
	// found". Ports test_missing_folder_counts_zero.
	got := ScanFound(filepath.Join(t.TempDir(), "no_such_bundle"))
	if len(got) != 0 {
		t.Errorf("ScanFound of a missing dir = %v, want empty", got)
	}
}

func TestRecordTwoBundlesIndependent(t *testing.T) {
	// Two bundles under one out root, the same expected file name in
	// both: each bundle scans only its own folder, so the first
	// bundle's copy completes no row of the second. Closes the
	// AGENTS.md test pin (two bundles under one out root count
	// independently).
	root := t.TempDir()
	first := Bundle{Name: "Math for Programmers", Key: keyA, Products: []Product{{
		Name: "Go in Action", Item: 1,
		Files: []File{{Name: "goinaction.pdf", Fmt: "PDF", SizeBytes: 10}},
	}}}
	second := Bundle{Name: "Other Bundle", Key: keyB, Products: []Product{{
		Name: "Go in Action", Item: 1,
		Files: []File{{Name: "goinaction.pdf", Fmt: "PDF", SizeBytes: 10}},
	}}}
	writeFound(t, filepath.Join(root, first.Name), "goinaction.pdf", 10)

	if !first.Products[0].Complete(ScanFound(filepath.Join(root, first.Name))) {
		t.Errorf("first bundle incomplete, want complete")
	}
	found := ScanFound(filepath.Join(root, second.Name))
	if second.Products[0].Complete(found) {
		t.Errorf("second bundle complete with no folder, want incomplete")
	}
	if rem := second.Products[0].Remaining(found); len(rem) != 1 || rem[0].Name != "goinaction.pdf" {
		t.Errorf("second bundle Remaining = %v, want [goinaction.pdf]", rem)
	}
}
