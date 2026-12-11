package i18n

import (
	"bufio"
	"encoding/json"
	"fmt"
	"iter"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // Embed IANA time zone database so named zones work in minimal images.
)

var (
	dateConfigMu      sync.RWMutex
	dateDefaultLocale string
	lenientParsing    = true
	testNow           *time.Time

	dateTimeToStringFmt = DateTimeStyleFormat(DateStyleShort, DateStyleShort)
	dateTimeJSONFmt     = PatternFormat("yyyy-MM-dd'T'HH':'mm':'ssxxx")
	dateTimeJSONFn      func(DateTime) any
	dateTimeDefaultTz   = time.UTC
	dateToStringFmt     = DateTimeStyleFormat(DateStyleShort, DateStyleNone)
	dateJSONFmt         = PatternFormat("yyyy-MM-dd")
	dateJSONFn          func(Date) any
	timeToStringFmt     = DateTimeStyleFormat(DateStyleNone, DateStyleShort)
	timeJSONFmt         = PatternFormat("HH':'mm':'ss")
	timeJSONFn          func(Time) any
	dateTimeNiceFmt     = DateTimeStyleFormat(DateStyleMedium, DateStyleShort)
	dateNiceFmt         = DateTimeStyleFormat(DateStyleMedium, DateStyleNone)
	timeNiceFmt         = DateTimeStyleFormat(DateStyleNone, DateStyleMedium)
)

// DateTimeDefaultLocale returns the locale override for DateTime/Date/Time
// formatting and parsing, or "" if none is set (in which case GetLocale() is used).
func DateTimeDefaultLocale() string {
	dateConfigMu.RLock()
	defer dateConfigMu.RUnlock()
	return dateDefaultLocale
}

// SetDateTimeDefaultLocale sets (or clears with "") the default locale used by
// DateTime, Date, and Time formatting and parsing.
func SetDateTimeDefaultLocale(locale string) {
	dateConfigMu.Lock()
	dateDefaultLocale = locale
	dateConfigMu.Unlock()
}

func effectiveDateLocale(explicit string) string {
	if explicit != "" {
		return explicit
	}
	if def := DateTimeDefaultLocale(); def != "" {
		return def
	}
	return GetLocale()
}

// LenientParsingEnabled reports whether lenient date/time parsing is enabled.
func LenientParsingEnabled() bool {
	dateConfigMu.RLock()
	defer dateConfigMu.RUnlock()
	return lenientParsing
}

// EnableLenientParsing enables calendar rollover during localized date parsing.
func EnableLenientParsing() {
	dateConfigMu.Lock()
	lenientParsing = true
	dateConfigMu.Unlock()
}

// DisableLenientParsing makes localized date parsing reject out-of-range fields.
func DisableLenientParsing() {
	dateConfigMu.Lock()
	lenientParsing = false
	dateConfigMu.Unlock()
}

// SetTestNow pins Now() and Today() to t for deterministic testing. Passing nil
// restores real wall-clock time.
func SetTestNow(t *DateTime) {
	dateConfigMu.Lock()
	if t == nil {
		testNow = nil
	} else {
		cp := t.t
		testNow = &cp
	}
	dateConfigMu.Unlock()
}

// GetTestNow returns the pinned test time, or nil if real time is active.
func GetTestNow() *DateTime {
	dateConfigMu.RLock()
	defer dateConfigMu.RUnlock()
	if testNow == nil {
		return nil
	}
	dt := DateTimeFromTime(*testNow)
	return &dt
}

// SetDefaultTimezone sets the default *time.Location used by DateTime parsing
// and Now() when no explicit location is supplied (defaults to time.UTC).
func SetDefaultTimezone(loc *time.Location) {
	if loc == nil {
		loc = time.UTC
	}
	dateConfigMu.Lock()
	dateTimeDefaultTz = loc
	dateConfigMu.Unlock()
}

// DefaultTimezone returns the default *time.Location used by DateTime.
func DefaultTimezone() *time.Location {
	dateConfigMu.RLock()
	defer dateConfigMu.RUnlock()
	return dateTimeDefaultTz
}

// SetDateTimeToStringFormat configures the format used by DateTime.String().
func SetDateTimeToStringFormat(spec DateFormatSpec) {
	dateConfigMu.Lock()
	dateTimeToStringFmt = spec
	dateConfigMu.Unlock()
}

// ResetDateTimeToStringFormat restores DateTime.String() to [SHORT, SHORT].
func ResetDateTimeToStringFormat() {
	dateConfigMu.Lock()
	dateTimeToStringFmt = DateTimeStyleFormat(DateStyleShort, DateStyleShort)
	dateConfigMu.Unlock()
}

// SetDateTimeJSONEncodeFormat sets the format used by DateTime.MarshalJSON.
func SetDateTimeJSONEncodeFormat(spec DateFormatSpec) {
	dateConfigMu.Lock()
	dateTimeJSONFmt = spec
	dateTimeJSONFn = nil
	dateConfigMu.Unlock()
}

// SetDateTimeJSONEncodeFunc sets a custom serializer callback for DateTime.MarshalJSON.
func SetDateTimeJSONEncodeFunc(fn func(DateTime) any) {
	dateConfigMu.Lock()
	dateTimeJSONFn = fn
	dateConfigMu.Unlock()
}

// ResetDateTimeJSONEncodeFormat restores DateTime.MarshalJSON to its default ISO 8601 format.
func ResetDateTimeJSONEncodeFormat() {
	dateConfigMu.Lock()
	dateTimeJSONFmt = PatternFormat("yyyy-MM-dd'T'HH':'mm':'ssxxx")
	dateTimeJSONFn = nil
	dateConfigMu.Unlock()
}

// SetDateToStringFormat configures the format used by Date.String().
func SetDateToStringFormat(spec DateFormatSpec) {
	dateConfigMu.Lock()
	dateToStringFmt = spec
	dateConfigMu.Unlock()
}

// ResetDateToStringFormat restores Date.String() to DateStyleShort.
func ResetDateToStringFormat() {
	dateConfigMu.Lock()
	dateToStringFmt = DateTimeStyleFormat(DateStyleShort, DateStyleNone)
	dateConfigMu.Unlock()
}

// SetDateJSONEncodeFormat sets the format used by Date.MarshalJSON.
func SetDateJSONEncodeFormat(spec DateFormatSpec) {
	dateConfigMu.Lock()
	dateJSONFmt = spec
	dateJSONFn = nil
	dateConfigMu.Unlock()
}

