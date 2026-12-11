package database

import (
	"fmt"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/i18n"
)

// DateType converts "date" columns to and from Date: CakePHP's DateType.
// Dates have no zone, so none of DateTimeType's zones apply.
type DateType struct {
	NamedType
	useLocaleMarshal bool
	localeMarshalFmt string
}

// NewDateType builds a DateType named name.
func NewDateType(name string) *DateType {
	return &DateType{NamedType: NewNamedType(name)}
}

// UseLocaleParser enables or disables locale-aware string parsing in Marshal
// (CakePHP's useLocaleParser). Omitting enable turns locale parsing on.
func (t *DateType) UseLocaleParser(enable ...bool) *DateType {
	on := true
	if len(enable) > 0 {
		on = enable[0]
	}
	t.useLocaleMarshal = on
	return t
}

// SetLocaleFormat sets the ICU date pattern used by Marshal when
// locale-aware parsing is enabled (CakePHP's setLocaleFormat).
func (t *DateType) SetLocaleFormat(format string) *DateType {
	t.localeMarshalFmt = format
	return t
}

// ToDatabase writes a Date, or the date of a time.Time's wall clock, as
// "2006-01-02". A string is bound as it is; a Go integer is seconds since
// the epoch, whose date in UTC is written. nil, a nil pointer and an
// invalid sql.NullTime are NULL; anything else is an error.
func (t *DateType) ToDatabase(value any, _ Driver) (any, error) {
	value = goNull(value)
	if value == nil {
		return nil, nil
	}
	if s, ok := value.(string); ok {
		if isDigits(s) {
			if _, err := parseUnix(s); err != nil {
				return nil, fmt.Errorf("%w: %w", ErrTypeConversion, err)
			}
		}
		return s, nil
	}
	if d, ok := asDate(value); ok {
		return d.String(), nil
	}
	if tm, ok := asTime(value); ok {
		return DateOf(tm).String(), nil
	}
	if isIntKind(value) {
		d, err := dateFromUnix(value)
		if err != nil {
			return nil, err
		}
		return d.String(), nil
	}
	return nil, conversionError(value, "a date")
}

// ToGo reads a database value as a Date: text holding a date (a time and
// zone after it are ignored), a Go integer as seconds since the epoch, or
// a time.Time from the driver (its wall clock date). Text starting
// "0000-00-00" and NULL are nil.
func (t *DateType) ToGo(value any, _ Driver) (any, error) {
	if value == nil {
		return nil, nil
	}
	if d, ok := asDate(value); ok {
		return d, nil
	}
	if tm, ok := asTime(value); ok {
		return DateOf(tm), nil
	}
	if isIntKind(value) {
		return dateFromUnix(value)
	}
	s, ok := scalarOf(value)
	text, isText := s.(string)
	if !ok || !isText {
		return nil, conversionError(value, "a date")
	}
	if strings.HasPrefix(text, "0000-00-00") {
		return nil, nil
	}
	tm, err := parseDateTimeText(text, time.UTC)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrTypeConversion, err)
	}
	return DateOf(tm), nil
}

// ManyToGo converts the fields of a row as ToGo does.
func (t *DateType) ManyToGo(values map[string]any, fields []string, d Driver) error {
	return manyToGo(t, values, fields, d)
}

// Marshal converts request data to a Date: a Date; the date of a
// time.Time's wall clock; an integer, or a string of digits, as seconds
// since the epoch (the date in UTC); text "2006-01-02"; or a map with
// numeric "year", "month" and "day" (other keys ignored). Anything else
// is nil.
func (t *DateType) Marshal(value any) any {
	if d, ok := asDate(value); ok {
		return d
	}
	if tm, ok := asTime(value); ok {
		return DateOf(tm)
	}
	if value == nil {
		return nil
	}
	if isIntKind(value) || isDigits(value) {
		d, err := dateFromUnix(value)
		if err != nil {
			return nil
		}
		return d
	}
	if s, ok := value.(string); ok {
		if t.useLocaleMarshal {
			d, err := i18n.ParseLocalizedDate(s, t.localeMarshalFmt, "")
			if err != nil {
				return nil
			}
			return Date{Year: d.Year(), Month: d.Month(), Day: d.Day()}
		}
		tm, err := parseDateFormat("Y-m-d", s, time.UTC)
		if err != nil {
			return nil
		}
		return DateOf(tm)
	}
	m, ok := stringMap(value)
	if !ok {
		return nil
	}
	var n [3]int64
	for i, k := range []string{"year", "month", "day"} {
		v := m[k]
		if v == nil || !phpIsNumeric(v) {
			return nil
		}
		var converted bool
		n[i], converted = phpInt(v)
		if !converted || k == "microsecond" && (n[i] < 0 || n[i] > 999999) {
			return nil
		}
	}
	tm, err := parseDateTimeText(fmt.Sprintf("%d-%02d-%02d", n[0], n[1], n[2]), time.UTC)
	if err != nil {
		return nil
	}
	return DateOf(tm)
}

// dateFromUnix is the date in UTC of an integer number of seconds since
// the epoch (a Go integer or a string of digits).
func dateFromUnix(value any) (Date, error) {
	text, _ := phpString(value)
	tm, err := parseUnix(text)
	if err != nil {
		return Date{}, fmt.Errorf("%w: %w", ErrTypeConversion, err)
	}
	return DateOf(tm), nil
}

// asDate returns a Date or a non-nil *Date as a Date.
func asDate(v any) (Date, bool) {
	switch d := v.(type) {
	case Date:
		return d, true
	case *Date:
		if d != nil {
			return *d, true
		}
	}
	return Date{}, false
}

