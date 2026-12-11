package validation

import "regexp"

var (
	unicodeAlnum = regexp.MustCompile(`^[\pL\p{Nd}]+$`)
	asciiAlnum   = regexp.MustCompile(`^[[:alnum:]]+\n?\z`)
)

func alphanumeric(check any, pattern *regexp.Regexp) bool {
	s, ok := scalarString(check)
	return ok && (!isFalsy(check) || check == "0") && pattern.MatchString(s)
}

// AlphaNumeric accepts Unicode letters and decimal digits.
func AlphaNumeric(check any) bool { return alphanumeric(check, unicodeAlnum) }

// NotAlphaNumeric is the inverse of AlphaNumeric.
func NotAlphaNumeric(check any) bool { return !AlphaNumeric(check) }

// ASCIIAlphaNumeric checks CakePHP's ASCII alphanumeric pattern.
func ASCIIAlphaNumeric(check any) bool { return alphanumeric(check, asciiAlnum) }

// NotASCIIAlphaNumeric is the inverse of ASCIIAlphaNumeric.
func NotASCIIAlphaNumeric(check any) bool { return !ASCIIAlphaNumeric(check) }
