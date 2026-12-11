package cakefs

import (
	"strings"
	"testing"
)

// Ports: Utility/Fs/PathTest::testNormalize, Utility/Fs/PathTest::testNormalizeWithTrailing
//
// Normalize is what makes Windows and Unix paths comparable for
// MakeRelative and Matches, and "/" turning into "" without trailing is
// CakePHP's rule, not filepath.Clean's.
func TestNormalize(t *testing.T) {
	cases := []struct {
		in       string
		trailing bool
		want     string
	}{
		{`path\to\file`, false, "path/to/file"},
		{"path/to/file", false, "path/to/file"},
		{`C:\Windows\System`, false, "C:/Windows/System"},
		{"path/to/dir/", false, "path/to/dir"},
		{"path/to/dir/", true, "path/to/dir/"},
		{"path/to/dir", true, "path/to/dir/"},
		{"/", true, "/"},
		{"/", false, ""},
		{"", true, ""},
		{`a//b\\\c///`, false, "a/b/c"},
		{"./a/../b", false, "./a/../b"},
	}
	for _, c := range cases {
		if got := Normalize(c.in, c.trailing); got != c.want {
			t.Errorf("Normalize(%q, %v) = %q, want %q", c.in, c.trailing, got, c.want)
		}
	}
}

// Ports: Utility/Fs/PathTest::testMakeRelative
//
// Generated code and asset paths are printed relative to the project;
// Windows paths must give the same answer as Unix ones.
func TestMakeRelative(t *testing.T) {
	cases := []struct{ path, from, want string }{
		{"/var/www/src/Model/Table.php", "/var/www", "src/Model/Table.php"},
		{"/var/www/src/file.php", "/var/www/", "src/file.php"},
		{"/var/www", "/var/www", ""},
		{`C:\project\src\file.php`, `C:\project`, "src/file.php"},
		{"/var/other/path", "/var/www", "../other/path"},
		{"/a", "/a/b/c", "../.."},
		{"x/y", "", "../x/y"},
	}
	for _, c := range cases {
		if got := MakeRelative(c.path, c.from); got != c.want {
			t.Errorf("MakeRelative(%q, %q) = %q, want %q", c.path, c.from, got, c.want)
		}
	}
}

// Ports: Utility/Fs/PathTest::testJoin
//
// Join only trims slashes where segments meet, so absolute paths stay
// absolute and empty segments do not double the separator.
func TestJoin(t *testing.T) {
	cases := []struct {
		in   []string
		want string
	}{
		{[]string{"path", "to", "file"}, "path/to/file"},
		{[]string{"/absolute", "path", "file"}, "/absolute/path/file"},
		{[]string{"path/", "/to/", "/file"}, "path/to/file"},
		{[]string{`path\`, `\to\`, `\file`}, "path/to/file"},
		{nil, ""},
		{[]string{"path"}, "path"},
		{[]string{"path", "", "file"}, "path/file"},
		{[]string{"a", "b/"}, "a/b/"},
		{[]string{"a", ".."}, "a/.."},
	}
	for _, c := range cases {
		if got := Join(c.in...); got != c.want {
			t.Errorf("Join(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// Ports: Utility/Fs/PathTest::testMatches
//
// Matches is the glob the finder's path filters use: "*" stays inside
// one segment, "**" crosses them, and regexp syntax in a pattern is
// literal.
func TestMatches(t *testing.T) {
	cases := []struct {
		pattern, path string
		want          bool
	}{
		{"*.php", "file.php", true},
		{"*.php", "file.txt", false},
		{"src/**/*.php", "src/Model/Table.php", true},
		{"vendor/**", "vendor/lib/file.php", true},
		{"tests/**", "src/file.php", false},
		{"src/*/Table.php", "src/Model/Table.php", true},
		{"**/file.php", "deep/nested/path/file.php", true},
		// Beyond the reference test.
		{"*.php", "src/file.php", false},
		{"?.txt", "a.txt", true},
		{"?.txt", "ab.txt", false},
		{"?.txt", "/.txt", false},
		{"a.b", "axb", false},
		{"(a)+", "(a)+", true},
		{`src\*.php`, "src/x.php", true},
		{"*.php", "file.php\n", true},
		{"*.php", "file.php\n\n", false},
		{"**", "a\nb", false},
		// One byte, not one character, as in PCRE without the u modifier.
		{"?.txt", "é.txt", false},
		{"??.txt", "é.txt", true},
		{"é*", "été", true},
	}
	for _, c := range cases {
		if got := Matches(c.pattern, c.path); got != c.want {
			t.Errorf("Matches(%q, %q) = %v, want %v", c.pattern, c.path, got, c.want)
		}
	}
}

// FuzzMatches checks that Matches never panics and that a pattern
// without wildcards matches exactly its normalized self.
func FuzzMatches(f *testing.F) {
	f.Add("src/**/*.php", "src/Model/Table.php")
	f.Add("?é", "\xffé")
	f.Fuzz(func(t *testing.T, pattern, path string) {
		_ = Matches(pattern, path)
		if !strings.ContainsAny(path, "*?\n") && !Matches(path, path) {
			t.Errorf("Matches(%q, %q) = false", path, path)
		}
	})
}
