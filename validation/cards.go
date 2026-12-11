package validation

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// These expressions preserve CakePHP's issuer-specific alternation and anchoring.
var cardPatterns = map[string]*regexp.Regexp{
	"amex":     regexp.MustCompile(`^3[47]\d{13}\n?\z`),
	"bankcard": regexp.MustCompile(`^56(10\d\d|022[1-5])\d{10}\n?\z`),
	"diners":   regexp.MustCompile(`^(?:3(0[0-5]|[68]\d)\d{11})|(?:5[1-5]\d{14})\n?\z`),
	"disc":     regexp.MustCompile(`^(?:6011|650\d)\d{12}\n?\z`),
	"electron": regexp.MustCompile(`^(?:417500|4917\d{2}|4913\d{2})\d{10}\n?\z`),
	"enroute":  regexp.MustCompile(`^2(?:014|149)\d{11}\n?\z`),
	"jcb":      regexp.MustCompile(`^(3\d{4}|2131|1800)\d{11}\n?\z`),
	"maestro":  regexp.MustCompile(`^(?:5020|6\d{3})\d{12}\n?\z`),
	"mc":       regexp.MustCompile(`^(5[1-5]\d{14})|(2(?:22[1-9]|2[3-9][0-9]|[3-6][0-9]{2}|7[0-1][0-9]|720)\d{12})\n?\z`),
	"solo":     regexp.MustCompile(`^(6334[5-9][0-9]|6767[0-9]{2})\d{10}(\d{2,3})?\n?\z`),
	"switch":   regexp.MustCompile(`^(?:49(03(0[2-9]|3[5-9])|11(0[1-2]|7[4-9]|8[1-2])|36[0-9]{2})\d{10}(\d{2,3})?)|(?:564182\d{10}(\d{2,3})?)|(6(3(33[0-4][0-9])|759[0-9]{2})\d{10}(\d{2,3})?)\n?\z`),
	"visa":     regexp.MustCompile(`^4\d{12}(\d{3})?\n?\z`),
	"voyager":  regexp.MustCompile(`^8699[0-9]{11}\n?\z`),
}
var fastCard = regexp.MustCompile(`^(?:4[0-9]{12}(?:[0-9]{3})?|5[1-5][0-9]{14}|6011[0-9]{12}|3(?:0[0-5]|[68][0-9])[0-9]{11}|3[47][0-9]{13})\n?\z`)

// PHP casts the leading numeric portion before it rejects zero in luhn().
var leadingNumber = regexp.MustCompile(`^[ \t\n\r\v\f]*[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?`)

// Luhn reports whether the scalar's byte-wise checksum is divisible by ten.
func Luhn(check any) bool {
	s, ok := scalarString(check)
	if !ok {
		return false
	}
	prefix := strings.TrimSpace(leadingNumber.FindString(s))
	n, _ := strconv.ParseFloat(prefix, 64)
	if math.Abs(n) < 1 {
		return false
	}
	sum := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			continue
		}
		d := int(s[i] - '0')
		if (len(s)-i)%2 == 0 {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
	}
	return sum%10 == 0
}

// CreditCardOptions selects issuers by name. A nil Issuers list selects
// the fast pattern, and "all" selects every issuer. Deep requires Luhn
// even when the caller's custom Pattern matches.
type CreditCardOptions struct {
	Issuers []string
	Pattern *regexp.Regexp
	Deep    bool
}

// CreditCard removes spaces and hyphens before matching issuer and checksum.
func CreditCard(check any, options ...CreditCardOptions) bool {
	switch check.(type) {
	case string, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, uintptr:
	default:
		return false
	}
	s, _ := scalarString(check)
	s = strings.ReplaceAll(strings.ReplaceAll(s, "-", ""), " ", "")
	if utf8.RuneCountInString(s) < 13 {
		return false
	}
	var opt CreditCardOptions
	if len(options) > 0 {
		opt = options[0]
	}
	if opt.Pattern != nil && opt.Pattern.MatchString(s) {
		return !opt.Deep || Luhn(s)
	}
	if opt.Issuers == nil {
		return fastCard.MatchString(s) && Luhn(s)
	}
	for _, name := range opt.Issuers {
		if name == "all" {
			for _, pattern := range cardPatterns {
				if pattern.MatchString(s) {
					return Luhn(s)
				}
			}
		} else if pattern := cardPatterns[strings.ToLower(name)]; pattern != nil && pattern.MatchString(s) {
			return Luhn(s)
		}
	}
	return false
}
