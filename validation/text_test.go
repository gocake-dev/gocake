package validation

import "testing"

func checkValues(t *testing.T, rule func(any) bool, want bool, values ...any) {
	t.Helper()
	for _, value := range values {
		if got := rule(value); got != want {
			t.Errorf("%#v: got %t, want %t", value, got, want)
		}
	}
}

// Required text fields also accept nonblank single-byte encoded input.
// Ports: Validation/ValidationTest::testNotBlankIso88591AppEncoding
func TestNotBlankLatin1(t *testing.T) {
	checkValues(t, NotBlank, true, "abcdefg", "fasdf ", "fooo\xf3blabla", "abçďĕʑʘπй", "José", "Jos\xe9")
	checkValues(t, NotBlank, false, "\t ", "")
}

// Unicode identifiers can contain letters from different scripts, but no whitespace.
// Ports: Validation/ValidationTest::testAlphaNumeric, Validation/ValidationTest::testAlphaNumericPassedAsArray, Validation/ValidationTest::testNotAlphaNumeric
func TestAlphaNumeric(t *testing.T) {
	for _, tc := range []struct {
		rule  func(any) bool
		valid bool
	}{{AlphaNumeric, true}, {NotAlphaNumeric, false}} {
		checkValues(t, tc.rule, tc.valid, "frferrf", "12234", "1w2e2r3t4y", "0", "abçďĕʑʘπй", "ˇˆๆゞ", "אกあアꀀ豈", "ǅᾈᾨ", "ÆΔΩЖÇ")
		checkValues(t, tc.rule, !tc.valid, "12 234", "dfd 234", "0\n", "\n", "\t", "\r", " ", "", []any{"foo"})
	}
}

// ASCII identifiers exclude accented letters and other scripts.
// Ports: Validation/ValidationTest::testAsciiAlphaNumeric, Validation/ValidationTest::testAsciiAlphaNumericPassedAsArray, Validation/ValidationTest::testNotAsciiAlphaNumeric
func TestASCIIAlphaNumeric(t *testing.T) {
	for _, tc := range []struct {
		rule  func(any) bool
		valid bool
	}{{ASCIIAlphaNumeric, true}, {NotASCIIAlphaNumeric, false}} {
		checkValues(t, tc.rule, tc.valid, "frferrf", "12234", "1w2e2r3t4y", "0")
		checkValues(t, tc.rule, !tc.valid, "1 two", "abçďĕʑʘπй", "ˇˆๆゞ", "אกあアꀀ豈", "ǅᾈᾨ", "ÆΔΩЖÇ", "12 234", "dfd 234", "\n", "\t", "\r", " ", "", []any{"foo"})
	}
}
