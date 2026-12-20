// Package hbdl implements the hbdl tool's library logic.
package hbdl

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// DefaultCookiePath returns <UserHomeDir>/.config/humblebundle/cookie.
// Derived from os.UserHomeDir() at call time so tests can override HOME.
// With no home directory the result is relative; callers report it as-is.
func DefaultCookiePath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "humblebundle", "cookie")
}

// DefaultManifestPath returns <UserHomeDir>/.config/humblebundle/manifest.json.
func DefaultManifestPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "humblebundle", "manifest.json")
}

// ResolveCookie resolves the Humble session cookie.
//
// Precedence: cookieArg > the HB_COOKIE environment variable > cookieFile >
// DefaultCookiePath(). The value must be "ory_session_<suffix>=<value>":
// humble-cli sends a bare value as the legacy _simpleauth_sess cookie,
// which Humble retired with the Nov 2026 site rebuild. Error strings are
// fixed copy ported from hb_download.py; only the given paths appear in
// them, never a cookie value.
func ResolveCookie(cookieArg, cookieFile string) (string, error) {
	envCookie := os.Getenv("HB_COOKIE")
	value := ""
	switch {
	case cookieArg != "":
		value = cookieArg
	case envCookie != "":
		value = envCookie
	case cookieFile != "":
		v, err := readCookieFile(cookieFile)
		if err != nil {
			return "", err
		}
		value = v
	default:
		if path := DefaultCookiePath(); fileExists(path) {
			v, err := readCookieFile(path)
			if err != nil {
				return "", err
			}
			value = v
		}
	}

	if value == "" {
		return "", errors.New(
			"no cookie found. Supply --cookie, --cookie-file, HB_COOKIE, or " +
				DefaultCookiePath())
	}

	value = strings.TrimSpace(value)
	if !strings.HasPrefix(value, "ory_session_") || !strings.Contains(value, "=") {
		return "", errors.New(
			"cookie must be 'ory_session_<suffix>=<value>'.\n" +
				"humble-cli sends a bare value as the legacy _simpleauth_sess " +
				"cookie, which Humble retired with the Nov 2026 site rebuild.")
	}
	return value, nil
}

// readCookieFile reads the cookie file and strips surrounding whitespace.
// An unreadable file is an error naming only the path.
func readCookieFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", errors.New("cannot read cookie file: " + path)
	}
	return strings.TrimSpace(string(data)), nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