// SetDateJSONEncodeFunc sets a custom serializer callback for Date.MarshalJSON.
func SetDateJSONEncodeFunc(fn func(Date) any) {
	dateConfigMu.Lock()
	dateJSONFn = fn
	dateConfigMu.Unlock()
}

// ResetDateJSONEncodeFormat restores Date.MarshalJSON to "yyyy-MM-dd".
func ResetDateJSONEncodeFormat() {
	dateConfigMu.Lock()
	dateJSONFmt = PatternFormat("yyyy-MM-dd")
	dateJSONFn = nil
	dateConfigMu.Unlock()
}

// SetTimeToStringFormat configures the format used by Time.String().
func SetTimeToStringFormat(spec DateFormatSpec) {
	dateConfigMu.Lock()
	timeToStringFmt = spec
	dateConfigMu.Unlock()
}

// ResetTimeToStringFormat restores Time.String() to DateStyleShort.
func ResetTimeToStringFormat() {
	dateConfigMu.Lock()
	timeToStringFmt = DateTimeStyleFormat(DateStyleNone, DateStyleShort)
	dateConfigMu.Unlock()
}

// SetTimeJSONEncodeFormat sets the format used by Time.MarshalJSON.
func SetTimeJSONEncodeFormat(spec DateFormatSpec) {
	dateConfigMu.Lock()
	timeJSONFmt = spec
	timeJSONFn = nil
	dateConfigMu.Unlock()
}

// SetTimeJSONEncodeFunc sets a custom serializer callback for Time.MarshalJSON.
func SetTimeJSONEncodeFunc(fn func(Time) any) {
	dateConfigMu.Lock()
	timeJSONFn = fn
	dateConfigMu.Unlock()
}

// ResetTimeJSONEncodeFormat restores Time.MarshalJSON to "HH':'mm':'ss".
func ResetTimeJSONEncodeFormat() {
	dateConfigMu.Lock()
	timeJSONFmt = PatternFormat("HH':'mm':'ss")
	timeJSONFn = nil
	dateConfigMu.Unlock()
}

// DateTime is an immutable localized date and time value (port of Cake\I18n\DateTime
// / FrozenTime).
type DateTime struct {
	t time.Time
}

// Now returns the current DateTime (or the pinned TestNow time) in loc (defaults
// to DefaultTimezone()).
func Now(loc ...*time.Location) DateTime {
	tz := DefaultTimezone()
	if len(loc) > 0 && loc[0] != nil {
		tz = loc[0]
	}
	dateConfigMu.RLock()
	pinned := testNow
	dateConfigMu.RUnlock()
	if pinned != nil {
		return DateTime{t: pinned.In(tz)}
	}
	return DateTime{t: time.Now().In(tz)}
}

// DateTimeFromTime wraps a Go time.Time into an immutable DateTime.
func DateTimeFromTime(t time.Time) DateTime {
	return DateTime{t: t}
}

// DateTimeFromTimestamp creates a DateTime from a Unix timestamp (seconds and
// optional fractional seconds) in DefaultTimezone().
func DateTimeFromTimestamp(ts float64) DateTime {
	sec, frac := math.Modf(ts)
	nsec := int64(math.Round(frac * 1e9))
	return DateTime{t: time.Unix(int64(sec), nsec).In(DefaultTimezone())}
}

// NewDateTime constructs a DateTime from a string (absolute or relative like
// "-2 days", "+1 week", "now", or "" for now) and optional *time.Location.
func NewDateTime(input string, loc ...*time.Location) (DateTime, error) {
	tz := DefaultTimezone()
	if len(loc) > 0 && loc[0] != nil {
		tz = loc[0]
	}
	base := Now(tz).t
	if strings.TrimSpace(input) == "" {
		return DateTime{t: base}, nil
	}
	parsed, err := parseDateTimeInput(input, base, tz)
	if err != nil {
		return DateTime{}, err
	}
	return DateTime{t: parsed}, nil
}

// Time returns the underlying time.Time value.
func (d DateTime) Time() time.Time { return d.t }

// Location returns the DateTime's timezone location.
func (d DateTime) Location() *time.Location { return d.t.Location() }

// TimezoneName returns the timezone name (e.g. "UTC", "America/New_York").
func (d DateTime) TimezoneName() string { return d.t.Location().String() }

// In returns a copy of d converted to loc without mutating d.
func (d DateTime) In(loc *time.Location) DateTime {
	if loc == nil {
		return d
	}
	return DateTime{t: d.t.In(loc)}
}

// Unix returns the Unix timestamp in seconds.
func (d DateTime) Unix() int64 { return d.t.Unix() }

// ToUnixString returns the Unix timestamp formatted as a decimal string.
func (d DateTime) ToUnixString() string { return strconv.FormatInt(d.t.Unix(), 10) }

// Format formats d using a PHP date format string (e.g. "Y-m-d H:i:s.u", "n/j/y", "c").
func (d DateTime) Format(phpFormat string) string {
	return formatPHPDate(d.t, phpFormat)
}

// I18nFormat formats d using spec (defaults to the configured DateTime ToString
// format when zero), optional target timezone, and optional locale.
// When spec.IsUnix is true, returns the decimal Unix timestamp string (use
// I18nFormatUnix or MarshalJSON for the integer form).
func (d DateTime) I18nFormat(spec DateFormatSpec, tz *time.Location, locale string) (string, error) {
	if spec.IsUnix {
		return strconv.FormatInt(d.t.Unix(), 10), nil
	}
	target := d
	if tz != nil {
		target = d.In(tz)
	}
	loc := effectiveDateLocale(locale)
	pat := resolveDateFormatPattern(spec, loc)
	return formatICUPattern(target.t, pat, loc), nil
}

// Nice formats d using the medium date / short time locale format (port of
// DateTime::nice).
func (d DateTime) Nice(tz *time.Location, locale string) string {
	out, _ := d.I18nFormat(dateTimeNiceFmt, tz, locale)
	return out
}

// String formats d using the configured DateTime ToString format.
func (d DateTime) String() string {
	dateConfigMu.RLock()
	spec := dateTimeToStringFmt
	dateConfigMu.RUnlock()
	out, _ := d.I18nFormat(spec, nil, "")
	return out
}

