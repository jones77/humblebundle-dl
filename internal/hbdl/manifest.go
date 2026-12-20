package hbdl

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// ManifestVersion is the on-disk manifest format version. v2 wraps
// the bundle list in a versioned object; the retired v1 cache (a bare
// top-level array) and any other shape reject at load with the
// --refresh hint.
const ManifestVersion = 2

// Manifest is the v2 library cache written by --refresh: the whole
// purchase list under a version wrapper. It holds purchase uuids and
// the purchase list, so it is personal data like the cookie file —
// mode 0600, and never a cookie value (the struct has no field for
// one, so nothing can leak into the file).
type Manifest struct {
	Version int      `json:"version"`
	Bundles []Bundle `json:"bundles"`
}

// SaveManifest writes m as compact JSON to path. The parent directory
// is created on demand because ~/.config/humblebundle/ may not exist
// on a fresh machine. The data lands in path+".tmp" (perm 0600 on
// create) and is renamed over the target, so no half-written manifest
// window exists and the target keeps 0600 from the tmp file.
func SaveManifest(path string, m Manifest) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create manifest directory: %w", err)
	}
	data, err := json.Marshal(nonNilManifest(m))
	if err != nil {
		return fmt.Errorf("encode manifest: %w", err)
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write manifest tmp %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("install manifest %s: %w", path, err)
	}
	return nil
}

// nonNilManifest returns a copy of m whose every slice is non-nil, so
// the encoded file holds [] rather than null: a product-less bundle
// writes "products":[], never "products":null. A copy, not an in-place
// fix — the caller keeps its own slices untouched. Load gives the
// empty form back, and callers treat nil and empty alike, so the
// round trip stays exact.
func nonNilManifest(m Manifest) Manifest {
	bundles := make([]Bundle, len(m.Bundles))
	for i, b := range m.Bundles {
		products := make([]Product, len(b.Products))
		for j, p := range b.Products {
			files := make([]File, len(p.Files))
			copy(files, p.Files)
			p.Files = files
			products[j] = p
		}
		b.Products = products
		bundles[i] = b
	}
	return Manifest{Version: m.Version, Bundles: bundles}
}

// LoadManifest reads and validates the v2 manifest at path. The decode
// is strict — DisallowUnknownFields — so a foreign-shape file (the v1
// array included) or a drifted one rejects instead of silently
// dropping data; no v1 special case exists, the shape fails on its
// own at the decode step. Every failure names the fix: re-run
// --refresh, which rebuilds the cache.
func LoadManifest(path string) (Manifest, error) {
	f, err := os.Open(path)
	if err != nil {
		return Manifest{}, fmt.Errorf("read manifest: %w; run --refresh", err)
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("decode manifest %s: %w; run --refresh", path, err)
	}
	if m.Version != ManifestVersion {
		return Manifest{}, fmt.Errorf("manifest is not version %d; run --refresh", ManifestVersion)
	}
	return m, nil
}
