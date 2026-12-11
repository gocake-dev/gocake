package routing

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"sync"
)

var router struct {
	mu          sync.RWMutex
	fullBaseURL string
}

// SetFullBaseURL sets the application's public base URL, such as
// "https://blog.example.com" (Router::fullBaseUrl with an argument). Full
// URLs and redirects are built from it, never from the request's Host
// header, which a client chooses. It must be an absolute http or https
// URL without query or fragment; a trailing slash is dropped. "" unsets
// it: full URLs are then paths only, and URL arrays with a Scheme, Host
// or Port but no Host fail with ErrNoHost. With it set, such URLs take
// its host, and its path when they take its host.
func SetFullBaseURL(base string) error {
	base = strings.TrimRight(base, "/")
	if base != "" {
		u, err := url.Parse(base)
		if err != nil {
			return fmt.Errorf("full base URL: %w", err)
		}
		if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			return fmt.Errorf("full base URL %q: want http(s)://host[:port][/path]", base)
		}
	}
	router.mu.Lock()
	defer router.mu.Unlock()
	router.fullBaseURL = base
	return nil
}

// FullBaseURL returns the base URL set with SetFullBaseURL, "" when none
// is set (Router::fullBaseUrl). CakePHP falls back to the request's host;
// gocake does not, because the Host header is the client's to choose.
func FullBaseURL() string {
	router.mu.RLock()
	defer router.mu.RUnlock()
	return router.fullBaseURL
}

// URL returns the URL for a string target, Router::url with a string:
// targets with a scheme ("https://...", see hasScheme), "javascript:",
// "mailto:", "tel:" and "sms:" targets, protocol-relative targets
// ("//host") and fragment or query targets ("#top", "?page=2") are
// returned unchanged; anything else is a path on this application, made
// absolute ("/" is added in front, then each "//" before the query or
// fragment becomes "/" in one pass, and a leading run of slashes and
// backslashes becomes one "/") and, when full is true, prefixed with
// FullBaseURL. URL arrays are reverse routed by RouteCollection.URL and
// URLFor.
func URL(target string, full bool) string {
	if externalTarget(target) {
		return target
	}
	out := "/" + target
	path, rest := out, ""
	if i := strings.IndexAny(out, "?#"); i >= 0 {
		path, rest = out[:i], out[i:]
	}
	// One pass, as PHP's str_replace, but on the path only: a query such
	// as ?next=https://x keeps its "//".
	out = strings.ReplaceAll(path, "//", "/") + rest
	// Browsers read a backslash as "/", so `/\evil.com` would leave the site as
	// "//evil.com" does. Unlike PHP, a leading run of slashes and
	// backslashes becomes one "/": a path stays a path.
	if trimmed := strings.TrimLeft(out, `/\`); len(trimmed) < len(out)-1 {
		out = "/" + trimmed
	}
	if full {
		out = FullBaseURL() + out
	}
	return out
}

// schemePattern matches a URL that starts with a scheme and "://"
// ("https://", "svn+ssh://", case-insensitively) or with "://" alone.
// It is the one test of URL, Normalize and RouteCollection.URL, where PHP
// has three (str_contains "://", `^[a-z][a-z0-9+\-.]*://`i and
// `^[a-z\-]+://`), so that all agree on "HTTPS://x".
var schemePattern = regexp.MustCompile(`(?i)^(?:[a-z][a-z0-9+\-.]*)?://`)

// hasScheme reports whether target starts with a scheme and "://".
func hasScheme(target string) bool { return schemePattern.MatchString(target) }

// Normalize returns a string URL in its canonical local form,
// Router::normalize: a URL with a scheme is returned unchanged; anything
// else gets a leading "/", every run of slashes becomes one, and a
// trailing "/" is dropped ("users//logout/" is "/users/logout"; "" is
// "/"). There is no request base path to strip yet (no App.base).
func Normalize(target string) string {
	if hasScheme(target) {
		return target
	}
	out := "/" + target
	for strings.Contains(out, "//") {
		out = strings.ReplaceAll(out, "//", "/")
	}
	out = strings.TrimSuffix(out, "/")
	if out == "" {
		return "/"
	}
	return out
}

func externalTarget(target string) bool {
	for _, prefix := range []string{"javascript:", "mailto:", "tel:", "sms:", "#", "?", "//"} {
		if strings.HasPrefix(target, prefix) {
			return true
		}
	}
	return hasScheme(target)
}