// MarshalJSON serializes d according to SetDateTimeJSONEncodeFormat or
// SetDateTimeJSONEncodeFunc.
func (d DateTime) MarshalJSON() ([]byte, error) {
	dateConfigMu.RLock()
	fn := dateTimeJSONFn
	spec := dateTimeJSONFmt
	dateConfigMu.RUnlock()

	if fn != nil {
		return json.Marshal(fn(d))
	}
	if spec.IsUnix {
		return json.Marshal(d.t.Unix())
	}
	out, err := d.I18nFormat(spec, nil, "")
	if err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

// ToQuarter returns the calendar quarter (1..4) containing d.
func (d DateTime) ToQuarter() int {
	return (int(d.t.Month())-1)/3 + 1
}

// ToQuarterRange returns the [start, end] dates of d's calendar quarter in "YYYY-MM-DD" form.
func (d DateTime) ToQuarterRange() [2]string {
	y := d.t.Year()
	switch d.ToQuarter() {
	case 1:
		return [2]string{fmt.Sprintf("%04d-01-01", y), fmt.Sprintf("%04d-03-31", y)}
	case 2:
		return [2]string{fmt.Sprintf("%04d-04-01", y), fmt.Sprintf("%04d-06-30", y)}
	case 3:
		return [2]string{fmt.Sprintf("%04d-07-01", y), fmt.Sprintf("%04d-09-30", y)}
	default:
		return [2]string{fmt.Sprintf("%04d-10-01", y), fmt.Sprintf("%04d-12-31", y)}
	}
}

// DiffForHumans returns a concise human-readable difference using RelativeTimeFormatter.
func (d DateTime) DiffForHumans(other *DateTime, absolute bool) string {
	return RelativeTimeFormatter{}.DiffForHumans(d, other, absolute)
}

// TimeAgoInWords formats d relative to now using RelativeTimeFormatter.
func (d DateTime) TimeAgoInWords(opts ...TimeAgoOptions) string {
	var o TimeAgoOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	return RelativeTimeFormatter{}.TimeAgoInWords(d, o)
}

// ParseDateTime parses a localized date/time string into a DateTime (port of
// DateTime::parseDateTime). When spec is nil, uses DateTime's ToString format.
func ParseDateTime(input string, spec *DateFormatSpec, tz *time.Location) (*DateTime, error) {
	if tz == nil {
		tz = DefaultTimezone()
	}
	var useSpec DateFormatSpec
	if spec == nil {
		dateConfigMu.RLock()
		useSpec = dateTimeToStringFmt
		dateConfigMu.RUnlock()
	} else {
		useSpec = *spec
	}
	loc := effectiveDateLocale("")
	pat := resolveDateFormatPattern(useSpec, loc)
	t, err := parseICUPattern(input, pat, loc, tz, LenientParsingEnabled())
	if err != nil {
		return nil, err
	}
	dt := DateTime{t: t}
	return &dt, nil
}

// ParseDateTimeAsDate parses a localized date string into a DateTime at 00:00:00
// (port of DateTime::parseDate).
func ParseDateTimeAsDate(input string, spec *DateFormatSpec) (*DateTime, error) {
	var useSpec DateFormatSpec
	if spec == nil {
		useSpec = DateTimeStyleFormat(DateStyleShort, DateStyleNone)
	} else {
		useSpec = *spec
	}
	dt, err := ParseDateTime(input, &useSpec, DefaultTimezone())
	if err != nil {
		return nil, err
	}
	// Zero out time portion.
	t := dt.t
	zeroed := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	res := DateTime{t: zeroed}
	return &res, nil
}

// ParseDateTimeAsTime parses a localized time string into a DateTime (port of
// DateTime::parseTime).
func ParseDateTimeAsTime(input string, spec *DateFormatSpec) (*DateTime, error) {
	var useSpec DateFormatSpec
	if spec == nil {
		useSpec = DateTimeStyleFormat(DateStyleNone, DateStyleShort)
	} else {
		useSpec = *spec
	}
	return ParseDateTime(input, &useSpec, DefaultTimezone())
}

// Date is an immutable calendar date (year, month, day) with no time-of-day or
// timezone component (port of Cake\I18n\Date / FrozenDate).
type Date struct {
	year  int
	month time.Month
	day   int
}

// Today returns today's Date (respecting SetTestNow).
func Today() Date {
	now := Now(time.UTC).t
	return Date{year: now.Year(), month: now.Month(), day: now.Day()}
}

// DateFromYMD constructs a Date from calendar year, month, and day.
func DateFromYMD(year int, month time.Month, day int) Date {
	t := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	return Date{year: t.Year(), month: t.Month(), day: t.Day()}
}

// DateFromTime extracts the calendar date from a Go time.Time.
func DateFromTime(t time.Time) Date {
	return Date{year: t.Year(), month: t.Month(), day: t.Day()}
}

// NewDate parses an absolute or relative date string (e.g. "2015-01-22",
// "-2 days", "yesterday", "now") into a Date.
func NewDate(input string) (Date, error) {
	base := Now(time.UTC).t
	if strings.TrimSpace(input) == "" {
		return Date{year: base.Year(), month: base.Month(), day: base.Day()}, nil
	}
	parsed, err := parseDateTimeInput(input, base, time.UTC)
	if err != nil {
		return Date{}, err
	}
	return Date{year: parsed.Year(), month: parsed.Month(), day: parsed.Day()}, nil
}

// Year returns the calendar year.
func (d Date) Year() int { return d.year }

// Month returns the calendar month.
func (d Date) Month() time.Month { return d.month }

// Day returns the day of the month.
func (d Date) Day() int { return d.day }

// midnightUTC returns d as midnight UTC time.Time.
func (d Date) midnightUTC() time.Time {
	return time.Date(d.year, d.month, d.day, 0, 0, 0, 0, time.UTC)
}

// Unix returns the midnight UTC Unix timestamp in seconds (port of Date::getTimestamp).
func (d Date) Unix() int64 { return d.midnightUTC().Unix() }

// GetTimestamp returns the midnight UTC Unix timestamp in seconds.
func (d Date) GetTimestamp() int64 { return d.Unix() }

// ToUnixString returns the midnight UTC Unix timestamp as a decimal string.
func (d Date) ToUnixString() string { return strconv.FormatInt(d.Unix(), 10) }

// Format formats d using a PHP date format string (e.g. "Y-m-d", "d-m-Y", "c").
func (d Date) Format(phpFormat string) string {
	return formatPHPDate(d.midnightUTC(), phpFormat)
}

// I18nFormat formats d using spec and optional locale. Passing UnixFormat()
// returns ErrUnsupportedFormat (matching CakePHP's Date::i18nFormat).
func (d Date) I18nFormat(spec DateFormatSpec, locale string) (string, error) {
	if spec.IsUnix {
		return "", fmt.Errorf("%w: UnixTimestampFormat is not supported for Date", ErrUnsupportedFormat)
	}
	if !spec.IsPattern {
		spec.TimeStyle = DateStyleNone
	}
	loc := effectiveDateLocale(locale)
	pat := resolveDateFormatPattern(spec, loc)
	return formatICUPattern(d.midnightUTC(), pat, loc), nil
}

// Nice formats d using DateStyleMedium in locale.
func (d Date) Nice(locale string) string {
	out, _ := d.I18nFormat(dateNiceFmt, locale)
	return out
}

// String formats d using the configured Date ToString format.
func (d Date) String() string {
	dateConfigMu.RLock()
	spec := dateToStringFmt
	dateConfigMu.RUnlock()
	out, _ := d.I18nFormat(spec, "")
	return out
}

// MarshalJSON serializes d according to SetDateJSONEncodeFormat or
// SetDateJSONEncodeFunc.
func (d Date) MarshalJSON() ([]byte, error) {
	dateConfigMu.RLock()
	fn := dateJSONFn
	spec := dateJSONFmt
	dateConfigMu.RUnlock()

	if fn != nil {
		return json.Marshal(fn(d))
	}
	out, err := d.I18nFormat(spec, "")
	if err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

// DiffForHumans returns a concise human-readable difference between d and other.
func (d Date) DiffForHumans(other *Date, absolute bool) string {
	return RelativeTimeFormatter{}.DiffDateForHumans(d, other, absolute)
}

// TimeAgoInWords formats d relative to today using RelativeTimeFormatter.
func (d Date) TimeAgoInWords(opts ...TimeAgoOptions) string {
	var o TimeAgoOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	return RelativeTimeFormatter{}.DateAgoInWords(d, o)
}

// ParseDate parses a localized date string into a Date (port of Date::parseDate).
func ParseDate(input string, spec *DateFormatSpec) (*Date, error) {
	var useSpec DateFormatSpec
	if spec == nil {
		useSpec = DateTimeStyleFormat(DateStyleShort, DateStyleNone)
	} else {
		useSpec = *spec
		if !useSpec.IsPattern {
			useSpec.TimeStyle = DateStyleNone
		}
	}
	loc := effectiveDateLocale("")
	pat := resolveDateFormatPattern(useSpec, loc)
	t, err := parseICUPattern(input, pat, loc, time.UTC, LenientParsingEnabled())
	if err != nil {
		return nil, err
	}
	d := DateFromTime(t)
	return &d, nil
}

// Time is an immutable time-of-day value (hour, minute, second, microsecond)
// with no date or timezone component (port of Cake\I18n\Time).
type Time struct {
	hour        int
	minute      int
	second      int
	microsecond int
}

// TimeFromHMS constructs a Time from hour, minute, second, and microsecond.
func TimeFromHMS(hour, minute, second, microsecond int) Time {
	return Time{
		hour:        hour,
		minute:      minute,
		second:      second,
		microsecond: microsecond,
	}
}

// TimeFromTime extracts the time-of-day components from a Go time.Time.
func TimeFromTime(t time.Time) Time {
	return Time{
		hour:        t.Hour(),
		minute:      t.Minute(),
		second:      t.Second(),
		microsecond: t.Nanosecond() / 1000,
	}
}

// NewTime parses a time-of-day string (e.g. "10:33:44.123456", "20:00", "13:59:28").
func NewTime(input string) (Time, error) {
	s := strings.TrimSpace(input)
	if s == "" {
		return TimeFromTime(Now(time.UTC).t), nil
	}
	layouts := []string{
		"15:04:05.999999",
		"15:04:05",
		"15:04",
		"3:04:05 PM",
		"3:04 PM",
		"3:04:05PM",
		"3:04PM",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return TimeFromTime(t), nil
		}
	}
	return Time{}, fmt.Errorf("%w: invalid time string %q", ErrParse, input)
}

// Hour returns the hour (0..23).
func (tm Time) Hour() int { return tm.hour }

// Minute returns the minute (0..59).
func (tm Time) Minute() int { return tm.minute }

// Second returns the second (0..59).
func (tm Time) Second() int { return tm.second }

// Microsecond returns the microsecond (0..999999).
func (tm Time) Microsecond() int { return tm.microsecond }

func (tm Time) asTime() time.Time {
	return time.Date(1970, 1, 1, tm.hour, tm.minute, tm.second, tm.microsecond*1000, time.UTC)
}

// Format formats tm using a PHP time format string (e.g. "H:i:s.u", "H:i:s").
func (tm Time) Format(phpFormat string) string {
	return formatPHPDate(tm.asTime(), phpFormat)
}

// I18nFormat formats tm using spec and optional locale. Passing UnixFormat()
// returns ErrUnsupportedFormat (matching CakePHP's Time::i18nFormat).
func (tm Time) I18nFormat(spec DateFormatSpec, locale string) (string, error) {
	if spec.IsUnix {
		return "", fmt.Errorf("%w: UnixTimestampFormat is not supported for Time", ErrUnsupportedFormat)
	}
	if !spec.IsPattern {
		spec.DateStyle = DateStyleNone
	}
	loc := effectiveDateLocale(locale)
	pat := resolveDateFormatPattern(spec, loc)
	return formatICUPattern(tm.asTime(), pat, loc), nil
}

// Nice formats tm using DateStyleMedium in locale.
func (tm Time) Nice(locale string) string {
	out, _ := tm.I18nFormat(timeNiceFmt, locale)
	return out
}

// String formats tm using the configured Time ToString format.
func (tm Time) String() string {
	dateConfigMu.RLock()
	spec := timeToStringFmt
	dateConfigMu.RUnlock()
	out, _ := tm.I18nFormat(spec, "")
	return out
}

// MarshalJSON serializes tm according to SetTimeJSONEncodeFormat or
// SetTimeJSONEncodeFunc.
func (tm Time) MarshalJSON() ([]byte, error) {
	dateConfigMu.RLock()
	fn := timeJSONFn
	spec := timeJSONFmt
	dateConfigMu.RUnlock()

	if fn != nil {
		return json.Marshal(fn(tm))
	}
	out, err := tm.I18nFormat(spec, "")
	if err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

// ParseTime parses a localized time-of-day string into a Time (port of Time::parseTime).
func ParseTime(input string, spec *DateFormatSpec) (*Time, error) {
	var useSpec DateFormatSpec
	if spec == nil {
		useSpec = DateTimeStyleFormat(DateStyleNone, DateStyleShort)
	} else {
		useSpec = *spec
		if !useSpec.IsPattern {
			useSpec.DateStyle = DateStyleNone
		}
	}
	loc := effectiveDateLocale("")
	pat := resolveDateFormatPattern(useSpec, loc)
	t, err := parseICUPattern(input, pat, loc, time.UTC, LenientParsingEnabled())
	if err != nil {
		return nil, err
	}
	tm := TimeFromTime(t)
	return &tm, nil
}

// DateInterval represents a calendar/duration step for DatePeriod and DateTimePeriod.
type DateInterval struct {
	Years   int
	Months  int
	Days    int
	Hours   int
	Minutes int
	Seconds int
}

// DatePeriod iterates over a sequence of Dates separated by an interval
// (port of Cake\I18n\DatePeriod).
type DatePeriod struct {
	start       Date
	interval    DateInterval
	recurrences int
}

// NewDatePeriod creates a DatePeriod starting at start, stepping by interval
// for recurrences additional occurrences (total recurrences+1 Dates).
func NewDatePeriod(start Date, interval DateInterval, recurrences int) DatePeriod {
	return DatePeriod{start: start, interval: interval, recurrences: recurrences}
}

// All returns all Dates in the period.
func (p DatePeriod) All() []Date {
	if p.recurrences < 0 {
		return nil
	}
	out := make([]Date, 0, p.recurrences+1)
	cur := p.start.midnightUTC()
	for i := 0; i <= p.recurrences; i++ {
		out = append(out, DateFromTime(cur))
		cur = cur.AddDate(p.interval.Years, p.interval.Months, p.interval.Days)
	}
	return out
}

// Seq returns a Go iterator over all Dates in the period.
func (p DatePeriod) Seq() iter.Seq[Date] {
	return func(yield func(Date) bool) {
		for _, d := range p.All() {
			if !yield(d) {
				return
			}
		}
	}
}

// DateTimePeriod iterates over a sequence of DateTimes separated by an interval
// (port of Cake\I18n\DateTimePeriod).
type DateTimePeriod struct {
	start       DateTime
	interval    DateInterval
	recurrences int
}

// NewDateTimePeriod creates a DateTimePeriod starting at start, stepping by
// interval for recurrences additional occurrences (total recurrences+1 DateTimes).
func NewDateTimePeriod(start DateTime, interval DateInterval, recurrences int) DateTimePeriod {
	return DateTimePeriod{start: start, interval: interval, recurrences: recurrences}
}

// All returns all DateTimes in the period.
func (p DateTimePeriod) All() []DateTime {
	if p.recurrences < 0 {
		return nil
	}
	out := make([]DateTime, 0, p.recurrences+1)
	cur := p.start.t
	stepDur := time.Duration(p.interval.Hours)*time.Hour +
		time.Duration(p.interval.Minutes)*time.Minute +
		time.Duration(p.interval.Seconds)*time.Second
	for i := 0; i <= p.recurrences; i++ {
		out = append(out, DateTimeFromTime(cur))
		if p.interval.Years != 0 || p.interval.Months != 0 || p.interval.Days != 0 {
			cur = cur.AddDate(p.interval.Years, p.interval.Months, p.interval.Days)
		}
		if stepDur != 0 {
			cur = cur.Add(stepDur)
		}
	}
	return out
}

// Seq returns a Go iterator over all DateTimes in the period.
func (p DateTimePeriod) Seq() iter.Seq[DateTime] {
	return func(yield func(DateTime) bool) {
		for _, dt := range p.All() {
			if !yield(dt) {
				return
			}
		}
	}
}

// TimezoneFilter mirrors PHP's DateTimeZone region filter bitmask constants.
type TimezoneFilter int

const (
	// TimezoneAfrica filters African timezones.
	TimezoneAfrica TimezoneFilter = 1 << iota
	// TimezoneAmerica filters American timezones.
	TimezoneAmerica
	// TimezoneAntarctica filters Antarctic timezones.
	TimezoneAntarctica
	// TimezoneArctic filters Arctic timezones.
	TimezoneArctic
	// TimezoneAsia filters Asian timezones.
	TimezoneAsia
	// TimezoneAtlantic filters Atlantic timezones.
	TimezoneAtlantic
	// TimezoneAustralia filters Australian timezones.
	TimezoneAustralia
	// TimezoneEurope filters European timezones.
	TimezoneEurope
	// TimezoneIndian filters Indian Ocean timezones.
	TimezoneIndian
	// TimezonePacific filters Pacific timezones.
	TimezonePacific
	// TimezoneUTC includes UTC.
	TimezoneUTC
	// TimezonePerCountry filters by ISO 3166-1 alpha-2 country code.
	TimezonePerCountry

	// TimezoneAll includes all standard IANA regions plus UTC.
	TimezoneAll = TimezoneAfrica | TimezoneAmerica | TimezoneAntarctica |
		TimezoneArctic | TimezoneAsia | TimezoneAtlantic | TimezoneAustralia |
		TimezoneEurope | TimezoneIndian | TimezonePacific | TimezoneUTC
)

// ListTimezonesOptions configures ListTimezonesGrouped and ListTimezonesFlat.
type ListTimezonesOptions struct {
	// Pattern is an optional regular expression matched against IANA timezone IDs.
	Pattern string
	// Filter restricts zones by region bitmask or TimezonePerCountry (defaults to TimezoneAll).
	Filter TimezoneFilter
	// Country is the ISO 3166-1 alpha-2 country code used when Filter == TimezonePerCountry.
	Country string
	// Abbr appends the timezone abbreviation at Now() (respecting SetTestNow).
	Abbr bool
	// Before is inserted before the abbreviation (defaults to " - ").
	Before string
	// After is appended after the abbreviation.
	After string
}

type zoneEntry struct {
	id      string
	country string
}

var (
	zoneTabOnce sync.Once
	zoneEntries []zoneEntry
)

func loadZoneEntries() []zoneEntry {
	zoneTabOnce.Do(func() {
		seen := make(map[string]bool)
		var entries []zoneEntry
		for _, path := range []string{"/usr/share/zoneinfo/zone.tab", "/usr/share/zoneinfo/zone1970.tab"} {
			f, err := os.Open(path)
			if err != nil {
				continue
			}
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				line := strings.TrimSpace(sc.Text())
				if line == "" || strings.HasPrefix(line, "#") {
					continue
				}
				fields := strings.Split(line, "\t")
				if len(fields) < 3 {
					continue
				}
				cc := fields[0]
				id := fields[2]
				if !seen[id] {
					seen[id] = true
					entries = append(entries, zoneEntry{id: id, country: cc})
				}
			}
			_ = f.Close()
			if len(entries) > 0 {
				break
			}
		}
		if !seen["UTC"] {
			entries = append(entries, zoneEntry{id: "UTC"})
		}
		zoneEntries = entries
	})
	return zoneEntries
}

func filterZoneIDs(opts ListTimezonesOptions) ([]string, error) {
	var re *regexp.Regexp
	if opts.Pattern != "" {
		// Strip optional PCRE delimiters like "#^Asia/#" if present.
		pat := stripPCREDelimiters(opts.Pattern)
		var err error
		re, err = regexp.Compile(pat)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid timezone regex %q: %w", ErrInvalidFormat, opts.Pattern, err)
		}
	}

	filter := opts.Filter
	if filter == 0 {
		filter = TimezoneAll
	}
	country := strings.ToUpper(strings.TrimSpace(opts.Country))

	entries := loadZoneEntries()
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if filter == TimezonePerCountry {
			if country == "" || !countryMatches(e.country, country) {
				continue
			}
		} else {
			regionBit := timezoneRegionBit(e.id)
			if regionBit == 0 || (filter&regionBit) == 0 {
				continue
			}
		}
		if re != nil && !re.MatchString(e.id) {
			continue
		}
		out = append(out, e.id)
	}
	return out, nil
}

