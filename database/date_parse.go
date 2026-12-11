package database

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // Embed IANA time zone database so named zones work in minimal images.
)

// errDateParse is wrapped by the errors of the date parsers below.
var errDateParse = errors.New("not a date")

// timezoneOffset matches a UTC offset as PHP's DateTimeZone accepts it:
// "+2", "+02", "+0200", "+02:00".
var timezoneOffset = regexp.MustCompile(`^([+-])(\d{1,2})(?::?(\d{2}))?$`)

// ParseTimezone returns the location PHP's DateTimeZone constructor
// builds for name: "UTC", an IANA identifier ("Europe/Paris") or a UTC
// offset ("+0200", "-05:30"), which becomes a fixed zone named as PHP
// names it ("+02:00").
func ParseTimezone(name string) (*time.Location, error) {
	if name == "" || name == "Local" {
		return nil, fmt.Errorf("%w: unknown time zone %q", errDateParse, name)
	}
	if strings.EqualFold(name, "UTC") || strings.EqualFold(name, "Z") {
		return time.UTC, nil
	}
	if m := timezoneOffset.FindStringSubmatch(name); m != nil {
		h, _ := strconv.Atoi(m[2])
		mins := 0
		if m[3] != "" {
			mins, _ = strconv.Atoi(m[3])
		}
		if h > 99 || mins > 59 {
			return nil, fmt.Errorf("%w: unknown time zone %q", errDateParse, name)
		}
		secs := h*3600 + mins*60
		if m[1] == "-" {
			secs = -secs
		}
		return time.FixedZone(fmt.Sprintf("%s%02d:%02d", m[1], h, mins), secs), nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("%w: unknown time zone %q", errDateParse, name)
	}
	return loc, nil
}

// unixTimestamp matches the number after PHP's "@" in a date string.
var unixTimestamp = regexp.MustCompile(`^([+-]?)(\d+)(?:\.(\d*))?$`)

// parseUnix is PHP's new DateTime('@' . $value): seconds since the
// epoch, with up to six digits of fraction kept, in UTC.
func parseUnix(s string) (time.Time, error) {
	m := unixTimestamp.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}, fmt.Errorf("%w: %q is not a timestamp", errDateParse, s)
	}
	sec, err := strconv.ParseInt(m[2], 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: %q is not a timestamp", errDateParse, s)
	}
	nsec := int64(fractionMicros(m[3])) * 1000
	if m[1] == "-" {
		sec, nsec = -sec, -nsec
	}
	tm := time.Unix(sec, nsec).UTC()
	if tm.Year() < 1 || tm.Year() > 9999 {
		return time.Time{}, fmt.Errorf("%w: timestamp outside years 1..9999", errDateParse)
	}
	return tm, nil
}

// fractionMicros reads the digits after a decimal point as microseconds,
// dropping digits past the sixth.
func fractionMicros(digits string) int {
	if len(digits) > 6 {
		digits = digits[:6]
	}
	if digits == "" {
		return 0
	}
	n, _ := strconv.Atoi(digits)
	for i := len(digits); i < 6; i++ {
		n *= 10
	}
	return n
}

// dateTimeText matches the date and time text databases return, the part
// of PHP's date parser that database values need: a date, an optional
// time (with "T" or a space, seconds and fraction optional) and an
// optional zone.
var dateTimeText = regexp.MustCompile(`^(\d{4})-(\d{1,2})-(\d{1,2})(?:[T ](\d{1,2}):(\d{2})(?::(\d{2})(?:\.(\d+))?)?)?\s*(.*)$`)

