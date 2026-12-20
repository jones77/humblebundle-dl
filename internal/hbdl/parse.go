package hbdl

import (
	"encoding/json"
	"regexp"
	"strings"
)

// File is one downloadable file of a product. SizeBytes is byte-exact
// (probe evidence 2026-12-19: 9010728 renders as "8.6 MB"), so the
// manifest cache can verify files by size, not only by count.
type File struct {
	Name      string `json:"name"`
	Fmt       string `json:"fmt"`
	SizeBytes int64  `json:"size_bytes"`
}

// Product is one product row of a bundle's entitlements. Item is the
// product's position in the payload order, the -i number humble-cli
// takes on the command line.
type Product struct {
	Name  string `json:"name"`
	Item  int    `json:"item"`
	Files []File `json:"files"`
}

// Bundle is one purchase from the library index. Name keeps the
// Chrome Save-As ":" -> "_" form so existing download folders are
// detected, not re-downloaded. Key is the per-user, per-purchase
// library uuid — never publish real ones.
type Bundle struct {
	Name     string    `json:"name"`
	Key      string    `json:"key"`
	Products []Product `json:"products"`
}

// uuidRE mirrors _UUID_RE in hb_download.py: a canonical uuid.
const uuidRE = `[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`

// itemRE ports _ITEM_RE from hb_download.py. The uuid + title capture
// is anchored at `\",\"subTitle` so it cannot cross a field boundary:
// the index page carries other id+title flight objects before
// bundleItems, and a capture able to cross `\"` bridges ~93 KB of
// flight rows into one garbage "title" (live evidence 2026-12-19).
// The Python title group `(?:[^\\]|\\(?!"))*?` uses a negative
// lookahead, which Go's RE2 engine rejects at compile time; the
// `(?:[^\\]|\\[^"])*?` here accepts the same language (every backslash
// inside the capture is followed by a non-quote) and compiles.
var itemRE = regexp.MustCompile(
	`\\"id\\":\\"(` + uuidRE + `)\\",\\"title\\":\\"((?:[^\\]|\\[^"])*?)\\",\\"subTitle`)

// ParseIndex extracts one Bundle per bundleItems row of the library
// index page. The index is a Next.js RSC page: the bundle rows ride in
// self.__next_f.push script rows as escaped JSON, so the captured
// title keeps its \uXXXX escapes until json.Unmarshal of a quoted
// string decodes it. Name replaces ":" with "_" (folder continuity);
// Products stays nil — the bundle's detail-page parse fills it.
//
// A login wall carries no bundleItems row, so nil means "check the
// cookie", not "empty library".
func ParseIndex(html string) []Bundle {
	var bundles []Bundle
	for _, m := range itemRE.FindAllStringSubmatch(html, -1) {
		var name string
		if err := json.Unmarshal([]byte(`"`+m[2]+`"`), &name); err != nil {
			// Unreachable on well-formed flight rows (their escapes are
			// valid JSON); a row that still fails to decode means a
			// malformed render, and these RSC pages vary per fetch.
			// Skip it — a re-run re-reads the page.
			continue
		}
		bundles = append(bundles, Bundle{
			Name: strings.ReplaceAll(name, ":", "_"),
			Key:  m[1],
		})
	}
	return bundles
}
