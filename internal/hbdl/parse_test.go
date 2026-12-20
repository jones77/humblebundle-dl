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
