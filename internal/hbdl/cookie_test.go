package hbdl

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const goodCookie = "ory_session_a=VAL"

// writeDefaultCookie writes value (plus a trailing newline) to
// <home>/.config/humblebundle/cookie so it behaves like the real
// default cookie file.
func writeDefaultCookie(t *testing.T, home, value string) {
	t.Helper()
	path := filepath.Join(home, ".config", "humblebundle", "cookie")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCookiePrecedence(t *testing.T) {
	const (
		envCookie     = "ory_session_env=ENVVAL"
		fileCookie    = "ory_session_file=FILEVAL"
		defaultCookie = "ory_session_def=DEFVAL"
	)

	// Each row pins one hop of cookieArg > HB_COOKIE > --cookie-file >
	// default file. "wins over" rows prove a higher source overrides the
	// lower ones; "selected with" rows prove the hop works when the lower
	// sources are absent. env "" falls through exactly like an unset
	// HB_COOKIE, so t.Setenv("HB_COOKIE", "") neutralizes the ambient
	// environment in every subtest.
	cases := []struct {
		name        string
		cookieArg   string
		env         string
		withFile    bool
		withDefault bool
		want        string
	}{
		{"arg wins over env, file, default", goodCookie, envCookie, true, true, goodCookie},
		{"env wins over file, default", "", envCookie, true, true, envCookie},
		{"file wins over default", "", "", true, true, fileCookie},
		{"default file used last", "", "", false, true, defaultCookie},
		{"arg selected with others unset", goodCookie, "", false, false, goodCookie},
		{"env selected with others unset", "", envCookie, false, false, envCookie},
		{"file selected with default absent", "", "", true, false, fileCookie},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("HB_COOKIE", tc.env)

			cookieFile := ""
			if tc.withFile {
				cookieFile = filepath.Join(t.TempDir(), "cookie.txt")
				if err := os.WriteFile(cookieFile, []byte(fileCookie), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.withDefault {
				writeDefaultCookie(t, home, defaultCookie)
			}

			got, err := ResolveCookie(tc.cookieArg, cookieFile)
			if err != nil {
				t.Fatalf("ResolveCookie(%q, %q) error: %v", tc.cookieArg, cookieFile, err)
			}
			if got != tc.want {
				t.Errorf("ResolveCookie(%q, %q) = %q, want %q",
					tc.cookieArg, cookieFile, got, tc.want)
			}
		})
	}
}

func TestCookieFileWhitespace(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("HB_COOKIE", "")
	cookieFile := filepath.Join(t.TempDir(), "cookie.txt")
	if err := os.WriteFile(cookieFile, []byte("ory_session_x=FILEVAL\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := ResolveCookie("", cookieFile)
	if err != nil {
		t.Fatalf("ResolveCookie(\"\", %q) error: %v", cookieFile, err)
	}
	if want := "ory_session_x=FILEVAL"; got != want {
		t.Errorf("ResolveCookie file read = %q, want %q (trailing newline stripped)", got, want)
	}
}

func TestCookieBareValueRejected(t *testing.T) {
	got, err := ResolveCookie("abc123noseparator", "")
	if err == nil {
		t.Fatalf("ResolveCookie(\"abc123noseparator\", \"\") = %q, want error", got)
	}
	if msg := err.Error(); !strings.Contains(msg, "_simpleauth_sess") {
		t.Errorf("error %q does not mention the legacy _simpleauth_sess rule", msg)
	}
}

func TestCookieForeignNameRejected(t *testing.T) {
	got, err := ResolveCookie("foo=bar", "")
	if err == nil {
		t.Fatalf("ResolveCookie(\"foo=bar\", \"\") = %q, want error", got)
	}
	if msg := err.Error(); !strings.Contains(msg, "ory_session_<suffix>=<value>") {
		t.Errorf("error %q does not state the ory_session_<suffix>=<value> rule", msg)
	}
	// The rejected value must never appear in the error text.
	if msg := err.Error(); strings.Contains(msg, "foo=bar") {
		t.Errorf("error %q leaks the rejected cookie value", msg)
	}
}

func TestCookieMissing(t *testing.T) {
	// Fresh HOME: no arg, no env, no --cookie-file, and the default path
	// points into an empty home.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HB_COOKIE", "")

	got, err := ResolveCookie("", "")
	if err == nil {
		t.Fatalf("ResolveCookie(\"\", \"\") = %q, want error", got)
	}
	msg := err.Error()
	for _, want := range []string{
		"--cookie",
		"--cookie-file",
		"HB_COOKIE",
		filepath.Join(home, ".config", "humblebundle", "cookie"),
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q does not list source %q", msg, want)
		}
	}
}
