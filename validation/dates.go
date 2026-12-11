package validation

import (
	"encoding"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/i18n"
)

const DateTimeISO8601 = "iso8601"

// Date validates a calendar date in any of the supplied CakePHP formats.
// The default order is ymd. Form component maps always use ymd.
func Date(check any, formats ...string) bool {
	return date(check, nil, formats)
}

// DateMatching validates date text with a caller-provided pattern.
func DateMatching(check any, pattern *regexp.Regexp) bool {
	return date(check, pattern, nil)
}

func date(check any, pattern *regexp.Regexp, formats []string) bool {
	if isDateTimeValue(check) {
		return true
	}
	switch d := check.(type) {
	case i18n.Date:
		return true
	case *i18n.Date:
		return d != nil
	}
	if text, ok := civilTimeText(check); ok {
		_, err := time.Parse(time.DateOnly, text)
		return err == nil
	}
	if fields, ok := check.(map[string]any); ok {
		check = formDateTime(fields)
		formats = nil
	}
	text, ok := scalarString(check)
	if !ok {
		return false
	}
	if pattern != nil {
		return pattern.MatchString(text)
	}
	if formats == nil {
		formats = []string{"ymd"}
	}
	// PCRE's $ anchor also accepts a final newline.
	text = strings.TrimSuffix(text, "\n")
	for _, format := range formats {
		if dateFormatMatches(text, format) {
			return true
		}
	}
	return false
}

// civilTimeText lets calendar-date and clock-only objects (including the
// database package's Date and TimeOfDay) supply their canonical text.
func civilTimeText(value any) (string, bool) {
	m, ok := value.(encoding.TextMarshaler)
	if !ok || (reflect.ValueOf(m).Kind() == reflect.Pointer && reflect.ValueOf(m).IsNil()) {
		return "", false
	}
	b, err := m.MarshalText()
	return string(b), err == nil
}

func isDateTimeValue(v any) bool {
	switch value := v.(type) {
	case time.Time, i18n.DateTime:
		return true
	case *time.Time:
		return value != nil
	case *i18n.DateTime:
		return value != nil
	default:
		return false
	}
}

func dateFormatMatches(text, format string) bool {
	if format == "y" {
		return len(text) == 4 && validYear(text)
	}
	switch format {
	case "ymd", "mdy", "dmy", "my", "ym", "My", "Mdy", "dMy":
	default:
		return false
	}
	sep := strings.IndexAny(text, "- /.")
	if sep < 0 {
		return false
	}
	if (format == "Mdy" || format == "dMy") && text[sep] != ' ' {
		return false
	}
	parts := strings.SplitN(text, text[sep:sep+1], len(format))
	if len(parts) != len(format) {
		return false
	}
	var year string
	month, day := 0, 1
	for i, field := range format {
		part := parts[i]
		switch field {
		case 'y':
			year = part
		case 'm':
			if len(format) == 2 && len(part) != 2 {
				return false
			}
			month = dateDigits(part, 2)
		case 'M':
			month = monthName(part, format)
		case 'd':
			if format == "Mdy" {
				part = strings.TrimSuffix(part, ",")
			}
			day = dateDigits(part, 2)
		}
	}
	if month < 1 || month > 12 || day < 1 {
		return false
	}
	if strings.ContainsRune(format, 'M') && len(year) != 4 {
		return false
	}
	if month == 2 && day == 29 {
		if strings.ContainsRune(format, 'M') && !validYear(year) {
			return false
		}
		return leapYear(year)
	}
	if !validYear(year) {
		return false
	}
	days := [...]int{0, 31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}
	return day <= days[month]
}

func dateDigits(s string, maxWidth int) int {
	if len(s) == 0 || len(s) > maxWidth {
		return -1
	}
	n := 0
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return -1
		}
		n = n*10 + int(s[i]-'0')
	}
	return n
}

func validYear(text string) bool {
	n := dateDigits(text, 4)
	return (len(text) == 2 && n >= 0) || (len(text) == 4 && n >= 1 && n <= 2999)
}

