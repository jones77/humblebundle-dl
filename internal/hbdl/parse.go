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

// ParseDetail extracts the products of one bundle detail page. The
// page is a Next.js RSC page: the order data rides in
// self.__next_f.push script rows as page-escaped JSON, and the
// entitlements object holds one entry per product. Each kept entry's
// files come from its downloads[].downloadStruct[] rows: row name is
// the format, url.web the file name, fileSize the byte-exact size
// (probe evidence 2026-12-19: 9010728 bytes renders as "8.6 MB").
//
// Key-tier entries (no downloads) and "No Content" entries (rows
// without a url.web) yield no files. They are neither numbered nor
// returned. Item counts kept entries only, 1..N in payload order —
// the order that probed to match humble-cli's own -i numbers.
//
// A page without the token, or a render too broken to read, returns
// nil. The caller surfaces a zero-product bundle as a visible skip,
// never a silent OK. A title with a page-level escaped quote breaks
// the naive unescape (accepted boundary, as in the index parse) and
// lands on that nil path.
func ParseDetail(html string) []Product {
	off := strings.Index(html, "entitlements")
	if off < 0 {
		return nil
	}
	start := strings.LastIndex(html[:off], "{")
	if start < 0 {
		return nil
	}
	// The object end is unknown before the brace scan, so the unescape
	// covers the whole page tail. The scan cuts the object out of it.
	region := strings.ReplaceAll(html[start:], `\"`, `"`)
	end := objectEnd(region)
	if end < 0 {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(region[:end]), &m); err != nil {
		// Malformed render. These pages vary per fetch. Return no
		// products; a re-run re-reads the page.
		return nil
	}
	ents, _ := m["entitlements"].(map[string]any)
	entries, _ := ents["downloads"].([]any)
	var products []Product
	for _, raw := range entries {
		entry, _ := raw.(map[string]any)
		files := entryFiles(entry)
		if len(files) == 0 {
			continue
		}
		title, _ := entry["title"].(string)
		products = append(products, Product{
			Name:  title,
			Item:  len(products) + 1,
			Files: files,
		})
	}
	return products
}

// objectEnd returns the index just past the "}" that closes the object
// opening region[0], or -1 if the region never closes it. The scan is
// string-aware: a brace inside a JSON string never moves the depth
// (real titles carry them), and a backslash inside a string escapes
// the byte that follows it.
func objectEnd(region string) int {
	depth := 0
	inString := false
	for i := 0; i < len(region); i++ {
		c := region[i]
		if inString {
			switch c {
			case '\\':
				i++
			case '"':
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return -1
}

// entryFiles returns one File per downloadStruct row that carries a
// non-empty url.web. A row without one ("No Content") yields nothing,
// so the caller skips the whole entry. json.Unmarshal gives fileSize
// as float64; every integral value below 2^53 converts exactly, so
// int64 keeps the byte count exact.
func entryFiles(entry map[string]any) []File {
	var files []File
	groups, _ := entry["downloads"].([]any)
	for _, rawGroup := range groups {
		group, _ := rawGroup.(map[string]any)
		rows, _ := group["downloadStruct"].([]any)
		for _, rawRow := range rows {
			row, _ := rawRow.(map[string]any)
			url, _ := row["url"].(map[string]any)
			web, _ := url["web"].(string)
			if web == "" {
				continue
			}
			var size int64
			if f, ok := row["fileSize"].(float64); ok {
				size = int64(f)
			}
			name, _ := row["name"].(string)
			files = append(files, File{
				Name:      baseName(web),
				Fmt:       strings.ToUpper(name),
				SizeBytes: size,
			})
		}
	}
	return files
}

// baseName returns the substring after the last "/". url.web is a
// relative file name in the live payload (e.g. goinaction.pdf). The
// guard keeps a path-shaped value from leaking a directory into
// File.Name.
func baseName(web string) string {
	if i := strings.LastIndex(web, "/"); i >= 0 {
		return web[i+1:]
	}
	return web
}
