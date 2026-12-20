package hbdl

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// wantUA and wantAccept are literal copies of the header values that
// hb_download.py sends in _http_get (lines 96-102). They deliberately
// do not reference the constants in fetch.go: if a constant drifts
// from the ported value, this test must fail.
const (
	wantUA = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	wantAccept = "text/html,application/xhtml+xml," +
		"application/xml;q=0.9,*/*;q=0.8"
)

func TestGetPageSendsCookieAndUA(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Assert inside the handler: t.Errorf is safe from any
		// goroutine, and the handler runs once, during the single GET.
		if got := r.Header.Get("Cookie"); got != goodCookie {
			t.Errorf("request Cookie = %q, want %q", got, goodCookie)
		}
		if got := r.Header.Get("User-Agent"); got != wantUA {
			t.Errorf("request User-Agent = %q, want %q", got, wantUA)
		}
		if got := r.Header.Get("Accept"); got != wantAccept {
			t.Errorf("request Accept = %q, want %q", got, wantAccept)
		}
		if got := r.Header.Get("Accept-Language"); got != "en-US,en;q=0.9" {
			t.Errorf("request Accept-Language = %q, want %q", got, "en-US,en;q=0.9")
		}
		fmt.Fprint(w, "<html>ok</html>")
	}))
	defer srv.Close()

	body, err := GetPage(srv.URL, goodCookie)
	if err != nil {
		t.Fatalf("GetPage(%q, cookie) error: %v", srv.URL, err)
	}
	if body != "<html>ok</html>" {
		t.Errorf("GetPage body = %q, want %q", body, "<html>ok</html>")
	}
}

func TestGetPageHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()

	body, err := GetPage(srv.URL, goodCookie)
	if err == nil {
		t.Fatalf("GetPage(%q, cookie) = %q, want error", srv.URL, body)
	}
	msg := err.Error()
	if !strings.Contains(msg, "HTTP 500") {
		t.Errorf("error %q does not report the HTTP status", msg)
	}
	// The cookie must never appear in error text.
	if strings.Contains(msg, goodCookie) {
		t.Errorf("error %q leaks the cookie value", msg)
	}
	if body != "" {
		t.Errorf("GetPage body = %q, want empty on error", body)
	}
}