func stripPCREDelimiters(pat string) string {
	if len(pat) >= 2 {
		first := pat[0]
		if (first == '/' || first == '#' || first == '~') && pat[len(pat)-1] == first {
			return pat[1 : len(pat)-1]
		}
	}
	return pat
}

func countryMatches(entryCC, wantCC string) bool {
	for _, c := range strings.Split(entryCC, ",") {
		if strings.EqualFold(strings.TrimSpace(c), wantCC) {
			return true
		}
	}
	return false
}

func timezoneRegionBit(id string) TimezoneFilter {
	if id == "UTC" {
		return TimezoneUTC
	}
	region, _, ok := strings.Cut(id, "/")
	if !ok {
		return 0
	}
	switch region {
	case "Africa":
		return TimezoneAfrica
	case "America":
		return TimezoneAmerica
	case "Antarctica":
		return TimezoneAntarctica
	case "Arctic":
		return TimezoneArctic
	case "Asia":
		return TimezoneAsia
	case "Atlantic":
		return TimezoneAtlantic
	case "Australia":
		return TimezoneAustralia
	case "Europe":
		return TimezoneEurope
	case "Indian":
		return TimezoneIndian
	case "Pacific":
		return TimezonePacific
	default:
		return 0
	}
}

// ListTimezonesGrouped returns IANA timezones grouped by top-level region
// (port of Cake\I18n\DateTime::listTimezones with group=true).
func ListTimezonesGrouped(opts ListTimezonesOptions) (map[string]map[string]string, error) {
	ids, err := filterZoneIDs(opts)
	if err != nil {
		return nil, err
	}
	before := opts.Before
	if before == "" && opts.Abbr {
		before = " - "
	}
	now := Now(time.UTC).t

	grouped := make(map[string]map[string]string)
	for _, id := range ids {
		abbrSuffix := ""
		if opts.Abbr {
			if loc, err := time.LoadLocation(id); err == nil {
				abbr, _ := now.In(loc).Zone()
				abbrSuffix = before + abbr + opts.After
			}
		}
		if region, rest, ok := strings.Cut(id, "/"); ok {
			if grouped[region] == nil {
				grouped[region] = make(map[string]string)
			}
			grouped[region][id] = rest + abbrSuffix
		} else {
			if grouped[id] == nil {
				grouped[id] = make(map[string]string)
			}
			grouped[id][id] = id + abbrSuffix
		}
	}
	return grouped, nil
}

