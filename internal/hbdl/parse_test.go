package hbdl

import "testing"

// Synthetic library keys, the same pair tests/test_hb_download.py uses:
// deliberately not real purchase uuids, so the suite hard-codes no
// personal data.
const (
	keyA = "11111111-2222-3333-4444-555555555555"
	keyB = "99999999-9999-4999-8999-999999999999"
)

func TestParseIndexDecodesAndSanitizes(t *testing.T) {
	// Two bundleItems flight rows, page order preserved. The \u0026
	// escape must decode to "&" and the ":" must become "_"
	// (folder continuity: Chrome's Save-As wrote the old snapshot
	// stems that way, so existing download folders match only after
	// the substitution). Ports
	// test_fetch_library_parses_items_and_unescapes_amp and
	// test_fetch_library_sanitizes_colon_for_folder_continuity.
	body := `self.__next_f.push([1,"x\":\"bundleItems\":[{\"id\":\"11111111-2222-3333-4444-555555555555\",\"title\":\"Fighters \u0026 Arcade\",\"subTitle\":\"$undefined\"}]"]) ` +
		`self.__next_f.push([1,"x\":\"bundleItems\":[{\"id\":\"99999999-9999-4999-8999-999999999999\",\"title\":\"Capcom Cup: Fighters\",\"subTitle\":\"$undefined\"}]"])`

	got := ParseIndex(body)
	if len(got) != 2 {
		t.Fatalf("ParseIndex found %d bundles, want 2", len(got))
	}
	want := []struct{ name, key string }{
		{"Fighters & Arcade", keyA},
		{"Capcom Cup_ Fighters", keyB},
	}
	for i, w := range want {
		if got[i].Name != w.name || got[i].Key != w.key {
			t.Errorf("ParseIndex[%d] = {Name: %q, Key: %q}, want {Name: %q, Key: %q}",
				i, got[i].Name, got[i].Key, w.name, w.key)
		}
		if got[i].Products != nil {
			t.Errorf("ParseIndex[%d].Products = %v, want nil", i, got[i].Products)
		}
	}
}

func TestParseIndexSkipsNonBundleObjects(t *testing.T) {
	// The index carries other id+title flight objects before
	// bundleItems; they have no adjacent "subTitle". The title capture
	// must refuse to cross the `\",\"` field boundary, or it bridges
	// ~93 KB of flight rows into one garbage "title" (live evidence
	// 2026-12-19). Ports
	// test_fetch_library_skips_non_bundle_id_title_objects.
	body := `self.__next_f.push([1,"x\":\"something\":[{\"id\":\"99999999-9999-4999-8999-999999999999\",\"title\":\"Not A Bundle\",\"somethingElse\":\"$undefined\"}]"]) ` +
		`self.__next_f.push([1,"x\":\"bundleItems\":[{\"id\":\"11111111-2222-3333-4444-555555555555\",\"title\":\"Fighters \u0026 Arcade\",\"subTitle\":\"$undefined\"}]"])`

	got := ParseIndex(body)
	if len(got) != 1 {
		t.Fatalf("ParseIndex found %d bundles, want 1 (the decoy id+title object must be skipped)",
			len(got))
	}
	if got[0].Name != "Fighters & Arcade" || got[0].Key != keyA {
		t.Errorf(`ParseIndex[0] = {Name: %q, Key: %q}, want {Name: "Fighters & Arcade", Key: %q}`,
			got[0].Name, got[0].Key, keyA)
	}
}

func TestParseIndexEmptyOnLoginWall(t *testing.T) {
	// A logged-out index page carries no bundleItems row, so nil means
	// "check the cookie", not "empty library". Ports
	// test_fetch_library_empty_on_login_wall.
	if got := ParseIndex("<html>Sign in</html>"); got != nil {
		t.Errorf(`ParseIndex("<html>Sign in</html>") = %v, want nil`, got)
	}
}

