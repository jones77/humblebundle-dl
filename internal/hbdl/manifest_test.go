package hbdl

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// sampleManifest is the round-trip fixture: one bundle (synthetic
// keyA), one product, two files with byte-exact sizes, as the parse
// layer records them.
func sampleManifest() Manifest {
	return Manifest{
		Version: ManifestVersion,
		Bundles: []Bundle{{
			Name: "Math for Programmers",
			Key:  keyA,
			Products: []Product{{
				Name: "Go in Action",
				Item: 1,
				Files: []File{
					{Name: "goinaction.pdf", Fmt: "PDF", SizeBytes: 9010728},
					{Name: "goinaction.epub", Fmt: "EPUB", SizeBytes: 4466033},
				},
			}},
		}},
	}
}

func TestManifestRoundtrip(t *testing.T) {
	// Save one bundle, two files; load back; the structs must match
	// exactly. Ports test_save_load_roundtrip.
	path := filepath.Join(t.TempDir(), "manifest.json")
	m := sampleManifest()
	if err := SaveManifest(path, m); err != nil {
		t.Fatalf("SaveManifest(%q) error: %v", path, err)
	}
	got, err := LoadManifest(path)
	if err != nil {
		t.Fatalf("LoadManifest(%q) error: %v", path, err)
	}
	if got.Version != ManifestVersion {
		t.Errorf("loaded manifest Version = %d, want %d", got.Version, ManifestVersion)
	}
	if !reflect.DeepEqual(got, m) {
		t.Errorf("loaded manifest round-trip mismatch:\n got %+v\nwant %+v", got, m)
	}
}

func TestManifestMode0600(t *testing.T) {
	// The manifest holds uuids and the purchase list, so it is private
	// like the cookie file. Ports test_manifest_file_mode_600.
	path := filepath.Join(t.TempDir(), "manifest.json")
	if err := SaveManifest(path, Manifest{Version: ManifestVersion}); err != nil {
		t.Fatalf("SaveManifest(%q) error: %v", path, err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("os.Stat(%q) error: %v", path, err)
	}
	if got := fi.Mode().Perm(); got != 0o600 {
		t.Errorf("manifest mode = %o, want 600", got)
	}
}

func TestManifestRejectsV1(t *testing.T) {
	// Today's v1 cache is a top-level array of {"name","key","files"}
	// rows. It must reject at the decode step (array vs object) with
	// the --refresh hint; no v1 detection special case exists.
	path := filepath.Join(t.TempDir(), "manifest.json")
	v1 := `[{"name":"Math for Programmers","key":"` + keyA +
		`","files":[{"fmt":"PDF","size_mb":19}]}]`
	if err := os.WriteFile(path, []byte(v1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadManifest(path); err == nil {
		t.Fatalf("LoadManifest of a v1-shaped file succeeded, want reject")
	} else if msg := err.Error(); !strings.Contains(msg, "--refresh") {
		t.Errorf("error %q does not tell the user to run --refresh", msg)
	}
}

func TestManifestRejectsWrongVersion(t *testing.T) {
	// A versioned object that is not version 2 (here: a future
	// format) rejects with the exact copy the plan pins.
	path := filepath.Join(t.TempDir(), "manifest.json")
	if err := os.WriteFile(path, []byte(`{"version":3,"bundles":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadManifest(path); err == nil {
		t.Fatalf("LoadManifest of a version-3 file succeeded, want reject")
	} else if msg, want := err.Error(), "manifest is not version 2; run --refresh"; msg != want {
		t.Errorf("error = %q, want exact copy %q", msg, want)
	}
}

func TestManifestRejectsUnknownFields(t *testing.T) {
	// Strict shape: an unknown top-level key rejects instead of being
	// silently dropped.
	path := filepath.Join(t.TempDir(), "manifest.json")
	bad := `{"version":2,"bundles":[{"name":"Math for Programmers","key":"` +
		keyA + `","products":[]}],"extra":1}`
	if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadManifest(path); err == nil {
		t.Fatalf("LoadManifest with an unknown field succeeded, want reject")
	} else if msg := err.Error(); !strings.Contains(msg, "--refresh") {
		t.Errorf("error %q does not tell the user to run --refresh", msg)
	}
}

func TestSaveCreatesParentDirs(t *testing.T) {
	// Review Focus 4: on a fresh machine ~/.config/humblebundle does
	// not exist; the save must create every missing level.
	path := filepath.Join(t.TempDir(), "a", "b", "m.json")
	if err := SaveManifest(path, Manifest{Version: ManifestVersion}); err != nil {
		t.Fatalf("SaveManifest(%q) error: %v", path, err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("saved manifest not present: %v", err)
	}
}

func TestManifestHasNoCookie(t *testing.T) {
	// Invariant: the manifest cache never holds the cookie. The
	// struct has no cookie field; this pins it against future growth.
	// Ports test_manifest_contains_no_cookie.
	path := filepath.Join(t.TempDir(), "manifest.json")
	if err := SaveManifest(path, sampleManifest()); err != nil {
		t.Fatalf("SaveManifest(%q) error: %v", path, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) error: %v", path, err)
	}
	// The file must really hold the fixture, or the no-cookie check
	// below would pass vacuously.
	if !strings.Contains(string(data), `"version":2`) {
		t.Fatalf("saved manifest lacks the version wrapper:\n%s", data)
	}
	if strings.Contains(string(data), "ory_session_") {
		t.Errorf("saved manifest contains a cookie value:\n%s", data)
	}
}

func TestSaveWritesEmptyNotNil(t *testing.T) {
	// Ruling pin: SaveManifest normalizes nil Products/Files slices to
	// empty ones, so the file holds [] rather than null. A bundle
	// fresh from ParseIndex has nil Products until its detail page
	// fills them; a save at that point must still be valid JSON of
	// the v2 shape.
	path := filepath.Join(t.TempDir(), "manifest.json")
	m := Manifest{
		Version: ManifestVersion,
		Bundles: []Bundle{
			{Name: "Held Bundle", Key: keyB},
			{Name: "Math for Programmers", Key: keyA,
				Products: []Product{{Name: "Go in Action", Item: 1}}},
		},
	}
	if err := SaveManifest(path, m); err != nil {
		t.Fatalf("SaveManifest(%q) error: %v", path, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) error: %v", path, err)
	}
	content := string(data)
	for _, want := range []string{`"products":[]`, `"files":[]`} {
		if !strings.Contains(content, want) {
			t.Errorf("saved manifest lacks %s:\n%s", want, content)
		}
	}
	if strings.Contains(content, "null") {
		t.Errorf("saved manifest holds null; nil slices must write as []:\n%s", content)
	}
}
