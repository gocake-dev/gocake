package database

import (
	"database/sql"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/i18n"
)

// The marshal formats of CakePHP's DateTimeType (in PHP's
// createFromFormat syntax), and those of DateTimeTimezoneType, which also
// read a zone after a space-separated time.
var (
	dateTimeMarshalFormats = []string{
		`Y-m-d H:i`,
		`Y-m-d H:i:s`,
		`Y-m-d H:i:s.u`,
		`Y-m-d\TH:i`,
		`Y-m-d\TH:i:s`,
		`Y-m-d\TH:i:sP`,
		`Y-m-d\TH:i:s.u`,
		`Y-m-d\TH:i:s.uP`,
		`!Y-m-d`,
	}
	dateTimeTimezoneMarshalFormats = []string{
		`Y-m-d H:i`,
		`Y-m-d H:i:s`,
		`Y-m-d H:i:sP`,
		`Y-m-d H:i:s.u`,
		`Y-m-d H:i:s.uP`,
		`Y-m-d\TH:i`,
		`Y-m-d\TH:i:s`,
		`Y-m-d\TH:i:sP`,
		`Y-m-d\TH:i:s.u`,
		`Y-m-d\TH:i:s.uP`,
		`!Y-m-d`,
	}
)

// DateTimeType converts date and time columns to and from time.Time:
// CakePHP's DateTimeType ("datetime", "timestamp") and, built by
// NewDateTimeFractionalType and NewDateTimeTimezoneType, its
// DateTimeFractionalType (microseconds) and DateTimeTimezoneType
// (microseconds and the UTC offset).
//
// Three zones take part, as in CakePHP. The default zone (time.Local
// when the type is built; SetDefaultTimezone changes it) is the zone of
// every value ToGo and Marshal return. The database zone, when set, is
// the zone values are written in and read from. The user zone, when set,
// is the zone of request data without a zone of its own.
//
// Configure a type before it converts values; the setters are not safe
// to call while other goroutines use it.
type DateTimeType struct {
	NamedType
	layout           string
	zoned            bool
	marshalFormats   []string
	dbTimezone       *time.Location
	userTimezone     *time.Location
	defaultTimezone  *time.Location
	keepDBTimezone   bool
	useLocaleMarshal bool
	localeMarshalFmt string
}

// NewDateTimeType builds the type of "datetime" and "timestamp" columns,
// written as "2006-01-02 15:04:05".
func NewDateTimeType(name string) *DateTimeType {
	return newDateTimeType(name, "2006-01-02 15:04:05", false, dateTimeMarshalFormats)
}

// NewDateTimeFractionalType builds the type of "datetimefractional" and
// "timestampfractional" columns, written with microseconds.
func NewDateTimeFractionalType(name string) *DateTimeType {
	return newDateTimeType(name, "2006-01-02 15:04:05.000000", false, dateTimeMarshalFormats)
}

// NewDateTimeTimezoneType builds the type of "timestamptimezone"
// columns, written with microseconds and the UTC offset
// ("2006-01-02 15:04:05.000000+02:00").
func NewDateTimeTimezoneType(name string) *DateTimeType {
	return newDateTimeType(name, "2006-01-02 15:04:05.000000-07:00", true, dateTimeTimezoneMarshalFormats)
}

func newDateTimeType(name, layout string, zoned bool, formats []string) *DateTimeType {
	return &DateTimeType{
		NamedType:       NewNamedType(name),
		layout:          layout,
		zoned:           zoned,
		marshalFormats:  formats,
		defaultTimezone: time.Local,
	}
}

// Clone returns a copy of the type, to be configured without changing
// the one TypeFactory shares (BuildType returns the same instance to
// every caller).
func (t *DateTimeType) Clone() *DateTimeType {
	c := *t
	return &c
}

// DatabaseTimezone returns the zone set by SetDatabaseTimezone, nil for
// none.
func (t *DateTimeType) DatabaseTimezone() *time.Location { return t.dbTimezone }

// SetDatabaseTimezone sets the zone values are written in and read from;
// nil writes a time in its own zone and reads text without a zone in the
// default zone.
func (t *DateTimeType) SetDatabaseTimezone(loc *time.Location) *DateTimeType {
	t.dbTimezone = loc
	return t
}

// SetUserTimezone sets the zone of request data that has none of its
// own; nil means the default zone.
func (t *DateTimeType) SetUserTimezone(loc *time.Location) *DateTimeType {
	t.userTimezone = loc
	return t
}

// SetDefaultTimezone sets the zone of the values ToGo and Marshal
// return, which is time.Local when the type is built. It stands in for
// PHP's process-wide default time zone.
func (t *DateTimeType) SetDefaultTimezone(loc *time.Location) *DateTimeType {
	if loc == nil {
		loc = time.Local
	}
	t.defaultTimezone = loc
	return t
}