// TimeType converts "time" columns to and from TimeOfDay: CakePHP's
// TimeType.
type TimeType struct {
	NamedType
	useLocaleMarshal bool
	localeMarshalFmt string
}

// NewTimeType builds a TimeType named name.
func NewTimeType(name string) *TimeType {
	return &TimeType{NamedType: NewNamedType(name)}
}

// UseLocaleParser enables or disables locale-aware string parsing in Marshal
// (CakePHP's useLocaleParser). Omitting enable turns locale parsing on.
func (t *TimeType) UseLocaleParser(enable ...bool) *TimeType {
	on := true
	if len(enable) > 0 {
		on = enable[0]
	}
	t.useLocaleMarshal = on
	return t
}

// SetLocaleFormat sets the ICU time pattern used by Marshal when
// locale-aware parsing is enabled (CakePHP's setLocaleFormat).
func (t *TimeType) SetLocaleFormat(format string) *TimeType {
	t.localeMarshalFmt = format
	return t
}

// ToDatabase writes a TimeOfDay, or the time of a time.Time's wall
// clock, as "15:04:05" (without its fraction, as CakePHP writes it). A
// string is bound as it is; nil, a nil pointer and an invalid
// sql.NullTime are NULL; anything else is an error.
func (t *TimeType) ToDatabase(value any, _ Driver) (any, error) {
	value = goNull(value)
	if value == nil {
		return nil, nil
	}
	if s, ok := value.(string); ok {
		return s, nil
	}
	if tod, ok := asTimeOfDay(value); ok {
		return fmt.Sprintf("%02d:%02d:%02d", tod.Hour, tod.Minute, tod.Second), nil
	}
	if tm, ok := asTime(value); ok {
		return tm.Format(time.TimeOnly), nil
	}
	return nil, conversionError(value, "a time of day")
}

// ToGo reads a database value as a TimeOfDay: text as ParseTimeOfDay
// reads it, or a time.Time from the driver (its wall clock time). NULL is
// nil; anything else is an error.
func (t *TimeType) ToGo(value any, _ Driver) (any, error) {
	if value == nil {
		return nil, nil
	}
	if tod, ok := asTimeOfDay(value); ok {
		return tod, nil
	}
	if tm, ok := asTime(value); ok {
		return TimeOfDayOf(tm), nil
	}
	s, ok := scalarOf(value)
	text, isText := s.(string)
	if !ok || !isText {
		return nil, conversionError(value, "a time of day")
	}
	tod, err := ParseTimeOfDay(text)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrTypeConversion, err)
	}
	return tod, nil
}

// ManyToGo converts the fields of a row as ToGo does.
func (t *TimeType) ManyToGo(values map[string]any, fields []string, d Driver) error {
	return manyToGo(t, values, fields, d)
}

// Marshal converts request data to a TimeOfDay: a TimeOfDay; the time
// of a time.Time's wall clock, to the second; text as ParseTimeOfDay
// reads it ("13:10", "13:10:10"); or a map with numeric "hour" and
// "minute", optional "second" and "microsecond", and "meridian" ("am" or
// "pm") for a 12-hour clock. Anything else is nil.
func (t *TimeType) Marshal(value any) any {
	if tod, ok := asTimeOfDay(value); ok {
		return tod
	}
	if tm, ok := asTime(value); ok {
		return TimeOfDay{Hour: tm.Hour(), Minute: tm.Minute(), Second: tm.Second()}
	}
	if s, ok := value.(string); ok {
		if t.useLocaleMarshal {
			tm, err := i18n.ParseLocalizedTime(s, t.localeMarshalFmt, "")
			if err != nil {
				return nil
			}
			return TimeOfDay{Hour: tm.Hour(), Minute: tm.Minute(), Second: tm.Second(), Microsecond: tm.Microsecond()}
		}
		tod, err := ParseTimeOfDay(s)
		if err != nil {
			return nil
		}
		return tod
	}
	m, ok := stringMap(value)
	if !ok {
		return nil
	}
	defaults := map[string]any{"second": 0, "microsecond": 0}
	keys := []string{"hour", "minute", "second", "microsecond"}
	var n [4]int64
	for i, k := range keys {
		v, set := m[k]
		if !set {
			v = defaults[k]
		}
		if !phpIsNumeric(v) {
			return nil
		}
		var converted bool
		n[i], converted = phpInt(v)
		if !converted || k == "microsecond" && (n[i] < 0 || n[i] > 999999) {
			return nil
		}
	}
	if mer := m["meridian"]; mer != nil {
		if n[0] == 12 {
			n[0] = 0
		}
		if s, _ := phpString(mer); strings.ToLower(s) != "am" {
			n[0] += 12
		}
	}
	tod, err := ParseTimeOfDay(fmt.Sprintf("%02d:%02d:%02d.%06d", n[0], n[1], n[2], n[3]))
	if err != nil {
		return nil
	}
	return tod
}

// asTimeOfDay returns a TimeOfDay or a non-nil *TimeOfDay as a
// TimeOfDay.
func asTimeOfDay(v any) (TimeOfDay, bool) {
	switch tod := v.(type) {
	case TimeOfDay:
		return tod, true
	case *TimeOfDay:
		if tod != nil {
			return *tod, true
		}
	}
	return TimeOfDay{}, false
}

// manyToGo converts the non-nil fields of a row in place with typ.ToGo.
func manyToGo(typ Type, values map[string]any, fields []string, d Driver) error {
	for _, f := range fields {
		v, ok := values[f]
		if !ok || v == nil {
			continue
		}
		out, err := typ.ToGo(v, d)
		if err != nil {
			return err
		}
		values[f] = out
	}
	return nil
}