func TestParseDetailProducts(t *testing.T) {
	// Synthetic page in the live payload shape (Ruling B): the
	// entitlements object rides in a self.__next_f.push row with every
	// quote page-escaped. Four entries in payload order: a key-tier
	// entry (no downloads at all), a "No Content" entry (a
	// downloadStruct row without url.web — its title also carries a
	// lone "}", probing the string-aware brace scan), and two real
	// products. Only the real products are kept and numbered 1..N.
	// fileSize is byte-exact (probe evidence 2026-12-19: 9010728
	// renders as "8.6 MB"); the parse must keep the bytes, never the
	// display number.
	body := `self.__next_f.push([1,"x\":{\"entitlements\":{\"downloads\":[` +
		`{\"type\":\"download_key\",\"id\":\"capcom\",\"title\":\"Keys Only\"},` +
		`{\"type\":\"download_drm_free\",\"id\":\"nocontent\",\"title\":\"No Content }\",\"downloads\":[{\"key\":\"ebook\",\"downloadStruct\":[{\"name\":\"PDF\",\"url\":{}}]}]},` +
		`{\"type\":\"download_drm_free\",\"id\":\"booka\",\"title\":\"Alpha Book\",\"downloads\":[{\"key\":\"ebook\",\"downloadStruct\":[{\"name\":\"EPUB\",\"url\":{\"web\":\"book.epub\"},\"fileSize\":9010728}]}]},` +
		`{\"type\":\"download_drm_free\",\"id\":\"bookb\",\"title\":\"Beta Book\",\"downloads\":[{\"key\":\"ebook\",\"downloadStruct\":[{\"name\":\"PDF\",\"url\":{\"web\":\"book.pdf\"},\"fileSize\":12362287}]}]}` +
		`]},\"createdAt\":\"2026-12-19T00:00:00Z\"}"])`

	got := ParseDetail(body)
	if len(got) != 2 {
		t.Fatalf("ParseDetail found %d products, want 2 (key-tier and No Content entries are not kept)", len(got))
	}
	want := []struct {
		name      string
		item      int
		fileName  string
		format    string
		sizeBytes int64
	}{
		{"Alpha Book", 1, "book.epub", "EPUB", 9010728},
		{"Beta Book", 2, "book.pdf", "PDF", 12362287},
	}
	for i, w := range want {
		if got[i].Name != w.name || got[i].Item != w.item {
			t.Errorf("ParseDetail[%d] = {Name: %q, Item: %d}, want {Name: %q, Item: %d}",
				i, got[i].Name, got[i].Item, w.name, w.item)
		}
		if len(got[i].Files) != 1 {
			t.Fatalf("ParseDetail[%d].Files has %d entries, want 1", i, len(got[i].Files))
		}
		f := got[i].Files[0]
		if f.Name != w.fileName || f.Fmt != w.format || f.SizeBytes != w.sizeBytes {
			t.Errorf("ParseDetail[%d].Files[0] = {Name: %q, Fmt: %q, SizeBytes: %d}, want {Name: %q, Fmt: %q, SizeBytes: %d}",
				i, f.Name, f.Fmt, f.SizeBytes, w.fileName, w.format, w.sizeBytes)
		}
	}
}

func TestParseDetailNoEntitlements(t *testing.T) {
	// A bad page render carries no entitlements token. nil is the
	// caller's cue to print a visible skip note — a zero-product
	// bundle must never read as a silent OK. (Review Focus 2.)
	if got := ParseDetail("<html>Sign in</html>"); got != nil {
		t.Errorf(`ParseDetail("<html>Sign in</html>") = %v, want nil`, got)
	}
}

func TestParseDetailBadRenderReturnsNil(t *testing.T) {
	// A region too broken to unmarshal must return nil — no panic, no
	// silent OK; the caller's zero-product bundle prints a visible
	// skip note and a re-run re-reads the page. The bare $undefined
	// placeholder (RSC flight rows carry those tokens unquoted) breaks
	// the region's JSON while its braces stay balanced, so the scan
	// still finds an object end and the unmarshal is what fails. A
	// title with a page-level escaped quote — the accepted boundary,
	// same as the index parse — corrupts the unescape the same way
	// and lands on the same nil via the brace-scan path.
	body := `self.__next_f.push([1,"x\":{\"entitlements\":{\"gamekey\":$undefined,\"downloads\":[{\"title\":\"Plain\",\"downloads\":[]}]}}"])`
	if got := ParseDetail(body); got != nil {
		t.Errorf("ParseDetail(bad render) = %v, want nil", got)
	}
}