// SetKeepDatabaseTimezone makes ToGo keep the zone a value was read in
// (the zone in the text, or the database zone) instead of moving it to
// the default zone.
func (t *DateTimeType) SetKeepDatabaseTimezone(keep bool) *DateTimeType {
	t.keepDBTimezone = keep
	return t
}

// UseLocaleParser enables or disables locale-aware string parsing in Marshal
// (CakePHP's useLocaleParser). Omitting enable turns locale parsing on.
func (t *DateTimeType) UseLocaleParser(enable ...bool) *DateTimeType {
	on := true
	if len(enable) > 0 {
		on = enable[0]
	}
	t.useLocaleMarshal = on
	return t
}

// SetLocaleFormat sets the ICU date/time pattern used by Marshal when
// locale-aware parsing is enabled (CakePHP's setLocaleFormat).
func (t *DateTimeType) SetLocaleFormat(format string) *DateTimeType {
	t.localeMarshalFmt = format
	return t
}

// ToDatabase writes a time.Time (or *time.Time) as text, in the database
// zone when one is set. A Date is written as its midnight, with no zone
// conversion. A string is bound as it is; a number is seconds
// since the epoch (a fraction kept to the microsecond), written in UTC
// or the database zone. nil, a nil pointer and an invalid sql.NullTime
// are NULL; anything else is an error (PHP fails calling format() on
// it).
func (t *DateTimeType) ToDatabase(value any, _ Driver) (any, error) {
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
		return d.In(time.UTC).Format(t.layout), nil
	}
	tm, ok := asTime(value)
	if !ok {
		if !isNumberKind(value) {
			return nil, conversionError(value, "a date and time")
		}
		text, _ := phpString(value)
		if rv := reflect.ValueOf(value); rv.Kind() == reflect.Float32 || rv.Kind() == reflect.Float64 {
			text = strconv.FormatFloat(rv.Float(), 'f', -1, rv.Type().Bits())
		}
		u, err := parseUnix(text)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrTypeConversion, err)
		}
		tm = u
	}
	if t.dbTimezone != nil && t.dbTimezone.String() != tm.Location().String() {
		tm = tm.In(t.dbTimezone)
	}
	return tm.Format(t.layout), nil
}

// ToGo reads a database value as a time.Time in the default zone (or,
// after SetKeepDatabaseTimezone, in the zone it was read in). Text is
// read in the database zone unless it names a zone; a number, or numeric
// text, is seconds since the epoch; text starting "0000-00-00" and NULL
// are nil. A time.Time in UTC from the driver of a column without a zone
// is its wall clock in the database zone (or the default zone); one in
// another zone, and any for the time zone type, is the instant it is.
func (t *DateTimeType) ToGo(value any, _ Driver) (any, error) {
	if value == nil {
		return nil, nil
	}
	var tm time.Time
	if v, ok := asTime(value); ok {
		tm = v
		// The drivers return the time of zone-less text or a column
		// without a zone in UTC; any other zone came from an offset in
		// the text (SQLite), which PHP's DateTime keeps too.
		if !t.zoned && v.Location() == time.UTC {
			tm = time.Date(v.Year(), v.Month(), v.Day(), v.Hour(), v.Minute(), v.Second(), v.Nanosecond(), t.readZone())
		}
	} else {
		s, ok := scalarOf(value)
		if !ok {
			return nil, conversionError(value, "a date and time")
		}
		text, ok := phpString(s)
		if !ok {
			return nil, conversionError(value, "a date and time")
		}
		var err error
		switch {
		case phpIsNumeric(s):
			tm, err = parseUnix(strings.Trim(text, phpWhite))
		case strings.HasPrefix(text, "0000-00-00"):
			return nil, nil
		default:
			tm, err = parseDateTimeText(text, t.readZone())
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrTypeConversion, err)
		}
	}
	if !t.keepDBTimezone && tm.Location().String() != t.defaultTimezone.String() {
		tm = tm.In(t.defaultTimezone)
	}
	return tm, nil
}

// readZone is the zone text without one is read in.
func (t *DateTimeType) readZone() *time.Location {
	if t.dbTimezone != nil {
		return t.dbTimezone
	}
	return t.defaultTimezone
}

// ManyToGo converts the fields of a row as ToGo does.
func (t *DateTimeType) ManyToGo(values map[string]any, fields []string, d Driver) error {
	return manyToGo(t, values, fields, d)
}