// ListTimezonesFlat returns matching IANA timezones as a flat map[id]id
// (port of Cake\I18n\DateTime::listTimezones with group=false).
func ListTimezonesFlat(opts ListTimezonesOptions) (map[string]string, error) {
	ids, err := filterZoneIDs(opts)
	if err != nil {
		return nil, err
	}
	flat := make(map[string]string, len(ids))
	for _, id := range ids {
		flat[id] = id
	}
	return flat, nil
}

// ToDateTime converts a DateTime, time.Time, Date, numeric Unix timestamp, or
// formatted string (default PHP ATOM / RFC3339) into a *DateTime, returning
// nil on failure (port of Cake\I18n\toDateTime).
func ToDateTime(value any, phpFormat ...string) *DateTime {
	format := "Y-m-d\\TH:i:sP" // PHP DateTimeInterface::ATOM
	if len(phpFormat) > 0 && phpFormat[0] != "" {
		format = phpFormat[0]
	}

	switch v := value.(type) {
	case nil:
		return nil
	case DateTime:
		cp := v
		return &cp
	case *DateTime:
		if v == nil {
			return nil
		}
		cp := *v
		return &cp
	case time.Time:
		dt := DateTimeFromTime(v)
		return &dt
	case Date:
		dt := DateTimeFromTime(v.midnightUTC().In(DefaultTimezone()))
		return &dt
	case *Date:
		if v == nil {
			return nil
		}
		dt := DateTimeFromTime(v.midnightUTC().In(DefaultTimezone()))
		return &dt
	case int:
		dt := DateTimeFromTimestamp(float64(v))
		return &dt
	case int64:
		dt := DateTimeFromTimestamp(float64(v))
		return &dt
	case int32:
		dt := DateTimeFromTimestamp(float64(v))
		return &dt
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil
		}
		dt := DateTimeFromTimestamp(v)
		return &dt
	case float32:
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil
		}
		dt := DateTimeFromTimestamp(f)
		return &dt
	case string:
		if strings.TrimSpace(v) == "" {
			return nil
		}
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			dt := DateTimeFromTimestamp(f)
			return &dt
		}
		t, err := parsePHPFormat(v, format, DefaultTimezone())
		if err != nil {
			return nil
		}
		dt := DateTimeFromTime(t)
		return &dt
	default:
		return nil
	}
}

