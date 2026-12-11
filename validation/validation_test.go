package validation

import (
	"regexp"
	"testing"
)

// NotBlank decides whether a required text field has been filled in, so
// whitespace must fail and "0" or 0 must pass.
// Ports: Validation/ValidationTest::testNotBlank
func TestNotBlank(t *testing.T) {
	for _, v := range []any{"abcdefg", "fasdf ", "fooo\xf3blabla", "abçďĕʑʘπй", "José", "é", "π", "0", 0, 0.0, "0.0"} {
		if !NotBlank(v) {
			t.Errorf("NotBlank(%#v) = false, want true", v)
		}
	}
	for _, v := range []any{"\t ", "", nil, false, []any{}} {
		if NotBlank(v) {
			t.Errorf("NotBlank(%#v) = true, want false", v)
		}
	}
}

// The e-mail rule is what a registration form relies on; it must accept
// every shape of address CakePHP accepts and refuse the same malformed
// ones.
// Ports: Validation/ValidationTest::testEmail
func TestEmail(t *testing.T) {
	valid := []string{
		"abc.efg@domain.com", "efg@domain.com", "abc-efg@domain.com", "abc_efg@domain.com",
		"raw@test.ra.ru", "abc-efg@domain-hyphened.com", "p.o'malley@domain.com", "abc+efg@domain.com",
		"abc&efg@domain.com", "abc.efg@12345.com", "abc.efg@12345.co.jp", "abc@g.cn", "abc@x.com",
		"henrik@sbcglobal.net", "sani@sbcglobal.net",
		"abc@example.aero", "abc@example.asia", "abc@example.biz", "abc@example.cat", "abc@example.com",
		"abc@example.coop", "abc@example.edu", "abc@example.gov", "abc@example.info", "abc@example.int",
		"abc@example.jobs", "abc@example.mil", "abc@example.mobi", "abc@example.museum", "abc@example.name",
		"abc@example.net", "abc@example.org", "abc@example.pro", "abc@example.tel", "abc@example.travel",
		"someone@st.t-com.hr",
		"example@host.local", "example@x.org", "example@host.xxx",
		"S=postmaster/OU=rz/P=uni-frankfurt/A=d400/C=de@gateway.d400.de",
		"customer/department=shipping@example.com", "$A12345@example.com", "!def!xyz%abc@example.com",
		"_somename@example.com",
		"some@eräume.foo", "äu@öe.eräume.foo", "Nyrée.surname@example.com",
	}
	for _, v := range valid {
		if !Email(v) {
			t.Errorf("Email(%q) = false, want true", v)
		}
	}
	invalid := []any{
		"abc@example", "abc@example.c", "abc@example.com.", "abc.@example.com", "abc@example..com",
		"abc@example.com.a", "abc;@example.com", "abc@example.com;", "abc@efg@example.com",
		"abc@@example.com", "abc efg@example.com", "abc,efg@example.com", "abc@sub,example.com",
		"abc@sub'example.com", "abc@sub/example.com", "abc@yahoo!.com", "abc@example_underscored.com",
		"raw@test.ra.ru....com", 1,
		// Not UTF-8: PHP's /u pattern fails on it.
		"\xffabc@example.com",
	}
	for _, v := range invalid {
		if Email(v) {
			t.Errorf("Email(%#v) = true, want false", v)
		}
	}
}

// An application may impose its own address pattern.
// Ports: Validation/ValidationTest::testEmailCustomRegex
func TestEmailMatching(t *testing.T) {
	re := regexp.MustCompile(`(?i)^[A-Z0-9._%-]+@[A-Z0-9.-]+\.[A-Z]{2,4}$`)
	if !EmailMatching("abc.efg@cakephp.org", re) {
		t.Error("abc.efg@cakephp.org should match")
	}
	if EmailMatching("abc.efg@com.caphpkeinvalid", re) {
		t.Error("abc.efg@com.caphpkeinvalid should not match")
	}
}

