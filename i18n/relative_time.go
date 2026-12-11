package i18n

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// TimeAgoOptions configures RelativeTimeFormatter.TimeAgoInWords and DateAgoInWords.
type TimeAgoOptions struct {
	From           *DateTime
	FromDate       *Date
	Timezone       *time.Location
	Format         *DateFormatSpec
	Accuracy       map[string]string
	AccuracyAll    string
	End            string
	RelativeString string
	AbsoluteString string
}

// RelativeTimeFormatter formats human-readable relative date and time
// differences (port of Cake\I18n\RelativeTimeFormatter).
type RelativeTimeFormatter struct{}

// NewRelativeTimeFormatter returns a RelativeTimeFormatter.
func NewRelativeTimeFormatter() RelativeTimeFormatter {
	return RelativeTimeFormatter{}
}

var defaultDateTimeWordAccuracy = map[string]string{
	"year":   "day",
	"month":  "day",
	"week":   "day",
	"day":    "hour",
	"hour":   "minute",
	"minute": "minute",
	"second": "second",
}

var defaultDateWordAccuracy = map[string]string{
	"year":   "day",
	"month":  "day",
	"week":   "day",
	"day":    "day",
	"hour":   "day",
	"minute": "day",
	"second": "day",
}

// DiffForHumans returns a concise single-unit relative string between first and
// second (defaults to Now in first's timezone when second is nil), matching
// CakePHP's RelativeTimeFormatter::diffForHumans.
func (RelativeTimeFormatter) DiffForHumans(first DateTime, second *DateTime, absolute bool) string {
	isNow := second == nil
	var other DateTime
	if isNow {
		other = Now(first.Location())
	} else {
		other = *second
	}

	y, m, d, h, minVal, s, isFuture := calendarDiff(first.t, other.t)
	var message string
	switch {
	case y > 0:
		message = Tdn("cake", "{0} year", "{0} years", y, y)
	case m > 0:
		message = Tdn("cake", "{0} month", "{0} months", m, m)
	case d >= 7:
		weeks := d / 7
		message = Tdn("cake", "{0} week", "{0} weeks", weeks, weeks)
	case d > 0:
		message = Tdn("cake", "{0} day", "{0} days", d, d)
	case h > 0:
		message = Tdn("cake", "{0} hour", "{0} hours", h, h)
	case minVal > 0:
		message = Tdn("cake", "{0} minute", "{0} minutes", minVal, minVal)
	default:
		message = Tdn("cake", "{0} second", "{0} seconds", s, s)
	}

	if absolute {
		return message
	}
	if isNow {
		if isFuture {
			return Td("cake", "{0} from now", message)
		}
		return Td("cake", "{0} ago", message)
	}
	if isFuture {
		return Td("cake", "{0} after", message)
	}
	return Td("cake", "{0} before", message)
}

// DiffDateForHumans returns a concise single-unit relative string between two Dates.
func (r RelativeTimeFormatter) DiffDateForHumans(first Date, second *Date, absolute bool) string {
	firstDT := DateTimeFromTime(time.Date(first.year, first.month, first.day, 0, 0, 0, 0, time.UTC))
	if second == nil {
		today := Today()
		secondDT := DateTimeFromTime(time.Date(today.year, today.month, today.day, 0, 0, 0, 0, time.UTC))
		// Emulate CakePHP's isNow=true branch for Date::diffForHumans(null).
		y, m, d, h, minVal, s, isFuture := calendarDiff(firstDT.t, secondDT.t)
		var message string
		switch {
		case y > 0:
			message = Tdn("cake", "{0} year", "{0} years", y, y)
		case m > 0:
			message = Tdn("cake", "{0} month", "{0} months", m, m)
		case d >= 7:
			weeks := d / 7
			message = Tdn("cake", "{0} week", "{0} weeks", weeks, weeks)
		case d > 0:
			message = Tdn("cake", "{0} day", "{0} days", d, d)
		case h > 0:
			message = Tdn("cake", "{0} hour", "{0} hours", h, h)
		case minVal > 0:
			message = Tdn("cake", "{0} minute", "{0} minutes", minVal, minVal)
		default:
			message = Tdn("cake", "{0} second", "{0} seconds", s, s)
		}
		if absolute {
			return message
		}
		if isFuture {
			return Td("cake", "{0} from now", message)
		}
		return Td("cake", "{0} ago", message)
	}
	secondDT := DateTimeFromTime(time.Date(second.year, second.month, second.day, 0, 0, 0, 0, time.UTC))
	return r.DiffForHumans(firstDT, &secondDT, absolute)
}