// ToDate converts a Date, DateTime, time.Time, numeric Unix timestamp, or
// formatted string (default "Y-m-d") into a *Date, returning nil on failure
// (port of Cake\I18n\toDate).
func ToDate(value any, phpFormat ...string) *Date {
	format := "Y-m-d"
	if len(phpFormat) > 0 && phpFormat[0] != "" {
		format = phpFormat[0]
	}

	switch v := value.(type) {
	case nil:
		return nil
	case Date:
		cp := v
		return &cp
	case *Date:
		if v == nil {
			return nil
		}
		cp := *v
		return &cp
	case DateTime:
		d := DateFromTime(v.t)
		return &d
	case *DateTime:
		if v == nil {
			return nil
		}
		d := DateFromTime(v.t)
		return &d
	case time.Time:
		d := DateFromTime(v)
		return &d
	case int:
		dt := DateTimeFromTimestamp(float64(v))
		d := DateFromTime(dt.t)
		return &d
	case int64:
		dt := DateTimeFromTimestamp(float64(v))
		d := DateFromTime(dt.t)
		return &d
	case int32:
		dt := DateTimeFromTimestamp(float64(v))
		d := DateFromTime(dt.t)
		return &d
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil
		}
		dt := DateTimeFromTimestamp(v)
		d := DateFromTime(dt.t)
		return &d
	case float32:
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil
		}
		dt := DateTimeFromTimestamp(f)
		d := DateFromTime(dt.t)
		return &d
	case string:
		if strings.TrimSpace(v) == "" {
			return nil
		}
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			dt := DateTimeFromTimestamp(f)
			d := DateFromTime(dt.t)
			return &d
		}
		t, err := parsePHPFormat(v, format, time.UTC)
		if err != nil {
			return nil
		}
		d := DateFromTime(t)
		return &d
	default:
		return nil
	}
}

