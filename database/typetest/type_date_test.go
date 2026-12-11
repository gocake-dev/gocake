package typetest

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/i18n"
)

// A date column reads as a Date whatever the driver hands over, and
// MySQL's zero date reads as NULL rather than as a nonsense year-zero
// date.
//
// Ports: Database/Type/DateTypeTest::testToPHP
func TestDateTypeToGo(t *testing.T) {
	typ := database.NewDateType("date")
	d := sqliteDriver(t)
	for _, in := range []any{nil, "0000-00-00", "0000-00-00 00:00:00"} {
		got, err := typ.ToGo(in, d)
		if err != nil || got != nil {
			t.Errorf("ToGo(%#v) = %#v, %v; want nil", in, got, err)
		}
	}
	want := database.Date{Year: 2001, Month: time.January, Day: 4}
	for _, in := range []any{"2001-01-04", []byte("2001-01-04"), "2001-01-04 23:59:59+05:00",
		time.Date(2001, 1, 4, 23, 30, 0, 0, time.FixedZone("x", -8*3600)), want, &want} {
		got, err := typ.ToGo(in, d)
		if err != nil || got != want {
			t.Errorf("ToGo(%#v) = %#v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []any{"derp", "2001-13-01", 1.5, true, []int{1}} {
		if _, err := typ.ToGo(in, d); !errors.Is(err, database.ErrTypeConversion) {
			t.Errorf("ToGo(%#v) error = %v, want ErrTypeConversion", in, err)
		}
	}
}

// Row conversion turns timestamps and date-time text into dates and
// leaves NULL alone, so a result set reads the same whatever the column
// held.
//
// Ports: Database/Type/DateTypeTest::testManyToPHP
func TestDateTypeManyToGo(t *testing.T) {
	values := map[string]any{"a": nil, "b": 978606794, "c": "2001-01-04", "d": "2001-01-04 12:13:14.12345"}
	day := database.NewDate(2001, time.January, 4)
	want := map[string]any{"a": nil, "b": day, "c": day, "d": day}
	if err := database.NewDateType("date").ManyToGo(values, []string{"a", "b", "c", "d"}, sqliteDriver(t)); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(values, want) {
		t.Errorf("ManyToGo = %#v, want %#v", values, want)
	}
}

// Whatever value an application holds for a date (text, a Date or a
// whole time.Time) it is written as the bare date the column stores.
//
// Ports: Database/Type/DateTypeTest::testToDatabase
func TestDateTypeToDatabase(t *testing.T) {
	typ := database.NewDateType("date")
	d := sqliteDriver(t)
	cases := []struct {
		in   any
		want any
	}{
		{"2001-01-04", "2001-01-04"},
		{database.NewDate(2013, time.August, 12), "2013-08-12"},
		{at(t, "2013-08-12 15:16:18"), "2013-08-12"},
		{1392387900, "2014-02-14"},
		{nil, nil},
	}
	for _, c := range cases {
		got, err := typ.ToDatabase(c.in, d)
		if err != nil || got != c.want {
			t.Errorf("ToDatabase(%#v) = %#v, %v; want %#v", c.in, got, err, c.want)
		}
	}
	if _, err := typ.ToDatabase(1.5, d); !errors.Is(err, database.ErrTypeConversion) {
		t.Errorf("ToDatabase(1.5) error = %v, want ErrTypeConversion", err)
	}
}

// Form data for a date arrives as text, a timestamp or the parts of a
// date select; each must become the date the user meant, and anything
// else nil so that validation reports it.
//
// Ports: Database/Type/DateTypeTest::testMarshal
func TestDateTypeMarshal(t *testing.T) {
	typ := database.NewDateType("date")
	feb14 := database.NewDate(2014, time.February, 14)
	cases := []struct {
		in   any
		want any
	}{
		{nil, nil},
		{false, nil},
		{true, nil},
		{"", nil},
		{"derpy", nil},
		{"2013-nope!", nil},
		{"2014-02-14 13:14:15", nil},
		{"1392387900", feb14},
		{1392387900, feb14},
		{"2014-02-14", feb14},
		{feb14, feb14},
		{time.Date(2014, 2, 14, 0, 0, 0, 0, time.UTC), feb14},
		{map[string]any{"year": "", "month": "", "day": ""}, nil},
		{map[string]any{"year": 2014, "month": 2, "day": 14, "hour": 13, "minute": 14, "second": 15}, feb14},
		{map[string]any{"year": 2014, "month": 2, "day": 14, "hour": 1, "minute": 14, "second": 15, "meridian": "am"}, feb14},
		{map[string]any{"year": 2014, "month": 2, "day": 14, "hour": 1, "minute": 14, "second": 15, "meridian": "pm"}, feb14},
		{map[string]any{"year": 2014, "month": 2, "day": 14}, feb14},
		{map[string]any{"year": "2014", "month": "02", "day": "14", "hour": "farts", "minute": "farts"}, feb14},
		{map[string]string{"year": "2014", "month": "02", "day": "14"}, feb14},
		{map[string]any{"year": "farts", "month": "derp"}, nil},
		{map[string]any{"year": "farts", "month": "derp", "day": "farts"}, nil},
		{map[string]any{"year": 2014, "month": 13, "day": 1}, nil},
	}
	for _, c := range cases {
		if got := typ.Marshal(c.in); got != c.want {
			t.Errorf("Marshal(%#v) = %#v, want %#v", c.in, got, c.want)
		}
	}
}

// A date has no zone: the process zone must not shift it to the day
// before or after.
//
// Ports: Database/Type/DateTypeTest::testMarshalWithTimezone
func TestDateTypeMarshalWithTimezone(t *testing.T) {
	vienna := zone(t, "Europe/Vienna")
	day := database.NewDate(2023, time.April, 26)
	typ := database.NewDateType("date")
	if got := typ.Marshal(day); got != day {
		t.Errorf("Marshal(%v) = %#v", day, got)
	}
	if got := typ.Marshal(day.In(vienna)); got != day {
		t.Errorf("Marshal(midnight in Vienna) = %#v, want %v", got, day)
	}
}

// A time column reads as a TimeOfDay, seconds included.
//
// Ports: Database/Type/TimeTypeTest::testToPHP
func TestTimeTypeToGo(t *testing.T) {
	typ := database.NewTimeType("time")
	d := sqliteDriver(t)
	if got, err := typ.ToGo(nil, d); err != nil || got != nil {
		t.Errorf("ToGo(nil) = %#v, %v", got, err)
	}
	cases := []struct {
		in   any
		want database.TimeOfDay
	}{
		{"00:00:00", database.TimeOfDay{}},
		{"00:00:15", database.TimeOfDay{Second: 15}},
		{"16:30:15", database.TimeOfDay{Hour: 16, Minute: 30, Second: 15}},
		{[]byte("16:30:15.25"), database.TimeOfDay{Hour: 16, Minute: 30, Second: 15, Microsecond: 250000}},
		{time.Date(2000, 1, 1, 16, 30, 15, 0, time.UTC), database.TimeOfDay{Hour: 16, Minute: 30, Second: 15}},
	}
	for _, c := range cases {
		got, err := typ.ToGo(c.in, d)
		if err != nil || got != c.want {
			t.Errorf("ToGo(%#v) = %#v, %v; want %v", c.in, got, err, c.want)
		}
	}
	for _, in := range []any{"derp", "25:00:00", 12} {
		if _, err := typ.ToGo(in, d); !errors.Is(err, database.ErrTypeConversion) {
			t.Errorf("ToGo(%#v) error = %v, want ErrTypeConversion", in, err)
		}
	}
}

// Row conversion leaves NULL alone and converts the rest.
//
// Ports: Database/Type/TimeTypeTest::testManyToPHP
func TestTimeTypeManyToGo(t *testing.T) {
	values := map[string]any{"a": nil, "b": "01:30:13"}
	want := map[string]any{"a": nil, "b": database.TimeOfDay{Hour: 1, Minute: 30, Second: 13}}
	if err := database.NewTimeType("time").ManyToGo(values, []string{"a", "b"}, sqliteDriver(t)); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(values, want) {
		t.Errorf("ManyToGo = %#v, want %#v", values, want)
	}
}

// A time column stores only the time of day, so a whole time.Time is
// written without its date.
//
// Ports: Database/Type/TimeTypeTest::testToDatabase
func TestTimeTypeToDatabase(t *testing.T) {
	typ := database.NewTimeType("time")
	d := sqliteDriver(t)
	cases := []struct {
		in   any
		want any
	}{
		{"16:30:15", "16:30:15"},
		{database.TimeOfDay{Hour: 16, Minute: 30, Second: 15, Microsecond: 5}, "16:30:15"},
		{at(t, "2013-08-12 15:16:18"), "15:16:18"},
		{nil, nil},
	}
	for _, c := range cases {
		got, err := typ.ToDatabase(c.in, d)
		if err != nil || got != c.want {
			t.Errorf("ToDatabase(%#v) = %#v, %v; want %#v", c.in, got, err, c.want)
		}
	}
	if _, err := typ.ToDatabase(12, d); !errors.Is(err, database.ErrTypeConversion) {
		t.Errorf("ToDatabase(12) error = %v, want ErrTypeConversion", err)
	}
}

// Form data for a time arrives as text or as the parts of a time select
// with an optional 12-hour meridian; anything that is not a time is nil.
//
// Ports: Database/Type/TimeTypeTest::testMarshal
func TestTimeTypeMarshal(t *testing.T) {
	typ := database.NewTimeType("time")
	hms := func(h, m, s int) database.TimeOfDay { return database.TimeOfDay{Hour: h, Minute: m, Second: s} }
	cases := []struct {
		in   any
		want any
	}{
		{nil, nil},
		{false, nil},
		{true, nil},
		{"", nil},
		{"derpy", nil},
		{"16-nope!", nil},
		{"2014-02-14 13:14:15", nil},
		{"13:10:10", hms(13, 10, 10)},
		{"14:15", hms(14, 15, 0)},
		{hms(13, 10, 10), hms(13, 10, 10)},
		{time.Date(2020, 5, 6, 13, 10, 10, 999, time.UTC), hms(13, 10, 10)},
		{map[string]any{"year": 2014, "month": 2, "day": 14, "hour": 13, "minute": 14, "second": 15}, hms(13, 14, 15)},
		{map[string]any{"year": 2014, "month": 2, "day": 14, "hour": 1, "minute": 14, "second": 15, "meridian": "am"}, hms(1, 14, 15)},
		{map[string]any{"year": 2014, "month": 2, "day": 14, "hour": 1, "minute": 14, "second": 15, "meridian": "pm"}, hms(13, 14, 15)},
		{map[string]any{"hour": 12, "minute": 5, "meridian": "AM"}, hms(0, 5, 0)},
		{map[string]any{"hour": 1, "minute": 14, "second": 15}, hms(1, 14, 15)},
		{map[string]any{"hour": 1, "minute": 14}, hms(1, 14, 0)},
		{map[string]any{"hour": "", "minute": "", "second": ""}, nil},
		{map[string]any{"hour": "", "minute": "", "meridian": ""}, nil},
		{map[string]any{"hour": "nope", "minute": 14, "second": 15}, nil},
		{map[string]any{"year": "2014", "month": "02", "day": "14", "hour": "nope", "minute": "nope"}, nil},
		{map[string]any{"hour": 25, "minute": 0}, nil},
	}
	for _, c := range cases {
		if got := typ.Marshal(c.in); got != c.want {
			t.Errorf("Marshal(%#v) = %#v, want %#v", c.in, got, c.want)
		}
	}
}

// A Date written to a datetime column is its midnight, so that a date
// picked in a form can fill a timestamp; the database zone does not
// shift it. Times are written in the database zone when one is set.
//
// Ports: Database/Type/DateTimeTypeTest::testToDatabase
func TestDateTimeTypeToDatabase(t *testing.T) {
	typ := utcDateTimeType(database.NewDateTimeType, "datetime")
	d := sqliteDriver(t)
	check := func(in any, want string) {
		t.Helper()
		got, err := typ.ToDatabase(in, d)
		if err != nil || got != want {
			t.Errorf("ToDatabase(%#v) = %#v, %v; want %q", in, got, err, want)
		}
	}
	check("2001-01-04 12:13:14", "2001-01-04 12:13:14")
	date := at(t, "2013-08-12 15:16:17")
	check(date, "2013-08-12 15:16:17")
	typ.SetDatabaseTimezone(zone(t, "Asia/Kolkata"))
	check(date, "2013-08-12 20:46:17")
	if date.Location() != time.UTC {
		t.Errorf("the value's zone changed to %v", date.Location())
	}
	typ.SetDatabaseTimezone(nil)
	check(date, "2013-08-12 15:16:17")
	typ.SetDatabaseTimezone(zone(t, "Asia/Kolkata"))
	check(database.NewDate(2024, time.January, 27), "2024-01-27 00:00:00")
	typ.SetDatabaseTimezone(nil)
	check(1401906995, "2014-06-04 18:36:35")
	check(database.NewDate(2024, time.January, 27), "2024-01-27 00:00:00")
}

// A Date marshalled into a date-time field becomes its midnight in the
// application's zone, not in UTC.
//
// Ports: Database/Type/DateTimeTypeTest::testMarshalDateWithTimezone
func TestDateTimeTypeMarshalDateWithTimezone(t *testing.T) {
	vienna := zone(t, "Europe/Vienna")
	typ := database.NewDateTimeType("datetime").SetDefaultTimezone(vienna)
	got, ok := typ.Marshal(database.NewDate(2023, time.April, 26)).(time.Time)
	if !ok {
		t.Fatalf("Marshal(Date) is not a time.Time")
	}
	checkFormat(t, got, "2006-01-02 15:04:05", "2023-04-26 00:00:00")
	if got.Location().String() != "Europe/Vienna" {
		t.Errorf("zone = %v, want Europe/Vienna", got.Location())
	}
}

// Every basic column type name builds a type that reports that name, so
// schema reflection can look a column's type up by its name.
//
// Ports: Database/TypeFactoryTest::testBuildBasicTypes
func TestBuildBasicTypes(t *testing.T) {
	names := []string{"biginteger", "binary", "boolean", "cidr", "date", "datetime", "datetimefractional",
		"decimal", "float", "geography", "geometry", "inet", "integer", "macaddr", "nativeuuid", "point",
		"smallinteger", "string", "text", "time", "tinyinteger", "uuid", "year"}
	for _, name := range names {
		typ := database.BuildType(name)
		if typ.Name() != name || typ.BaseType() != name {
			t.Errorf("BuildType(%q): Name %q, BaseType %q", name, typ.Name(), typ.BaseType())
		}
	}
	if _, ok := database.BuildType("date").(*database.DateType); !ok {
		t.Errorf("date builds %T, want *DateType", database.BuildType("date"))
	}
	if _, ok := database.BuildType("time").(*database.TimeType); !ok {
		t.Errorf("time builds %T, want *TimeType", database.BuildType("time"))
	}
}

// The date and time values round-trip through their text, which is how
// they appear in JSON and in the database.
func TestDateAndTimeOfDayText(t *testing.T) {
	d := database.NewDate(2024, time.February, 30)
	if d.String() != "2024-03-01" {
		t.Errorf("NewDate(2024-02-30) = %v, want 2024-03-01 (rolled over)", d)
	}
	var back database.Date
	if err := back.UnmarshalText([]byte(d.String())); err != nil || back != d {
		t.Errorf("round trip = %v, %v", back, err)
	}
	if (database.Date{}).IsZero() != true || d.IsZero() {
		t.Error("IsZero wrong")
	}
	if d.Compare(database.NewDate(2024, time.March, 2)) != -1 || d.Compare(d) != 0 {
		t.Error("Compare wrong")
	}
	tod := database.TimeOfDay{Hour: 9, Minute: 5, Second: 7, Microsecond: 120}
	var tback database.TimeOfDay
	if err := tback.UnmarshalText([]byte(tod.String())); err != nil || tback != tod {
		t.Errorf("round trip %q = %v, %v", tod.String(), tback, err)
	}
	if got := database.NewTimeOfDay(24, 0, 0, 0); got != (database.TimeOfDay{}) {
		t.Errorf("24:00 = %v, want midnight", got)
	}
	if got, err := database.ParseTimeOfDay(" 7.05 "); err != nil || got != (database.TimeOfDay{Hour: 7, Minute: 5}) {
		t.Errorf("ParseTimeOfDay(\" 7.05 \") = %v, %v", got, err)
	}
	if got := tod.On(d, time.UTC); !got.Equal(time.Date(2024, 3, 1, 9, 5, 7, 120000, time.UTC)) {
		t.Errorf("On = %v", got)
	}
}

// DateType parses localized date strings when UseLocaleParser is enabled.
//
// Ports: Database/Type/DateTypeTest::testMarshalWithLocaleParsing
func TestDateTypeMarshalWithLocaleParsing(t *testing.T) {
	origLocale := i18n.GetLocale()
	t.Cleanup(func() { i18n.SetLocale(origLocale) })
	i18n.SetLocale("en_US")

	typ := database.NewDateType("date").UseLocaleParser()
	if got := typ.Marshal("11/derp/2013"); got != nil {
		t.Errorf("Marshal invalid = %v, want nil", got)
	}
	got, ok := typ.Marshal("10/13/2013").(database.Date)
	if !ok || got.String() != "2013-10-13" {
		t.Errorf("Marshal(10/13/2013) = %v, want 2013-10-13", got)
	}
}

// DateType respects a custom ICU format configured via SetLocaleFormat.
//
// Ports: Database/Type/DateTypeTest::testMarshalWithLocaleParsingWithFormat
func TestDateTypeMarshalWithLocaleParsingWithFormat(t *testing.T) {
	origLocale := i18n.GetLocale()
	t.Cleanup(func() { i18n.SetLocale(origLocale) })
	i18n.SetLocale("en_US")

	typ := database.NewDateType("date").UseLocaleParser().SetLocaleFormat("dd MMM, y")
	if got := typ.Marshal("11/derp/2013"); got != nil {
		t.Errorf("Marshal invalid = %v, want nil", got)
	}
	got, ok := typ.Marshal("13 Oct, 2013").(database.Date)
	if !ok || got.String() != "2013-10-13" {
		t.Errorf("Marshal(13 Oct, 2013) = %v, want 2013-10-13", got)
	}
}

// TimeType parses localized time strings when UseLocaleParser is enabled.
//
// Ports: Database/Type/TimeTypeTest::testMarshalWithLocaleParsing
func TestTimeTypeMarshalWithLocaleParsing(t *testing.T) {
	origLocale := i18n.GetLocale()
	t.Cleanup(func() { i18n.SetLocale(origLocale) })
	i18n.SetLocale("en_US")

	typ := database.NewTimeType("time").UseLocaleParser()
	got, ok := typ.Marshal("11:23pm").(database.TimeOfDay)
	want := database.TimeOfDay{Hour: 23, Minute: 23}
	if !ok || got != want {
		t.Errorf("Marshal(11:23pm) = %v, want %v", got, want)
	}
	if res := typ.Marshal("derp:23"); res != nil {
		t.Errorf("Marshal(derp:23) = %v, want nil", res)
	}
}

// TimeType parses Danish dot-separated times when locale is da_DK.
//
// Ports: Database/Type/TimeTypeTest::testMarshalWithLocaleParsingDanishLocale
func TestTimeTypeMarshalWithLocaleParsingDanishLocale(t *testing.T) {
	origLocale := i18n.GetLocale()
	t.Cleanup(func() { i18n.SetLocale(origLocale) })
	i18n.SetLocale("da_DK")

	typ := database.NewTimeType("time").UseLocaleParser()
	got, ok := typ.Marshal("03.20").(database.TimeOfDay)
	want := database.TimeOfDay{Hour: 3, Minute: 20}
	if !ok || got != want {
		t.Errorf("da_DK Marshal(03.20) = %v, want %v", got, want)
	}
}

// TimeType respects a custom ICU format configured via SetLocaleFormat.
//
// Ports: Database/Type/TimeTypeTest::testMarshalWithLocaleParsingWithFormat
func TestTimeTypeMarshalWithLocaleParsingWithFormat(t *testing.T) {
	origLocale := i18n.GetLocale()
	t.Cleanup(func() { i18n.SetLocale(origLocale) })
	i18n.SetLocale("en_US")

	typ := database.NewTimeType("time").UseLocaleParser().SetLocaleFormat("hh:mm a")
	got, ok := typ.Marshal("01:54 pm").(database.TimeOfDay)
	want := database.TimeOfDay{Hour: 13, Minute: 54}
	if !ok || got != want {
		t.Errorf("Marshal(01:54 pm) = %v, want %v", got, want)
	}
}
