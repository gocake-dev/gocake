package utility

import (
	"errors"
	"reflect"
	"regexp"
	"testing"
)

var uuidPattern = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

// Ports: Utility/TextTest::testUuidGeneration, Utility/TextTest::testMultipleUuidGeneration
// UUIDs serve as primary keys, so they must have the canonical form and
// never repeat.
func TestUUID(t *testing.T) {
	seen := map[string]bool{}
	for range 1000 {
		u := UUID()
		if !uuidPattern.MatchString(u) {
			t.Fatalf("UUID() = %q, not canonical", u)
		}
		if u[14] != '4' || !regexp.MustCompile(`[89ab]`).MatchString(u[19:20]) {
			t.Fatalf("UUID() = %q, not version 4 / RFC 4122 variant", u)
		}
		if seen[u] {
			t.Fatalf("UUID() repeated %q", u)
		}
		seen[u] = true
	}
}

// Ports: Utility/TextTest::testUuidGenerationWithClosure
// An application may supply its own generator (time-ordered ids, say), and
// removing it brings the random ones back.
func TestUUIDGenerator(t *testing.T) {
	custom := "custom-uuid-12345678-1234-1234-1234-123456789012"
	SetUUIDGenerator(func() string { return custom })
	if got := UUID(); got != custom {
		t.Errorf("UUID() with a generator = %q", got)
	}
	SetUUIDGenerator(nil)
	if got := UUID(); !uuidPattern.MatchString(got) {
		t.Errorf("UUID() after removing the generator = %q", got)
	}
}

// Ports: Utility/TextTest::testTokenize
// Tokenize splits tag lists and SQL-ish argument lists without breaking
// inside parentheses or quotes, including with a multi-byte separator.
func TestTokenize(t *testing.T) {
	cases := []struct {
		data, sep, left, right string
		want                   []string
	}{
		{"A,(short,boring test)", ",", "(", ")", []string{"A", "(short,boring test)"}},
		{"A,(short,more interesting( test)", ",", "(", ")", []string{"A", "(short,more interesting( test)"}},
		{"A,(short,very interesting( test))", ",", "(", ")", []string{"A", "(short,very interesting( test))"}},
		{`"single tag"`, " ", `"`, `"`, []string{`"single tag"`}},
		{`tagA "single tag" tagB`, " ", `"`, `"`, []string{"tagA", `"single tag"`, "tagB"}},
		{`tagA "first tag" tagB "second tag" tagC`, " ", `"`, `"`, []string{"tagA", `"first tag"`, "tagB", `"second tag"`, "tagC"}},
		{"tagA　\"single　tag\"　tagB", "　", `"`, `"`, []string{"tagA", "\"single　tag\"", "tagB"}},
		{"", ",", "(", ")", nil},
		{"0", ",", "(", ")", nil},
		{" a , b ,", ",", "(", ")", []string{"a", "b", ""}},
	}
	for _, c := range cases {
		if got := Tokenize(c.data, c.sep, c.left, c.right); !reflect.DeepEqual(got, c.want) {
			t.Errorf("Tokenize(%q) = %q, want %q", c.data, got, c.want)
		}
	}
}

// Ports: Utility/TextTest::testIsMultibyteString
func TestIsMultibyte(t *testing.T) {
	if IsMultibyte("This is a test string without multi-bytes") {
		t.Error("ASCII text reported multi-byte")
	}
	if !IsMultibyte("This is a test string with multi-bytes 这是永远不会结束的歌曲") {
		t.Error("Chinese text not reported multi-byte")
	}
}

// Ports: Utility/TextTest::testListGeneration
// ToList turns names into a sentence for flash messages and errors.
func TestToList(t *testing.T) {
	cases := []struct {
		list     []string
		and, sep string
		want     string
	}{
		{nil, "", "", ""},
		{[]string{"One"}, "", "", "One"},
		{[]string{"Larry", "Curly", "Moe"}, "", "", "Larry, Curly and Moe"},
		{[]string{"Dusty", "Lucky", "Ned"}, "y", "", "Dusty, Lucky y Ned"},
		{[]string{"Dusty", "Lucky", "Ned"}, "and", " + ", "Dusty + Lucky and Ned"},
		{[]string{"Dusty", "Lucky"}, "", "", "Dusty and Lucky"},
		{[]string{"banana", "apple", "lemon"}, "", "", "banana, apple and lemon"},
	}
	for _, c := range cases {
		if got := ToList(c.list, c.and, c.sep); got != c.want {
			t.Errorf("ToList(%q, %q, %q) = %q, want %q", c.list, c.and, c.sep, got, c.want)
		}
	}
}

// Ports: Utility/TextTest::testUtf8, Utility/TextTest::testAscii
// UTF8 and ASCII convert between text and code points over the whole Basic
// Multilingual Plane rows CakePHP checks.
func TestUtf8AndAscii(t *testing.T) {
	for _, r := range utf8Rows {
		if got := UTF8(r.text); !reflect.DeepEqual(got, r.codes) {
			t.Errorf("UTF8(%q) = %v, want %v", r.text, got, r.codes)
		}
	}
	for _, r := range asciiRows {
		if got := ASCII(r.codes); got != r.text {
			t.Errorf("ASCII(%v) = %q, want %q", r.codes, got, r.text)
		}
	}
}

// Ports: Utility/TextTest::testParseFileSize, Utility/TextTest::testParseFileSizeException
// Upload limits are configured as "2MB" or "1.5G"; a size with an unknown
// unit must be refused, not read as zero.
func TestParseFileSize(t *testing.T) {
	cases := []struct {
		size string
		want int64
	}{
		{"512B", 512}, {"1KB", 1024}, {"1.5KB", 1536}, {"1MB", 1048576}, {"1mb", 1048576},
		{"1.5MB", 1572864}, {"1GB", 1073741824}, {"1.5GB", 1610612736}, {"1K", 1024},
		{"1.5K", 1536}, {"1M", 1048576}, {"1m", 1048576}, {"1.5M", 1572864},
		{"1G", 1073741824}, {"1.5G", 1610612736}, {"512", 512},
	}
	for _, c := range cases {
		if got, err := ParseFileSize(c.size); err != nil || got != c.want {
			t.Errorf("ParseFileSize(%q) = %d, %v; want %d", c.size, got, err, c.want)
		}
	}
	for _, bad := range []string{"2VB", "bogus", "B", ""} {
		if _, err := ParseFileSize(bad); !errors.Is(err, ErrFileSize) {
			t.Errorf("ParseFileSize(%q): err %v, want ErrFileSize", bad, err)
		}
	}
	if _, err := ParseFileSize("99999999999P"); !errors.Is(err, ErrFileSize) {
		t.Errorf("ParseFileSize out of range: err %v", err)
	}
}
