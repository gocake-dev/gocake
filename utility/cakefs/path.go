package cakefs

import (
	"regexp"
	"strings"
)

// Normalize converts backslashes to forward slashes and collapses runs of
// slashes. Without trailing the result has no trailing slash (so "/"
// becomes ""); with trailing a non-empty result ends in exactly one.
// It is CakePHP's Path::normalize: no "." or ".." is resolved.
func Normalize(path string, trailing bool) string {
	path = strings.ReplaceAll(path, `\`, "/")
	var b strings.Builder
	b.Grow(len(path))
	for i := 0; i < len(path); i++ {
		if path[i] == '/' && i > 0 && path[i-1] == '/' {
			continue
		}
		b.WriteByte(path[i])
	}
	normalized := b.String()
	if !trailing {
		return strings.TrimRight(normalized, "/")
	}
	if normalized != "" && !strings.HasSuffix(normalized, "/") {
		normalized += "/"
	}
	return normalized
}

// MakeRelative returns path relative to from, both normalized first:
// ".." for each segment of from past their common start, then the rest
// of path. Segments are compared byte for byte; the file system is not
// consulted.
func MakeRelative(path, from string) string {
	pathParts := strings.Split(strings.Trim(Normalize(path, false), "/"), "/")
	fromParts := strings.Split(strings.Trim(Normalize(from, false), "/"), "/")
	common := 0
	for common < min(len(pathParts), len(fromParts)) && pathParts[common] == fromParts[common] {
		common++
	}
	parts := make([]string, 0, len(fromParts)-common+len(pathParts)-common)
	for range len(fromParts) - common {
		parts = append(parts, "..")
	}
	parts = append(parts, pathParts[common:]...)
	return strings.Join(parts, "/")
}

// Join joins segments with single forward slashes, turning backslashes
// into forward slashes. Unlike path.Join it keeps "." and ".." and only
// trims the slashes where two segments meet, so a leading slash on the
// first segment and a trailing one on the last are kept.
func Join(segments ...string) string {
	if len(segments) == 0 {
		return ""
	}
	result := strings.ReplaceAll(segments[0], `\`, "/")
	for _, segment := range segments[1:] {
		segment = strings.ReplaceAll(segment, `\`, "/")
		result = strings.TrimRight(result, "/") + "/" + strings.TrimLeft(segment, "/")
	}
	return result
}

// Matches reports whether path matches the glob pattern, both
// normalized first. "**" matches any run of bytes (slashes included,
// newlines not), "*" any run of bytes other than "/", "?" one byte other
// than "/"; everything else is literal. Like CakePHP's byte-mode PCRE
// match, "?" matches a single byte, not a multi-byte character, and the
// match may end before one final newline in path.
func Matches(pattern, path string) bool {
	re := compileGlob(pattern)
	if re == nil {
		return false
	}
	return matchGlob(re, path)
}

func compileGlob(pattern string) *regexp.Regexp {
	quoted := regexp.QuoteMeta(bytesAsRunes(Normalize(pattern, false)))
	quoted = strings.NewReplacer(`\*\*`, ".*", `\*`, "[^/]*", `\?`, "[^/]").Replace(quoted)
	re, err := regexp.Compile(`^` + quoted + `\n?$`)
	if err != nil {
		// QuoteMeta output with the three replacements is always valid.
		return nil
	}
	return re
}

func matchGlob(re *regexp.Regexp, path string) bool {
	return re != nil && re.MatchString(bytesAsRunes(Normalize(path, false)))
}

// bytesAsRunes encodes each byte of s as the rune of the same value, so
// that a regular expression sees one character per byte, as PCRE does
// without the u modifier.
func bytesAsRunes(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		b.WriteRune(rune(s[i]))
	}
	return b.String()
}
