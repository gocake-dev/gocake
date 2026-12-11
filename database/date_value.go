package database

import (
	"database/sql/driver"
	"fmt"
	"regexp"
	"strconv"
	"time"
)

// Date is a calendar date without a time of day or a zone: the Go value
// of "date" columns, as CakePHP's Date (ChronosDate) is. The zero Date
// is not a valid date; IsZero reports it.
type Date struct {
	Year  int
	Month time.Month
	Day   int
}

// NewDate returns the date year-month-day; values past their range roll
// over as time.Date does (February 30 is March 1 or 2).
func NewDate(year int, month time.Month, day int) Date {
	return DateOf(time.Date(year, month, day, 0, 0, 0, 0, time.UTC))
}

// DateOf returns the date of t's wall clock in t's own zone.
func DateOf(t time.Time) Date {
	y, m, d := t.Date()
	return Date{Year: y, Month: m, Day: d}
}

// ParseDate reads a date written "2006-01-02".
func ParseDate(s string) (Date, error) {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return Date{}, fmt.Errorf("%w: %q is not a date", errDateParse, s)
	}
	return DateOf(t), nil
}

// String writes the date as "2006-01-02".
func (d Date) String() string {
	return fmt.Sprintf("%04d-%02d-%02d", d.Year, int(d.Month), d.Day)
}

// IsZero reports whether d is the zero Date.
func (d Date) IsZero() bool {
	return d == Date{}
}

// In returns the start of the day d in loc.
func (d Date) In(loc *time.Location) time.Time {
	return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, loc)
}

// Compare returns -1, 0 or +1 as d is before, the same as or after o.
func (d Date) Compare(o Date) int {
	return d.In(time.UTC).Compare(o.In(time.UTC))
}

// MarshalText writes the date as String does, so that a Date is
// "2006-01-02" in JSON.
func (d Date) MarshalText() ([]byte, error) {
	return []byte(d.String()), nil
}

// UnmarshalText reads a date written "2006-01-02"; "0000-00-00", which
// MarshalText writes for the zero Date, is the zero Date.
func (d *Date) UnmarshalText(b []byte) error {
	if string(b) == zeroDateText {
		*d = Date{}
		return nil
	}
	v, err := ParseDate(string(b))
	if err != nil {
		return err
	}
	*d = v
	return nil
}

// zeroDateText is how the zero Date is written.
const zeroDateText = "0000-00-00"

// Value makes a Date a database/sql argument: "2006-01-02", or NULL for
// the zero Date, which is no date.
func (d Date) Value() (driver.Value, error) {
	if d.IsZero() {
		return nil, nil
	}
	return d.String(), nil
}

// Scan reads a date column as DateType's ToGo does (text, or a
// time.Time from the driver); NULL and "0000-00-00" are the zero Date.
func (d *Date) Scan(src any) error {
	v, err := NewDateType("date").ToGo(src, nil)
	if err != nil {
		return err
	}
	if v == nil {
		*d = Date{}
		return nil
	}
	*d = v.(Date)
	return nil
}

// TimeOfDay is a time of day without a date or a zone: the Go value of
// "time" columns, as CakePHP's Time (ChronosTime) is. It keeps
// microseconds, as ChronosTime does.
type TimeOfDay struct {
	Hour        int
	Minute      int
	Second      int
	Microsecond int
}

const microsPerDay = int64(24 * time.Hour / time.Microsecond)

// NewTimeOfDay returns the time hour:minute:second.microsecond; a time
// past the end of the day wraps around it, as ChronosTime does (24:00 is
// midnight).
func NewTimeOfDay(hour, minute, second, microsecond int) TimeOfDay {
	us := ((int64(hour)*60+int64(minute))*60+int64(second))*1_000_000 + int64(microsecond)
	us %= microsPerDay
	if us < 0 {
		us += microsPerDay
	}
	return TimeOfDay{
		Hour:        int(us / 3_600_000_000),
		Minute:      int(us / 60_000_000 % 60),
		Second:      int(us / 1_000_000 % 60),
		Microsecond: int(us % 1_000_000),
	}
}