// Marshal converts request data to a time.Time in the default zone: a
// time.Time; a Date (its midnight in the default zone); an integer, or a string of digits, as seconds since the
// epoch; text in one of the type's formats ("2014-02-14 13:14:15",
// "2014-02-14T13:14:15.123456+02:00", "2014-02-14"), read in the user
// zone unless it names one; or a map of "year", "month", "day", "hour",
// "minute", "second", "microsecond" (time parts default to 0), "meridian"
// ("am"/"pm") and "timezone" (a name or *time.Location). Anything else is
// nil.
func (t *DateTimeType) Marshal(value any) any {
	if tm, ok := asTime(value); ok {
		return tm.In(t.defaultTimezone)
	}
	if d, ok := asDate(value); ok {
		return d.In(t.defaultTimezone)
	}
	if value == nil {
		return nil
	}
	if isIntKind(value) || isDigits(value) {
		text, _ := phpString(value)
		u, err := parseUnix(text)
		if err != nil {
			return nil
		}
		return u.In(t.defaultTimezone)
	}
	if s, ok := value.(string); ok {
		zone := t.userTimezone
		if zone == nil {
			zone = t.defaultTimezone
		}
		if t.useLocaleMarshal {
			tm, err := i18n.ParseLocalizedDateTime(s, t.localeMarshalFmt, "", zone)
			if err != nil {
				return nil
			}
			return tm.In(t.defaultTimezone)
		}
		for _, f := range t.marshalFormats {
			if tm, err := parseDateFormat(f, s, zone); err == nil {
				return tm.In(t.defaultTimezone)
			}
		}
		return nil
	}
	m, ok := stringMap(value)
	if !ok {
		return nil
	}
	return t.marshalParts(m)
}

// marshalParts reads the map form of a date and time, as CakePHP builds
// it from its date and time select inputs.
func (t *DateTimeType) marshalParts(m map[string]any) any {
	part := func(key string, def any) any {
		if v, ok := m[key]; ok {
			return v
		}
		return def
	}
	keys := []string{"year", "month", "day", "hour", "minute", "second", "microsecond"}
	n := map[string]int64{}
	for i, k := range keys {
		var def any
		if i >= 3 {
			def = 0
		}
		v := part(k, def)
		if !phpIsNumeric(v) {
			return nil
		}
		var converted bool
		n[k], converted = phpInt(v)
		if !converted || k == "microsecond" && (n[k] < 0 || n[k] > 999999) {
			return nil
		}
	}
	if mer := part("meridian", nil); mer != nil {
		if n["hour"] == 12 {
			n["hour"] = 0
		}
		if s, _ := phpString(mer); !strings.EqualFold(s, "am") {
			n["hour"] += 12
		}
	}
	zone := t.userTimezone
	switch z := part("timezone", nil).(type) {
	case *time.Location:
		zone = z
	case string:
		loc, err := ParseTimezone(z)
		if err != nil {
			return nil
		}
		zone = loc
	}
	if zone == nil {
		zone = t.defaultTimezone
	}
	text := fmt.Sprintf("%d-%02d-%02d %02d:%02d:%02d.%06d",
		n["year"], n["month"], n["day"], n["hour"], n["minute"], n["second"], n["microsecond"])
	tm, err := parseDateTimeText(text, zone)
	if err != nil {
		return nil
	}
	return tm.In(t.defaultTimezone)
}

// asTime returns a time.Time or a non-nil *time.Time as a time.Time.
// goNull returns nil for Go's forms of NULL that are not nil itself: a
// nil pointer and an invalid sql.NullTime; a valid sql.NullTime is its
// time.Time. Anything else is returned as it is.
func goNull(v any) any {
	if nt, ok := v.(sql.NullTime); ok {
		if !nt.Valid {
			return nil
		}
		return nt.Time
	}
	if rv := reflect.ValueOf(v); rv.Kind() == reflect.Pointer && rv.IsNil() {
		return nil
	}
	return v
}

func asTime(v any) (time.Time, bool) {
	switch tm := v.(type) {
	case time.Time:
		return tm, true
	case *time.Time:
		if tm != nil {
			return *tm, true
		}
	}
	return time.Time{}, false
}

// isNumberKind reports whether v is a Go integer or float (PHP's is_int
// or is_float), named types included.
func isNumberKind(v any) bool {
	switch reflect.ValueOf(v).Kind() {
	case reflect.Float32, reflect.Float64:
		return true
	}
	return isIntKind(v)
}

// isIntKind reports whether v is a Go integer, named types included.
func isIntKind(v any) bool {
	switch reflect.ValueOf(v).Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	}
	return false
}

// isDigits is PHP's is_string($v) && ctype_digit($v).
func isDigits(v any) bool {
	s, ok := v.(string)
	if !ok || s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// stringMap returns a map with string keys (map[string]any,
// map[string]string, ...) as a map[string]any.
func stringMap(v any) (map[string]any, bool) {
	if m, ok := v.(map[string]any); ok {
		return m, true
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Map || rv.Type().Key().Kind() != reflect.String {
		return nil, false
	}
	out := make(map[string]any, rv.Len())
	for it := rv.MapRange(); it.Next(); {
		out[it.Key().String()] = it.Value().Interface()
	}
	return out, true
}
