package hbdl

import (
	"fmt"
	"io"
	"net/http"
	"time"
)

// LibraryURL is the Humble library index page. It is a package var so
// tests can point it at an httptest server instead of the live site.
var LibraryURL = "https://www.humblebundle.com/home/library"

// userAgent mirrors _UA in hb_download.py: desktop Chrome on Linux.
// The Nov 2026 site rebuild serves its RSC pages to browser agents.
const userAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 " +
	"(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

// GetPage GETs url with browser headers and the session cookie, and
// returns the response body as a string.
//
// cookie is the full "ory_session_<suffix>=<value>" pair, the only
// working auth since the Nov 2026 rebuild removed the JSON API. Each
// call makes exactly one GET: Humble's ToS forbid faster-than-human
// automation, so callers keep requests serial. Error text carries the
// URL and status only, never the cookie.
func GetPage(url, cookie string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return "", fmt.Errorf("GET %s: %w", url, err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,"+
		"application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("Cookie", cookie)

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("GET %s: %w", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= http.StatusBadRequest {
		return "", fmt.Errorf("GET %s: HTTP %d", url, resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("GET %s: %w", url, err)
	}
	// The body is returned unmodified as a string. The RSC pages carry
	// stray invalid bytes around their script rows; Go's regexp engine
	// reads those as U+FFFD while matching, so no decode pre-pass is
	// needed (hb_download.py used decode errors="replace" for this).
	return string(body), nil
}