// calendarDiff computes PHP DateTime::diff(other) style positive components and
// whether first > second (invert=1 in PHP).
func calendarDiff(first, second time.Time) (years, months, days, hours, minutes, seconds int, firstAfterSecond bool) {
	a, b := first.UTC(), second.UTC()
	if a.After(b) {
		firstAfterSecond = true
		a, b = b, a
	}

	y := b.Year() - a.Year()
	m := int(b.Month()) - int(a.Month())
	d := b.Day() - a.Day()
	h := b.Hour() - a.Hour()
	mi := b.Minute() - a.Minute()
	s := b.Second() - a.Second()

	if s < 0 {
		s += 60
		mi--
	}
	if mi < 0 {
		mi += 60
		h--
	}
	if h < 0 {
		h += 24
		d--
	}
	if d < 0 {
		// Days in the month preceding b's month.
		prevMonthDays := time.Date(b.Year(), b.Month(), 0, 0, 0, 0, 0, time.UTC).Day()
		d += prevMonthDays
		m--
	}
	if m < 0 {
		m += 12
		y--
	}
	return y, m, d, h, mi, s, firstAfterSecond
}

// TimeAgoInWords formats a DateTime relative to now (or opts.From) with
// configurable accuracy, end cutoff, and format strings.
func (RelativeTimeFormatter) TimeAgoInWords(dt DateTime, opts TimeAgoOptions) string {
	from := Now(dt.Location())
	if opts.From != nil {
		from = *opts.From
	}
	accuracy := buildAccuracyMap(defaultDateTimeWordAccuracy, opts)
	endStr := opts.End
	if endStr == "" {
		endStr = "+1 month"
	}
	format := DateTimeStyleFormat(DateStyleShort, DateStyleNone)
	if opts.Format != nil {
		format = *opts.Format
	}
	relStr := opts.RelativeString
	if relStr == "" {
		relStr = Td("cake", "%s ago")
	}
	absStr := opts.AbsoluteString
	if absStr == "" {
		absStr = Td("cake", "on %s")
	}

	target := dt
	if opts.Timezone != nil {
		target = dt.In(opts.Timezone)
	}

	nowSec := from.Unix()
	inSec := target.Unix()
	diff := absInt64(inSec - nowSec)
	backwards := inSec > nowSec

	if diff == 0 {
		return Td("cake", "just now")
	}

	endTime, err := parseDateTimeInput(endStr, from.t, from.Location())
	if err == nil {
		endDiff := absInt64(nowSec - endTime.Unix())
		if diff > endDiff {
			formatted, _ := target.I18nFormat(format, nil, "")
			return fmt.Sprintf(absStr, formatted)
		}
	}

	return formatAgoDiff(target.t, from.t, diff, backwards, accuracy, relStr, false)
}

// DateAgoInWords formats a Date relative to today (or opts.FromDate) with
// day-granularity accuracy, end cutoff, and format strings.
func (RelativeTimeFormatter) DateAgoInWords(d Date, opts TimeAgoOptions) string {
	fromDate := Today()
	if opts.FromDate != nil {
		fromDate = *opts.FromDate
	}
	accuracy := buildAccuracyMap(defaultDateWordAccuracy, opts)
	endStr := opts.End
	if endStr == "" {
		endStr = "+1 month"
	}
	format := DateTimeStyleFormat(DateStyleShort, DateStyleNone)
	if opts.Format != nil {
		format = *opts.Format
	}
	relStr := opts.RelativeString
	if relStr == "" {
		relStr = Td("cake", "%s ago")
	}
	absStr := opts.AbsoluteString
	if absStr == "" {
		absStr = Td("cake", "on %s")
	}

	targetTime := time.Date(d.year, d.month, d.day, 0, 0, 0, 0, time.UTC)
	fromTime := time.Date(fromDate.year, fromDate.month, fromDate.day, 0, 0, 0, 0, time.UTC)

	nowSec := fromTime.Unix()
	inSec := targetTime.Unix()
	diff := absInt64(inSec - nowSec)
	backwards := inSec > nowSec

	if diff == 0 {
		return Td("cake", "today")
	}

	endTime, err := parseDateTimeInput(endStr, fromTime, time.UTC)
	if err == nil {
		endMid := time.Date(endTime.Year(), endTime.Month(), endTime.Day(), 0, 0, 0, 0, time.UTC)
		endDiff := absInt64(nowSec - endMid.Unix())
		if diff > endDiff {
			formatted, _ := d.I18nFormat(format, "")
			return fmt.Sprintf(absStr, formatted)
		}
	}

	return formatAgoDiff(targetTime, fromTime, diff, backwards, accuracy, relStr, true)
}

func buildAccuracyMap(defaults map[string]string, opts TimeAgoOptions) map[string]string {
	m := make(map[string]string, len(defaults))
	if opts.AccuracyAll != "" {
		for k := range defaults {
			m[k] = opts.AccuracyAll
		}
		return m
	}
	for k, v := range defaults {
		m[k] = v
	}
	for k, v := range opts.Accuracy {
		m[k] = v
	}
	return m
}