// Lengths count characters, not bytes, so a password or title written in
// any script is measured the way its writer sees it; non-scalars fail.
// Ports: Validation/ValidationTest::testMinLength, Validation/ValidationTest::testMaxLength, Validation/ValidationTest::testLengthBetween
func TestLengths(t *testing.T) {
	checks := []struct {
		name string
		got  bool
		want bool
	}{
		{"minLength ab 3", MinLength("ab", 3), false},
		{"minLength ÆΔΩЖÇ 10", MinLength("ÆΔΩЖÇ", 10), false},
		{"minLength abc 3", MinLength("abc", 3), true},
		{"minLength abcd 3", MinLength("abcd", 3), true},
		{"minLength ÆΔΩЖÇ 2", MinLength("ÆΔΩЖÇ", 2), true},
		{"minLength [abc] 1", MinLength([]any{"abc"}, 1), false},
		{"maxLength ab 3", MaxLength("ab", 3), true},
		{"maxLength abc 3", MaxLength("abc", 3), true},
		{"maxLength ÆΔΩЖÇ 10", MaxLength("ÆΔΩЖÇ", 10), true},
		{"maxLength abcd 3", MaxLength("abcd", 3), false},
		{"maxLength ÆΔΩЖÇ 3", MaxLength("ÆΔΩЖÇ", 3), false},
		{"maxLength [abc] 10", MaxLength([]any{"abc"}, 10), false},
		{"lengthBetween abcdefg 1 7", LengthBetween("abcdefg", 1, 7), true},
		{"lengthBetween '' 0 7", LengthBetween("", 0, 7), true},
		{"lengthBetween אกあアꀀ豈 1 7", LengthBetween("אกあアꀀ豈", 1, 7), true},
		{"lengthBetween 1 1 3", LengthBetween(1, 1, 3), true},
		{"lengthBetween abcdefg 1 6", LengthBetween("abcdefg", 1, 6), false},
		{"lengthBetween ÆΔΩЖÇ 1 3", LengthBetween("ÆΔΩЖÇ", 1, 3), false},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}
}

// Byte limits guard storage and hashing limits (bcrypt reads 72 bytes),
// where multi-byte characters count several times.
// Ports: Validation/ValidationTest::testMinLengthBytes, Validation/ValidationTest::testMaxLengthBytes
func TestLengthBytes(t *testing.T) {
	checks := []struct {
		name string
		got  bool
		want bool
	}{
		{"minLengthBytes ab 3", MinLengthBytes("ab", 3), false},
		{"minLengthBytes ÆΔΩЖÇ 11", MinLengthBytes("ÆΔΩЖÇ", 11), false},
		{"minLengthBytes abc 3", MinLengthBytes("abc", 3), true},
		{"minLengthBytes abcd 3", MinLengthBytes("abcd", 3), true},
		{"minLengthBytes ÆΔΩЖÇ 10", MinLengthBytes("ÆΔΩЖÇ", 10), true},
		{"minLengthBytes ÆΔΩЖÇ 9", MinLengthBytes("ÆΔΩЖÇ", 9), true},
		{"minLengthBytes [abc] 1", MinLengthBytes([]any{"abc"}, 1), false},
		{"maxLengthBytes ab 3", MaxLengthBytes("ab", 3), true},
		{"maxLengthBytes abc 3", MaxLengthBytes("abc", 3), true},
		{"maxLengthBytes ÆΔΩЖÇ 10", MaxLengthBytes("ÆΔΩЖÇ", 10), true},
		{"maxLengthBytes ÆΔΩЖÇ 11", MaxLengthBytes("ÆΔΩЖÇ", 11), true},
		{"maxLengthBytes abcd 3", MaxLengthBytes("abcd", 3), false},
		{"maxLengthBytes ÆΔΩЖÇ 9", MaxLengthBytes("ÆΔΩЖÇ", 9), false},
		{"maxLengthBytes [abc] 10", MaxLengthBytes([]any{"abc"}, 10), false},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}
}