// TimeOfDayOf returns the time of day of t's wall clock in t's own zone,
// to the microsecond.
func TimeOfDayOf(t time.Time) TimeOfDay {
	return TimeOfDay{Hour: t.Hour(), Minute: t.Minute(), Second: t.Second(), Microsecond: t.Nanosecond() / 1000}
}

// timeOfDayText is the text ChronosTime reads: hours and minutes, then
// optionally seconds and a fraction, separated by ":" or ".", with white
// space around.
var timeOfDayText = regexp.MustCompile(`^[ \t\n\r\v\f]*(\d{1,2})[:.](\d{1,2})(?:[:.](\d{1,2})(?:\.(\d+))?)?[ \t\n\r\v\f]*$`)

// ParseTimeOfDay reads a time of day as CakePHP's Time does: "16:30",
// "16:30:15", "16:30:15.123456" (":" or "." between the parts). An hour
// past 24, or a minute or second past 59, is an error; "24:00" is
// midnight.
func ParseTimeOfDay(s string) (TimeOfDay, error) {
	m := timeOfDayText.FindStringSubmatch(s)
	if m == nil {
		return TimeOfDay{}, fmt.Errorf("%w: %q is not a time of day", errDateParse, s)
	}
	n := func(s string) int {
		v, _ := strconv.Atoi(s)
		return v
	}
	h, mi, sec := n(m[1]), n(m[2]), n(m[3])
	if h > 24 || mi > 59 || sec > 59 {
		return TimeOfDay{}, fmt.Errorf("%w: %q is not a time of day", errDateParse, s)
	}
	return NewTimeOfDay(h, mi, sec, fractionMicros(m[4])), nil
}

// String writes the time as "15:04:05", with six digits of fraction
// when it has microseconds.
func (t TimeOfDay) String() string {
	s := fmt.Sprintf("%02d:%02d:%02d", t.Hour, t.Minute, t.Second)
	if t.Microsecond != 0 {
		s += fmt.Sprintf(".%06d", t.Microsecond)
	}
	return s
}

// On returns the time t on the date d in loc.
func (t TimeOfDay) On(d Date, loc *time.Location) time.Time {
	return time.Date(d.Year, d.Month, d.Day, t.Hour, t.Minute, t.Second, t.Microsecond*1000, loc)
}

// Compare returns -1, 0 or +1 as t is before, the same as or after o.
func (t TimeOfDay) Compare(o TimeOfDay) int {
	return t.On(Date{1970, 1, 1}, time.UTC).Compare(o.On(Date{1970, 1, 1}, time.UTC))
}

// MarshalText writes the time as String does.
func (t TimeOfDay) MarshalText() ([]byte, error) {
	return []byte(t.String()), nil
}

// UnmarshalText reads a time of day as ParseTimeOfDay does.
func (t *TimeOfDay) UnmarshalText(b []byte) error {
	v, err := ParseTimeOfDay(string(b))
	if err != nil {
		return err
	}
	*t = v
	return nil
}

// Value makes a TimeOfDay a database/sql argument, written as String
// writes it.
func (t TimeOfDay) Value() (driver.Value, error) {
	return t.String(), nil
}

// Scan reads a time column as TimeType's ToGo does (text, or a time.Time
// from the driver). The zero TimeOfDay is midnight, so NULL is an error:
// scan a nullable column into sql.Null[TimeOfDay].
func (t *TimeOfDay) Scan(src any) error {
	if src == nil {
		return fmt.Errorf("%w: NULL to a time of day (use sql.Null[TimeOfDay])", ErrTypeConversion)
	}
	v, err := NewTimeType("time").ToGo(src, nil)
	if err != nil {
		return err
	}
	*t = v.(TimeOfDay)
	return nil
}