// The reference leap-year pattern has a separate century branch starting
// at 1600. It also excludes the two-digit year 00.
func leapYear(text string) bool {
	n := dateDigits(text, 4)
	if n < 1 || (len(text) != 2 && len(text) != 4) {
		return false
	}
	if n%100 == 0 {
		return n >= 1600 && n%400 == 0
	}
	return n < 3000 && n%4 == 0
}

func monthName(name, format string) int {
	if name == "Sept" && format != "Mdy" {
		return 9
	}
	for m := time.January; m <= time.December; m++ {
		full := m.String()
		if name == full || name == full[:3] {
			return int(m)
		}
	}
	return 0
}

func formNumber(fields map[string]any, key string, optional bool) (int64, bool) {
	value, exists := fields[key]
	if !exists && optional {
		return 0, true
	}
	n, ok := numberOf(value)
	if n.isInt {
		return n.i, ok
	}
	return int64(n.f), ok
}

// formDateTime formats the components sent by a date/time form. Date and
// clock parts are assembled independently, just as in _getDateString.
func formDateTime(fields map[string]any) string {
	var parts []string
	year, yOK := formNumber(fields, "year", false)
	month, mOK := formNumber(fields, "month", false)
	day, dOK := formNumber(fields, "day", false)
	if yOK && mOK && dOK {
		parts = append(parts, fmt.Sprintf("%d-%02d-%02d", year, month, day))
	}
	hour, hOK := formNumber(fields, "hour", false)
	minute, minOK := formNumber(fields, "minute", true)
	second, sOK := formNumber(fields, "second", true)
	microsecond, microOK := formNumber(fields, "microsecond", true)
	if hOK && minOK && sOK && microOK {
		if meridian := fields["meridian"]; meridian != nil {
			if hour == 12 {
				hour = 0
			}
			s, _ := scalarString(meridian)
			if !strings.EqualFold(s, "am") {
				hour += 12
			}
		}
		parts = append(parts, fmt.Sprintf("%02d:%02d:%02d.%06d", hour, minute, second, microsecond))
	}
	return strings.Join(parts, " ")
}

var clockPattern = regexp.MustCompile(`^(?:(?:0?[1-9]|1[012])(?::[0-5]\d){0,2} ?(?:[AP]M|[ap]m)|(?:[01]\d|2[0-3]):[0-5]\d(?::[0-5]\d(?:\.\d{0,6})?)?)\n?\z`)

func isClockValue(check any) bool {
	switch value := check.(type) {
	case i18n.Time:
		return true
	case *i18n.Time:
		return value != nil
	}
	text, ok := civilTimeText(check)
	if !ok {
		return false
	}
	_, err := time.Parse(time.TimeOnly, text)
	return err == nil
}

// Time validates a clock value, a form component map, or a string in
// 24-hour or am/pm notation. The 24-hour notation requires minutes.
func Time(check any) bool {
	if isDateTimeValue(check) || isClockValue(check) {
		return true
	}
	if fields, ok := check.(map[string]any); ok {
		check = formDateTime(fields)
	}
	text, ok := scalarString(check)
	return ok && clockPattern.MatchString(text)
}

// LocalizedTime validates a locale-formatted date, time, or datetime string
// using i18n's current locale. kindAndFormat takes an optional parser kind
// ("datetime" default, "date", or "time") and an optional ICU format pattern.
// It panics on an unsupported parser kind (matching CakePHP's
// InvalidArgumentException). A time.Time, i18n.DateTime, or clock value
// (i18n.Time, database.TimeOfDay) always passes.
func LocalizedTime(check any, kindAndFormat ...string) bool {
	if isDateTimeValue(check) || isClockValue(check) {
		return true
	}
	s, ok := check.(string)
	if !ok {
		return false
	}
	kind := "datetime"
	if len(kindAndFormat) > 0 && kindAndFormat[0] != "" {
		kind = kindAndFormat[0]
	}
	format := ""
	if len(kindAndFormat) > 1 {
		format = kindAndFormat[1]
	}
	switch kind {
	case "date":
		_, err := i18n.ParseLocalizedDate(s, format, "")
		return err == nil
	case "time":
		_, err := i18n.ParseLocalizedTime(s, format, "")
		return err == nil
	case "datetime":
		_, err := i18n.ParseLocalizedDateTime(s, format, "", nil)
		return err == nil
	default:
		panic("validation: unsupported parser type given: " + kind)
	}
}