// parseDateTimeInput parses absolute date/time strings and PHP-style relative
// expressions (e.g. "+4 months +2 weeks +3 days", "-12 seconds", "5 days ago",
// "yesterday", "now", "Thu Jan 14 13:59:28 2010", "2007-9-24").
func parseDateTimeInput(input string, base time.Time, loc *time.Location) (time.Time, error) {
	if loc == nil {
		loc = time.UTC
	}
	s := strings.TrimSpace(input)
	lower := strings.ToLower(s)
	switch lower {
	case "", "now":
		return base.In(loc), nil
	case "today":
		b := base.In(loc)
		return time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, loc), nil
	case "yesterday":
		b := base.In(loc).AddDate(0, 0, -1)
		return time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, loc), nil
	case "tomorrow":
		b := base.In(loc).AddDate(0, 0, 1)
		return time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, loc), nil
	}

	// Relative expressions: e.g. "+4 months +2 weeks +3 days", "-12 seconds", "5 days ago", "8 years", "+1month".
	if t, ok := parseRelativeExpr(lower, base.In(loc)); ok {
		return t, nil
	}

	// Short ISO offsets like "2014-01-01T00:00:00+09" or "2014-01-01T00:00:00+00" or "2014-01-01T00:00Z".
	if t, ok := parseShortOffsetISO(s); ok {
		return t, nil
	}

	// Absolute layouts with timezone embedded.
	tzLayouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999 MST",
		"2006-01-02 15:04:05 MST",
		"2006-01-02T15:04:05.999999Z07:00",
		"2006-01-02T15:04:05Z07:00",
		"2006-01-02T15:04Z07:00",
		time.RFC1123Z,
		time.RFC1123,
		time.RFC822Z,
		time.RFC822,
	}
	for _, layout := range tzLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}

	// Absolute layouts in the given location.
	localLayouts := []string{
		"2006-01-02 15:04:05.999999",
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
		"2006-01-02T15:04:05.999999",
		"2006-01-02T15:04:05",
		"2006-01-02T15:04",
		"2006-01-02",
		"2006-1-2",
		"2006-1-2 15:04:05",
		"2006-1-2 15:04",
		"Mon Jan 2 15:04:05 2006",
		"Mon Jan 02 15:04:05 2006",
		time.ANSIC,
	}
	for _, layout := range localLayouts {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t, nil
		}
	}

	return time.Time{}, fmt.Errorf("%w: unable to parse date/time %q", ErrParse, input)
}

