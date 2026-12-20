package hbdl

import (
	"io/fs"
	"path/filepath"
	"strings"
)

// ScanFound walks dir recursively and maps each file's base name to
// its size on disk. The record is derived, not stored: the disk is
// the truth, so this scan is the whole "found" side of it. A missing
// dir yields an empty map — an undownloaded bundle has no folder, and
// "nothing found" is a record, not a failure. The same file name in
// two folders keeps one entry; that is inherent to the name-based
// design (the payload carries no product-folder name, humble-cli owns
// folder naming), and no dedupe is layered on top.
func ScanFound(dir string) map[string]int64 {
	found := make(map[string]int64)
	// The callback returns nil for every walk error, so the walk
	// itself cannot fail; an unreadable directory contributes
	// nothing.
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		found[d.Name()] = info.Size()
		return nil
	})
	return found
}

// Complete reports whether the file is on disk in full. Only
// byte-exact sizes gate completeness; rounded display numbers never
// enter the manifest, so found[f.Name] must reach f.SizeBytes. A
// manifest row without a usable size (SizeBytes <= 0) is complete when
// a nonzero file of that name exists. A zero-byte file on disk is
// never complete on either rule: found maps name -> size, and 0
// reaches no positive size and is not nonzero — humble-cli creates
// the target before its first HEAD, so a killed run leaves a 0-byte
// stub that must not read as a download.
func (f File) Complete(found map[string]int64) bool {
	if f.SizeBytes > 0 {
		return found[f.Name] >= f.SizeBytes
	}
	return found[f.Name] > 0
}

// Complete reports whether every expected file of the product is on
// disk at size. One incomplete file makes the whole product
// incomplete.
func (p Product) Complete(found map[string]int64) bool {
	for _, f := range p.Files {
		if !f.Complete(found) {
			return false
		}
	}
	return true
}

// Remaining returns the product's files that are not Complete, in
// manifest order. nil means nothing remains.
func (p Product) Remaining(found map[string]int64) []File {
	var remaining []File
	for _, f := range p.Files {
		if !f.Complete(found) {
			remaining = append(remaining, f)
		}
	}
	return remaining
}

// View filters the bundle to the requested formats. Each returned
// product is a copy whose files keep only the formats in the set
// (membership is lowercased on both sides), and a product with no
// file left drops out entirely. A deliberate partial download
// (--formats pdf) must report OK, not MISSING, so callers verify
// against the view, never against the raw products. Item survives
// unchanged — the download loop passes it as humble-cli's -i number —
// and the receiver's slices are never mutated. An empty formats list
// filters everything out; the CLI layer exits 2 on an empty
// --formats before a view is ever built.
func (b Bundle) View(formats []string) []Product {
	set := make(map[string]bool, len(formats))
	for _, f := range formats {
		set[strings.ToLower(f)] = true
	}
	var view []Product
	for _, p := range b.Products {
		files := make([]File, 0, len(p.Files))
		for _, f := range p.Files {
			if set[strings.ToLower(f.Fmt)] {
				files = append(files, f)
			}
		}
		if len(files) == 0 {
			continue
		}
		q := p
		q.Files = files
		view = append(view, q)
	}
	return view
}