var dateTimeSeparator = regexp.MustCompile(`[T\t\n\v\f\r ]+`)

// DateTime validates a complete date and time. DateTimeISO8601 also
// validates any supplied UTC offset before checking the local clock.
func DateTime(check any, formats ...string) bool {
	return dateTime(check, nil, formats)
}

// DateTimeMatching uses the caller's pattern for the date component.
func DateTimeMatching(check any, pattern *regexp.Regexp) bool {
	return dateTime(check, pattern, nil)
}

func dateTime(check any, pattern *regexp.Regexp, formats []string) bool {
	if isDateTimeValue(check) {
		return true
	}
	iso := len(formats) == 1 && formats[0] == DateTimeISO8601
	if iso && !ISO8601(check) {
		return false
	}
	if fields, ok := check.(map[string]any); ok {
		check = formDateTime(fields)
		formats = nil
	}
	s, ok := check.(string)
	if !ok {
		return false
	}
	parts := dateTimeSeparator.Split(s, -1)
	if len(parts) < 2 {
		return false
	}
	clock := strings.Join(parts[1:], " ")
	if iso {
		formats = nil
		if i := strings.IndexAny(clock, "TZ-+."); i >= 0 {
			clock = clock[:i]
		}
	}
	return date(strings.TrimRight(parts[0], ","), pattern, formats) && Time(clock)
}

// ISO8601 recognizes the reference's reduced-precision dates, week dates
// and ordinal dates as well as complete timestamps. Calendar integrity is
// checked separately by DateTime.
func ISO8601(check any) bool {
	if isDateTimeValue(check) {
		return true
	}
	s, ok := scalarString(check)
	if !ok {
		return false
	}
	s = strings.TrimSuffix(s, "\n")
	i := strings.IndexAny(s, "T \t\n\r\v\f")
	dateText := s
	if i >= 0 {
		dateText = s[:i]
		if !isoClockPattern.MatchString(s[i+1:]) {
			return false
		}
	}
	if strings.HasPrefix(dateText, "+") || strings.HasPrefix(dateText, "-") {
		dateText = dateText[1:]
	}
	if len(dateText) < 4 || dateDigits(dateText[:4], 4) < 0 {
		return false
	}
	suffix := dateText[4:]
	if suffix == "" {
		return i < 0
	}
	// A bare six-digit date is ambiguous with an expanded year. The
	// reference excludes it when a word boundary follows the month.
	if len(suffix) == 2 && dateDigits(suffix, 2) >= 0 && (i < 0 || s[i] != 'T') {
		return false
	}
	return isoCalendarPattern.MatchString(suffix)
}

const (
	isoMonth    = `(?:0[1-9]|1[0-2])`
	isoDay      = `(?:0[1-9]|[12]\d|3[01])`
	isoHour     = `(?:[01]\d|2[0-3])`
	isoMinute   = `[0-5]\d`
	isoFraction = `(?:[.,]\d+)?`
)

var (
	isoCalendarPattern = regexp.MustCompile(`^(?:-` + isoMonth + `(?:-` + isoDay + `)?|` + isoMonth + `(?:` + isoDay + `)?|-?W(?:[0-4]\d|5[0-2])(?:-?[1-7])?|-?(?:00[1-9]|0[1-9]\d|[12]\d{2}|3(?:[0-5]\d|6[1-6])))$`)
	isoClockPattern    = regexp.MustCompile(`^(?:` + isoHour + isoFraction + `|` +
		isoHour + isoMinute + isoFraction + `(?:` + isoMinute + isoFraction + `)?|` +
		isoHour + `:` + isoMinute + `(?::` + isoMinute + `)?` + isoFraction +
		`|24:?00` + isoFraction + `)?(?:[zZ]|[+-]` + isoHour + `:?(?:` + isoMinute + `)?)?$`)
)