var shortOffsetISORE = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(?::\d{2})?(?:\.\d+)?)([+-])(\d{2})(?::?(\d{2}))?$`)

func parseShortOffsetISO(s string) (time.Time, bool) {
	m := shortOffsetISORE.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}, false
	}
	dtPart := m[1]
	sign := m[2]
	hh := m[3]
	mm := m[4]
	if mm == "" {
		mm = "00"
	}
	if len(dtPart) == len("2006-01-02T15:04") {
		dtPart += ":00"
	}
	full := dtPart + sign + hh + ":" + mm
	t, err := time.Parse(time.RFC3339Nano, full)
	if err != nil {
		return time.Time{}, false
	}
	hVal, _ := strconv.Atoi(hh)
	mVal, _ := strconv.Atoi(mm)
	off := hVal*3600 + mVal*60
	if sign == "-" {
		off = -off
	}
	if off == 0 {
		return t.In(time.UTC), true
	}
	return t.In(time.FixedZone("Fixed"+sign+hh+":"+mm, off)), true
}

var relPartRE = regexp.MustCompile(`([+-]?\s*\d+)\s*(years?|months?|weeks?|days?|hours?|minutes?|mins?|seconds?|secs?)(?:\s+ago)?`)

func parseRelativeExpr(s string, base time.Time) (time.Time, bool) {
	cleaned := strings.ReplaceAll(s, ",", " ")
	matches := relPartRE.FindAllStringSubmatchIndex(cleaned, -1)
	if len(matches) == 0 {
		return time.Time{}, false
	}
	// Verify nothing unexpected lies outside matched tokens.
	covered := make([]bool, len(cleaned))
	for _, m := range matches {
		for i := m[0]; i < m[1]; i++ {
			covered[i] = true
		}
	}
	for i := 0; i < len(cleaned); i++ {
		if !covered[i] && cleaned[i] != ' ' && cleaned[i] != '\t' {
			return time.Time{}, false
		}
	}

	cur := base
	for _, m := range matches {
		fullMatch := cleaned[m[0]:m[1]]
		numStr := strings.ReplaceAll(cleaned[m[2]:m[3]], " ", "")
		unit := cleaned[m[4]:m[5]]
		n, err := strconv.Atoi(numStr)
		if err != nil {
			return time.Time{}, false
		}
		if strings.HasSuffix(fullMatch, "ago") && n > 0 {
			n = -n
		}
		switch {
		case strings.HasPrefix(unit, "year"):
			cur = cur.AddDate(n, 0, 0)
		case strings.HasPrefix(unit, "month"):
			cur = cur.AddDate(0, n, 0)
		case strings.HasPrefix(unit, "week"):
			cur = cur.AddDate(0, 0, n*7)
		case strings.HasPrefix(unit, "day"):
			cur = cur.AddDate(0, 0, n)
		case strings.HasPrefix(unit, "hour"):
			cur = cur.Add(time.Duration(n) * time.Hour)
		case strings.HasPrefix(unit, "min"):
			cur = cur.Add(time.Duration(n) * time.Minute)
		case strings.HasPrefix(unit, "sec"):
			cur = cur.Add(time.Duration(n) * time.Second)
		}
	}
	return cur, true
}

// formatPHPDate formats t according to PHP date() specifiers.
func formatPHPDate(t time.Time, format string) string {
	var b strings.Builder
	for i := 0; i < len(format); i++ {
		ch := format[i]
		if ch == '\\' && i+1 < len(format) {
			i++
			b.WriteByte(format[i])
			continue
		}
		switch ch {
		case 'Y':
			fmt.Fprintf(&b, "%04d", t.Year())
		case 'y':
			fmt.Fprintf(&b, "%02d", t.Year()%100)
		case 'm':
			fmt.Fprintf(&b, "%02d", int(t.Month()))
		case 'n':
			b.WriteString(strconv.Itoa(int(t.Month())))
		case 'd':
			fmt.Fprintf(&b, "%02d", t.Day())
		case 'j':
			b.WriteString(strconv.Itoa(t.Day()))
		case 'H':
			fmt.Fprintf(&b, "%02d", t.Hour())
		case 'G':
			b.WriteString(strconv.Itoa(t.Hour()))
		case 'h':
			h := t.Hour() % 12
			if h == 0 {
				h = 12
			}
			fmt.Fprintf(&b, "%02d", h)
		case 'g':
			h := t.Hour() % 12
			if h == 0 {
				h = 12
			}
			b.WriteString(strconv.Itoa(h))
		case 'i':
			fmt.Fprintf(&b, "%02d", t.Minute())
		case 's':
			fmt.Fprintf(&b, "%02d", t.Second())
		case 'u':
			fmt.Fprintf(&b, "%06d", t.Nanosecond()/1000)
		case 'v':
			fmt.Fprintf(&b, "%03d", t.Nanosecond()/1e6)
		case 'P':
			_, off := t.Zone()
			b.WriteString(formatOffset(off, true))
		case 'O':
			_, off := t.Zone()
			b.WriteString(formatOffset(off, false))
		case 'c':
			_, off := t.Zone()
			fmt.Fprintf(&b, "%04d-%02d-%02dT%02d:%02d:%02d%s",
				t.Year(), int(t.Month()), t.Day(), t.Hour(), t.Minute(), t.Second(), formatOffset(off, true))
		case 'U':
			b.WriteString(strconv.FormatInt(t.Unix(), 10))
		default:
			b.WriteByte(ch)
		}
	}
	return b.String()
}

// parsePHPFormat parses input using a PHP DateTime::createFromFormat format string,
// including PHP's calendar day rollover (e.g. "31-02-2024" -> 2024-03-02).
func parsePHPFormat(input, format string, loc *time.Location) (time.Time, error) {
	if loc == nil {
		loc = time.UTC
	}
	year := 1970
	month := 1
	day := 1
	hour := 0
	minute := 0
	second := 0
	nsec := 0
	parsedLoc := loc
	hasDate := false
	hasTime := false

	pos := 0
	for i := 0; i < len(format); i++ {
		ch := format[i]
		if ch == '\\' && i+1 < len(format) {
			i++
			lit := format[i]
			if pos >= len(input) || input[pos] != lit {
				return time.Time{}, fmt.Errorf("%w: expected %q", ErrParse, lit)
			}
			pos++
			continue
		}
		switch ch {
		case 'Y':
			val, digits, nextPos, err := readNumber(input, pos, 4)
			if err != nil || digits != 4 {
				return time.Time{}, fmt.Errorf("%w: expected 4-digit year", ErrParse)
			}
			year = val
			hasDate = true
			pos = nextPos
		case 'y':
			val, digits, nextPos, err := readNumber(input, pos, 2)
			if err != nil || digits != 2 {
				return time.Time{}, fmt.Errorf("%w: expected 2-digit year", ErrParse)
			}
			if val >= 70 {
				val += 1900
			} else {
				val += 2000
			}
			year = val
			hasDate = true
			pos = nextPos
		case 'm', 'n':
			val, _, nextPos, err := readNumber(input, pos, 2)
			if err != nil {
				return time.Time{}, err
			}
			month = val
			hasDate = true
			pos = nextPos
		case 'd', 'j':
			val, _, nextPos, err := readNumber(input, pos, 2)
			if err != nil {
				return time.Time{}, err
			}
			day = val
			hasDate = true
			pos = nextPos
		case 'H', 'G':
			val, _, nextPos, err := readNumber(input, pos, 2)
			if err != nil {
				return time.Time{}, err
			}
			hour = val
			hasTime = true
			pos = nextPos
		case 'i':
			val, _, nextPos, err := readNumber(input, pos, 2)
			if err != nil {
				return time.Time{}, err
			}
			minute = val
			hasTime = true
			pos = nextPos
		case 's':
			val, _, nextPos, err := readNumber(input, pos, 2)
			if err != nil {
				return time.Time{}, err
			}
			second = val
			hasTime = true
			pos = nextPos
		case 'u':
			val, digits, nextPos, err := readNumber(input, pos, 6)
			if err != nil {
				return time.Time{}, err
			}
			for digits < 6 {
				val *= 10
				digits++
			}
			nsec = val * 1000
			hasTime = true
			pos = nextPos
		case 'P', 'O', 'T':
			tzLoc, nextPos, err := readTimezone(input, pos)
			if err != nil {
				return time.Time{}, err
			}
			parsedLoc = tzLoc
			pos = nextPos
		case 'U':
			f, err := strconv.ParseFloat(input[pos:], 64)
			if err != nil {
				return time.Time{}, fmt.Errorf("%w: invalid unix timestamp", ErrParse)
			}
			return DateTimeFromTimestamp(f).t, nil
		default:
			if pos >= len(input) || input[pos] != ch {
				return time.Time{}, fmt.Errorf("%w: expected literal %q at %q", ErrParse, ch, input[pos:])
			}
			pos++
		}
	}

	if pos != len(input) {
		return time.Time{}, fmt.Errorf("%w: trailing characters %q", ErrParse, input[pos:])
	}
	if !hasDate && !hasTime {
		return time.Time{}, fmt.Errorf("%w: no date or time parsed", ErrParse)
	}
	if hour < 0 || hour > 23 || minute < 0 || minute > 59 || second < 0 || second > 59 {
		return time.Time{}, fmt.Errorf("%w: time out of range", ErrParse)
	}
	// PHP's DateTime::createFromFormat rolls over invalid calendar days (e.g. 31-02-2024 -> 02-03-2024).
	return time.Date(year, time.Month(month), day, hour, minute, second, nsec, parsedLoc), nil
}