// parseDateTimeText is PHP's new DateTime($text, $loc) for the date and
// time text a database returns ("2001-01-04 12:13:14.123456+02:00"). A
// zone in the text wins over loc; text without one is a wall clock in
// loc. Fields past their range are an error, except a day past the end
// of its month, which rolls over as in PHP.
func parseDateTimeText(text string, loc *time.Location) (time.Time, error) {
	m := dateTimeText.FindStringSubmatch(text)
	if m == nil {
		return time.Time{}, fmt.Errorf("%w: cannot read %q", errDateParse, text)
	}
	n := func(s string) int {
		v, _ := strconv.Atoi(s)
		return v
	}
	year, month, day := n(m[1]), n(m[2]), n(m[3])
	hour, minute, sec := n(m[4]), n(m[5]), n(m[6])
	if month < 1 || month > 12 || day < 1 || day > 31 || hour > 23 || minute > 59 || sec > 59 {
		return time.Time{}, fmt.Errorf("%w: cannot read %q", errDateParse, text)
	}
	if zone := m[8]; zone != "" {
		z, rest, err := readZone(zone)
		if err != nil || rest != "" {
			return time.Time{}, fmt.Errorf("%w: cannot read %q", errDateParse, text)
		}
		loc = z
	}
	return time.Date(year, time.Month(month), day, hour, minute, sec, fractionMicros(m[7])*1000, loc), nil
}

// zoneOffsetPrefix and zoneNamePrefix match the start of a zone in date
// text: an offset, or a name such as "UTC" or "Europe/Paris".
var (
	zoneOffsetPrefix = regexp.MustCompile(`^[+-]\d{1,2}(?::?\d{2})?`)
	zoneNamePrefix   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_/+-]*`)
)

// readZone reads the zone at the start of s as PHP's date parsers do
// (white space and "(" before it skipped) and returns the rest.
func readZone(s string) (*time.Location, string, error) {
	s = strings.TrimLeft(s, " \t(")
	tok := zoneOffsetPrefix.FindString(s)
	if tok == "" {
		tok = zoneNamePrefix.FindString(s)
	}
	if tok == "" {
		return nil, s, fmt.Errorf("%w: no time zone in %q", errDateParse, s)
	}
	loc, err := ParseTimezone(tok)
	if err != nil {
		return nil, s, err
	}
	return loc, s[len(tok):], nil
}

// parseDateFormat is PHP's DateTime::createFromFormat for the format
// characters CakePHP's date types use: Y (up to four digits), m, d and H
// (one or two), i and s (two), u (up to six digits of fraction), P (a
// zone, which wins over loc), \ (the next character literally), ! (reset
// to the epoch) and literal characters. The whole of text must be read.
// Fields past their range roll over as in PHP; without "!", a format
// that reads no time takes the current time of day.
func parseDateFormat(format, text string, loc *time.Location) (time.Time, error) {
	fail := func() (time.Time, error) {
		return time.Time{}, fmt.Errorf("%w: %q does not match %q", errDateParse, text, format)
	}
	var year, month, day, hour, minute, sec, micro int
	reset, timeRead := false, false
	pos := 0
	digits := func(minN, maxN int) (int, bool) {
		end := pos
		for end < len(text) && end-pos < maxN && text[end] >= '0' && text[end] <= '9' {
			end++
		}
		if end-pos < minN {
			return 0, false
		}
		v, _ := strconv.Atoi(text[pos:end])
		pos = end
		return v, true
	}
	for i := 0; i < len(format); i++ {
		ok := true
		switch c := format[i]; c {
		case '!':
			reset = true
		case 'Y':
			year, ok = digits(1, 4)
		case 'm':
			month, ok = digits(1, 2)
		case 'd':
			day, ok = digits(1, 2)
		case 'H':
			hour, ok = digits(1, 2)
			timeRead = true
		case 'i':
			minute, ok = digits(2, 2)
			timeRead = true
		case 's':
			sec, ok = digits(2, 2)
			timeRead = true
		case 'u':
			start := pos
			_, ok = digits(1, 6)
			micro = fractionMicros(text[start:pos])
		case 'P':
			z, rest, err := readZone(text[pos:])
			ok = err == nil
			if ok {
				loc = z
				pos = len(text) - len(rest)
			}
		case '\\':
			i++
			if i < len(format) {
				ok = pos < len(text) && text[pos] == format[i]
				pos++
			}
		default:
			ok = pos < len(text) && text[pos] == c
			pos++
		}
		if !ok {
			return fail()
		}
	}
	if pos != len(text) {
		return fail()
	}
	if !reset && !timeRead {
		now := time.Now().In(loc)
		hour, minute, sec, micro = now.Hour(), now.Minute(), now.Second(), now.Nanosecond()/1000
	}
	return time.Date(year, time.Month(month), day, hour, minute, sec, micro*1000, loc), nil
}