func formatAgoDiff(target, from time.Time, diff int64, backwards bool, accuracy map[string]string, relStr string, dateOnly bool) string {
	var years, months, weeks, days, hours, minutes, seconds int

	if diff >= 604800 {
		// Calendar-based breakdown mirroring CakePHP RelativeTimeFormatter::_diffData.
		var future, past time.Time
		if backwards {
			future, past = target.UTC(), from.UTC()
		} else {
			future, past = from.UTC(), target.UTC()
		}

		years = future.Year() - past.Year()
		months = int(future.Month()) - int(past.Month())
		days = future.Day() - past.Day()

		if years > 0 && months != 0 {
			months += 12 * years
			years = int(math.Floor(float64(months) / 12))
			months %= 12
		}
		if years > 0 && months < 0 {
			years--
			months += 12
		}

		if days < 0 {
			var daysInPrev int
			if backwards {
				daysInPrev = time.Date(future.Year(), future.Month(), 0, 0, 0, 0, 0, time.UTC).Day()
			} else {
				daysInPrev = daysInMonth(past.Year(), past.Month())
			}
			days += daysInPrev
			months--
			if months < 0 {
				months += 12
				years--
			}
		}

		if months == 0 && years >= 1 && diff < int64(years)*31536000 {
			years--
			months = 11
		}

		if days >= 7 {
			weeks = days / 7
			days %= 7
		}
	} else {
		rem := diff
		days = int(rem / 86400)
		rem -= int64(days) * 86400
		hours = int(rem / 3600)
		rem -= int64(hours) * 3600
		minutes = int(rem / 60)
		rem -= int64(minutes) * 60
		seconds = int(rem)
	}

	var fWord string
	switch {
	case years > 0:
		fWord = accuracy["year"]
	case months > 0:
		fWord = accuracy["month"]
	case weeks > 0:
		fWord = accuracy["week"]
	case days > 0:
		fWord = accuracy["day"]
	case hours > 0:
		fWord = accuracy["hour"]
	case minutes > 0:
		fWord = accuracy["minute"]
	default:
		fWord = accuracy["second"]
	}

	fNum := accuracyLevel(fWord)
	if dateOnly && fNum > 4 {
		fNum = 4
	}

	var parts []string
	if years > 0 && fNum >= 1 {
		parts = append(parts, Tdn("cake", "{0} year", "{0} years", years, years))
	}
	if months > 0 && fNum >= 2 {
		parts = append(parts, Tdn("cake", "{0} month", "{0} months", months, months))
	}
	if weeks > 0 && fNum >= 3 {
		parts = append(parts, Tdn("cake", "{0} week", "{0} weeks", weeks, weeks))
	}
	if days > 0 && fNum >= 4 {
		parts = append(parts, Tdn("cake", "{0} day", "{0} days", days, days))
	}
	if !dateOnly {
		if hours > 0 && fNum >= 5 {
			parts = append(parts, Tdn("cake", "{0} hour", "{0} hours", hours, hours))
		}
		if minutes > 0 && fNum >= 6 {
			parts = append(parts, Tdn("cake", "{0} minute", "{0} minutes", minutes, minutes))
		}
		if seconds > 0 && fNum >= 7 {
			parts = append(parts, Tdn("cake", "{0} second", "{0} seconds", seconds, seconds))
		}
	}

	relDate := strings.Join(parts, ", ")
	if !backwards {
		if relDate != "" {
			return fmt.Sprintf(relStr, relDate)
		}
		return aboutAgoString(fWord)
	}
	if relDate != "" {
		return relDate
	}
	return aboutInString(fWord)
}

func accuracyLevel(word string) int {
	switch word {
	case "year":
		return 1
	case "month":
		return 2
	case "week":
		return 3
	case "day":
		return 4
	case "hour":
		return 5
	case "minute":
		return 6
	default:
		return 7
	}
}

func aboutAgoString(unit string) string {
	switch unit {
	case "second":
		return Td("cake", "about a second ago")
	case "minute":
		return Td("cake", "about a minute ago")
	case "hour":
		return Td("cake", "about an hour ago")
	case "day":
		return Td("cake", "about a day ago")
	case "week":
		return Td("cake", "about a week ago")
	case "month":
		return Td("cake", "about a month ago")
	case "year":
		return Td("cake", "about a year ago")
	default:
		return Td("cake", "just now")
	}
}

func aboutInString(unit string) string {
	switch unit {
	case "second":
		return Td("cake", "in about a second")
	case "minute":
		return Td("cake", "in about a minute")
	case "hour":
		return Td("cake", "in about an hour")
	case "day":
		return Td("cake", "in about a day")
	case "week":
		return Td("cake", "in about a week")
	case "month":
		return Td("cake", "in about a month")
	case "year":
		return Td("cake", "in about a year")
	default:
		return Td("cake", "just now")
	}
}

func absInt64(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}
