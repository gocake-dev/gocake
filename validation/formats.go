package validation

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	hexColorRegexp = regexp.MustCompile(`^#[a-fA-F0-9]{6}\z`)
	uuidRegexp     = regexp.MustCompile(`^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[0-8][a-fA-F0-9]{3}-[089aAbB][a-fA-F0-9]{3}-[a-fA-F0-9]{12}\n?\z`)
	ibanRegexp     = regexp.MustCompile(`^[A-Z]{2}[0-9]{2}[A-Z0-9]{1,30}\n?\z`)
)

// UUID checks an RFC-style UUID, including nil and versions 1 through 8.
func UUID(check any) bool {
	s, ok := scalarString(check)
	return ok && uuidRegexp.MatchString(s)
}

// HexColor checks a hash followed by six hexadecimal digits.
func HexColor(check any) bool {
	s, ok := scalarString(check)
	return ok && hexColorRegexp.MatchString(s)
}

// IBAN checks the account format and its ISO 7064 Mod 97-10 check digits.
func IBAN(check any) bool {
	s, ok := check.(string)
	if !ok || !ibanRegexp.MatchString(s) {
		return false
	}
	remainder := 0
	for _, c := range s[4:] + s[:2] + "00" {
		switch {
		case c >= 'A' && c <= 'Z':
			remainder = (remainder*100 + int(c-'A') + 10) % 97
		case c >= '0' && c <= '9':
			remainder = (remainder*10 + int(c-'0')) % 97
		default:
			// PCRE's $ admits a final newline, which PHP casts to 0.
			remainder = remainder * 10 % 97
		}
	}
	return int(s[2]-'0')*10+int(s[3]-'0') == 98-remainder
}

const (
	latitudePattern  = `[-+]?(?:[1-8]?[0-9](?:\.[0-9]+)?|90(?:\.0+)?)`
	longitudePattern = `[-+]?(?:180(?:\.0+)?|(?:1[0-7][0-9]|[1-9]?[0-9])(?:\.[0-9]+)?)`
)

var (
	latitudeRegexp   = regexp.MustCompile(`^` + latitudePattern + `\n?\z`)
	longitudeRegexp  = regexp.MustCompile(`^` + longitudePattern + `\n?\z`)
	coordinateRegexp = regexp.MustCompile(`^` + latitudePattern + `,[\t\n\v\f\r ]*` + longitudePattern + `\n?\z`)
)

// CoordinateOptions selects a coordinate format ("both", "lat", or "long").
// The default type is "latLong".
type CoordinateOptions struct {
	Format string
	Type   string
}

// GeoCoordinate checks a latitude, longitude pair or one component.
func GeoCoordinate(check any, opts ...CoordinateOptions) bool {
	s, ok := scalarString(check)
	if !ok {
		return false
	}
	pattern := coordinateRegexp
	if len(opts) != 0 {
		opt := opts[0]
		if opt.Type != "" && opt.Type != "latLong" {
			panic(fmt.Sprintf("validation: unsupported coordinate type `%s`. Use `latLong` instead.", opt.Type))
		}
		switch opt.Format {
		case "lat":
			pattern = latitudeRegexp
		case "long":
			pattern = longitudeRegexp
		}
	}
	return pattern.MatchString(s)
}

// Latitude checks the latitude component of a geographic coordinate.
func Latitude(check any, opts ...CoordinateOptions) bool {
	return coordinateComponent(check, "lat", opts)
}

// Longitude checks the longitude component of a geographic coordinate.
func Longitude(check any, opts ...CoordinateOptions) bool {
	return coordinateComponent(check, "long", opts)
}

func coordinateComponent(check any, format string, opts []CoordinateOptions) bool {
	opt := CoordinateOptions{Format: format}
	if len(opts) != 0 {
		opt.Type = opts[0].Type
	}
	return GeoCoordinate(check, opt)
}

// The optional decimal separator must differ from the thousands separator.
// The ungrouped alternative also accepts plain integers of any length.
var moneyRegexp = regexp.MustCompile(`^(?:\p{Nd}+(?:[,.]\p{Nd}{1,2})?|` +
	`\p{Nd}{1,3}(?:,\p{Nd}{3})+(?:\.\p{Nd}{1,2})?|` +
	`\p{Nd}{1,3}(?:\.\p{Nd}{3})+(?:,\p{Nd}{1,2})?|` +
	`\p{Nd}{1,3}(?: \p{Nd}{3})+(?:[.,]\p{Nd}{1,2})?)\z`)

// Money checks a grouped or ungrouped monetary amount. A currency symbol
// may appear on the left by default, or at the end if position is "right".
func Money(check any, position ...string) bool {
	s, ok := scalarString(check)
	if !ok || !utf8.ValidString(s) {
		return false
	}
	s = strings.TrimSuffix(s, "\n")
	if len(position) != 0 && position[0] == "right" {
		if last, size := utf8.DecodeLastRuneInString(s); unicode.Is(unicode.Sc, last) {
			s = s[:len(s)-size]
		}
	} else if first, size := utf8.DecodeRuneInString(s); unicode.Is(unicode.Sc, first) {
		if first == '¢' {
			return false
		}
		s = s[size:]
	}
	if strings.HasPrefix(s, "0") {
		next, _ := utf8.DecodeRuneInString(strings.TrimPrefix(s[1:], ","))
		if unicode.IsDigit(next) {
			return false
		}
	}
	return moneyRegexp.MatchString(s)
}
