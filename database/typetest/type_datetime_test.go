package typetest

import (
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/i18n"
)

// utcDateTimeType builds a type whose default zone is UTC, the default
// time zone CakePHP's test suite runs in.
func utcDateTimeType(build func(string) *database.DateTimeType, name string) *database.DateTimeType {
	return build(name).SetDefaultTimezone(time.UTC)
}

// at reads "2006-01-02 15:04:05[.000000][-07:00]" text for the expected
// values of the tests; text without an offset is UTC.
func at(t *testing.T, s string) time.Time {
	t.Helper()
	for _, layout := range []string{"2006-01-02 15:04:05.999999-07:00", "2006-01-02 15:04:05.999999"} {
		if tm, err := time.Parse(layout, s); err == nil {
			return tm
		}
	}
	t.Fatalf("bad test time %q", s)
	return time.Time{}
}

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := database.ParseTimezone(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// toGoTime runs ToGo and returns the time.Time it must produce.
func toGoTime(t *testing.T, typ database.Type, in any) time.Time {
	t.Helper()
	got, err := typ.ToGo(in, sqliteDriver(t))
	if err != nil {
		t.Fatalf("ToGo(%#v): %v", in, err)
	}
	tm, ok := got.(time.Time)
	if !ok {
		t.Fatalf("ToGo(%#v) = %#v, want a time.Time", in, got)
	}
	return tm
}

func checkFormat(t *testing.T, tm time.Time, layout, want string) {
	t.Helper()
	if got := tm.Format(layout); got != want {
		t.Errorf("%v formatted %q = %q, want %q", tm, layout, got, want)
	}
}

// Zero dates are how MySQL spells "no date"; they must read as NULL, not
// as a year-zero time, or every empty column would show a nonsense date.
//
// Ports: Database/Type/DateTimeTypeTest::testToPHPEmpty, Database/Type/DateTimeFractionalTypeTest::testToPHPEmpty, Database/Type/DateTimeTimezoneTypeTest::testToPHPEmpty
func TestDateTimeTypeToGoEmpty(t *testing.T) {
	d := sqliteDriver(t)
	for _, c := range []struct {
		typ *database.DateTimeType
		in  []any
	}{
		{database.NewDateTimeType("datetime"), []any{nil, "0000-00-00 00:00:00"}},
		{database.NewDateTimeFractionalType("datetimefractional"), []any{nil, "0000-00-00 00:00:00", "0000-00-00 00:00:00.000000"}},
		{database.NewDateTimeTimezoneType("timestamptimezone"), []any{nil, "0000-00-00 00:00:00", "0000-00-00 00:00:00.000000", "0000-00-00 00:00:00.000000+000"}},
	} {
		for _, in := range c.in {
			if got, err := c.typ.ToGo(in, d); got != nil || err != nil {
				t.Errorf("%s ToGo(%#v) = %#v, %v; want nil", c.typ.Name(), in, got, err)
			}
		}
	}
}

// Text from the database is read in the database zone and handed to the
// application in the default zone, so a server keeping local times
// (Asia/Kolkata) still yields the right instant.
//
// Ports: Database/Type/DateTimeTypeTest::testToPHPString, Database/Type/DateTimeTypeTest::testToPHPIncludingMilliseconds
func TestDateTimeTypeToGoString(t *testing.T) {
	typ := utcDateTimeType(database.NewDateTimeType, "datetime")
	checkFormat(t, toGoTime(t, typ, "2001-01-04 12:13:14"), "2006 01 02 15 04 05", "2001 01 04 12 13 14")
	typ.SetDatabaseTimezone(zone(t, "Asia/Kolkata"))
	checkFormat(t, toGoTime(t, typ, "2001-01-04 12:00:00"), "2006 01 02 15 04 05", "2001 01 04 06 30 00")
	typ.SetDatabaseTimezone(nil)
	// PostgreSQL returns microseconds in timestamp columns.
	checkFormat(t, toGoTime(t, typ, "2014-03-24 20:44:36.315113"), "2006-01-02 15:04:05.000000", "2014-03-24 20:44:36.315113")
}

// Fractional seconds survive the read to the microsecond (digits past it
// are dropped, not rounded), and numeric text is an epoch timestamp.
//
// Ports: Database/Type/DateTimeFractionalTypeTest::testToPHPString
func TestDateTimeFractionalTypeToGoString(t *testing.T) {
	typ := utcDateTimeType(database.NewDateTimeFractionalType, "datetimefractional")
	const layout = "2006 01 02 15 04 05 .000000"
	checkFormat(t, toGoTime(t, typ, "2001-01-04 12:13:14.123456"), layout, "2001 01 04 12 13 14 .123456")
	checkFormat(t, toGoTime(t, typ, "2001-01-04 12:13:14.1234567"), layout, "2001 01 04 12 13 14 .123456")
	checkFormat(t, toGoTime(t, typ, "1401906995.123456"), layout, "2014 06 04 18 36 35 .123456")
	typ.SetDatabaseTimezone(zone(t, "Asia/Kolkata"))
	checkFormat(t, toGoTime(t, typ, "2001-01-04 12:00:00.123456"), layout, "2001 01 04 06 30 00 .123456")
}

// A zone in the text wins over the database zone, and the value is moved
// to the default zone.
//
// Ports: Database/Type/DateTimeTimezoneTypeTest::testToPHPString
func TestDateTimeTimezoneTypeToGoString(t *testing.T) {
	typ := utcDateTimeType(database.NewDateTimeTimezoneType, "timestamptimezone")
	const layout = "2006 01 02 15 04 05 .000000 -07:00"
	checkFormat(t, toGoTime(t, typ, "2001-01-04 12:13:14.123456+02:00"), layout, "2001 01 04 10 13 14 .123456 +00:00")
	checkFormat(t, toGoTime(t, typ, "2001-01-04 12:13:14.1234567+02:00"), layout, "2001 01 04 10 13 14 .123456 +00:00")
	typ.SetDatabaseTimezone(zone(t, "Asia/Kolkata"))
	checkFormat(t, toGoTime(t, typ, "2001-01-04 12:00:00.123456"), layout, "2001 01 04 06 30 00 .123456 +00:00")
}

// SetKeepDatabaseTimezone lets an application see the offset a value was
// stored with instead of the default zone.
//
// Ports: Database/Type/DateTimeTimezoneTypeTest::testToPHPStringKeepDatabaseTimezone
func TestDateTimeTimezoneTypeKeepDatabaseTimezone(t *testing.T) {
	typ := utcDateTimeType(database.NewDateTimeTimezoneType, "timestamptimezone").SetKeepDatabaseTimezone(true)
	checkFormat(t, toGoTime(t, typ, "2001-01-04 12:13:14.123456+02:00"), "2006 01 02 15 04 05 .000000 -07:00", "2001 01 04 12 13 14 .123456 +02:00")
}

func checkManyToGo(t *testing.T, typ *database.DateTimeType, values map[string]any, want map[string]time.Time) {
	t.Helper()
	fields := make([]string, 0, len(values))
	for f := range values {
		fields = append(fields, f)
	}
	if err := typ.ManyToGo(values, fields, sqliteDriver(t)); err != nil {
		t.Fatal(err)
	}
	for f, v := range values {
		w, ok := want[f]
		if !ok {
			if v != nil {
				t.Errorf("%s: %#v, want nil", f, v)
			}
			continue
		}
		if tm, ok := v.(time.Time); !ok || !tm.Equal(w) || tm.Location() != time.UTC {
			t.Errorf("%s: %#v, want %v", f, v, w)
		}
	}
}

// A whole row converts at once, NULLs left alone, epoch integers and text
// alike, the database zone applied to each.
//
// Ports: Database/Type/DateTimeTypeTest::testManyToPHP, Database/Type/DateTimeFractionalTypeTest::testManyToPHP, Database/Type/DateTimeTimezoneTypeTest::testManyToPHP
func TestDateTimeTypeManyToGo(t *testing.T) {
	typ := utcDateTimeType(database.NewDateTimeType, "datetime")
	checkManyToGo(t, typ, map[string]any{"a": nil, "b": int64(978610394), "c": "2001-01-04 12:13:14"},
		map[string]time.Time{"b": at(t, "2001-01-04 12:13:14"), "c": at(t, "2001-01-04 12:13:14")})
	typ.SetDatabaseTimezone(zone(t, "Asia/Kolkata"))
	checkManyToGo(t, typ, map[string]any{"a": nil, "b": "2001-01-04 12:13:14"},
		map[string]time.Time{"b": at(t, "2001-01-04 06:43:14")})

	for _, typ := range []*database.DateTimeType{
		utcDateTimeType(database.NewDateTimeFractionalType, "datetimefractional"),
		utcDateTimeType(database.NewDateTimeTimezoneType, "timestamptimezone"),
	} {
		values := map[string]any{
			"a": nil, "b": "2001-01-04 12:13:14", "c": "2001-01-04 12:13:14.123",
			"d": "2001-01-04 12:13:14.123456", "e": "2001-01-04 12:13:14.1234567",
		}
		want := map[string]time.Time{
			"b": at(t, "2001-01-04 12:13:14"), "c": at(t, "2001-01-04 12:13:14.123"),
			"d": at(t, "2001-01-04 12:13:14.123456"), "e": at(t, "2001-01-04 12:13:14.123456"),
		}
		if typ.Name() == "timestamptimezone" {
			values["f"] = "2001-01-04 12:13:14.123456+02:00"
			want["f"] = at(t, "2001-01-04 10:13:14.123456")
		}
		checkManyToGo(t, typ, values, want)
		typ.SetDatabaseTimezone(zone(t, "Asia/Kolkata"))
		checkManyToGo(t, typ, map[string]any{
			"a": nil, "b": "2001-01-04 12:13:14", "c": "2001-01-04 12:13:14.123", "d": "2001-01-04 12:13:14.123456",
		}, map[string]time.Time{
			"b": at(t, "2001-01-04 06:43:14"), "c": at(t, "2001-01-04 06:43:14.123"), "d": at(t, "2001-01-04 06:43:14.123456"),
		})
	}
}

// writes checks ToDatabase over (value, text) pairs.
func writes(t *testing.T, typ *database.DateTimeType, cases ...any) {
	t.Helper()
	d := sqliteDriver(t)
	for i := 0; i < len(cases); i += 2 {
		got, err := typ.ToDatabase(cases[i], d)
		if err != nil || got != cases[i+1] {
			t.Errorf("%s ToDatabase(%#v) = %#v, %v; want %#v", typ.Name(), cases[i], got, err, cases[i+1])
		}
	}
}

// Values are written in the database zone without changing the caller's
// time, text passes as it is, and epoch numbers are written in UTC.
//
// Ports: Database/Type/DateTimeFractionalTypeTest::testToDatabase, Database/Type/DateTimeTimezoneTypeTest::testToDatabase
func TestDateTimeTypeToDatabaseMicroseconds(t *testing.T) {
	kolkata := zone(t, "Asia/Kolkata")
	date := at(t, "2013-08-12 15:16:17.123456")

	typ := utcDateTimeType(database.NewDateTimeFractionalType, "datetimefractional")
	writes(t, typ,
		"2001-01-04 12:13:14.123456", "2001-01-04 12:13:14.123456",
		at(t, "2013-08-12 15:16:17.1234567"), "2013-08-12 15:16:17.123456",
		date, "2013-08-12 15:16:17.123456")
	typ.SetDatabaseTimezone(kolkata)
	writes(t, typ, date, "2013-08-12 20:46:17.123456", &date, "2013-08-12 20:46:17.123456")
	if date.Location() != time.UTC {
		t.Error("ToDatabase changed the zone of the caller's time")
	}
	typ.SetDatabaseTimezone(nil)
	writes(t, typ, date, "2013-08-12 15:16:17.123456", 1401906995.123, "2014-06-04 18:36:35.123000")

	typ = utcDateTimeType(database.NewDateTimeTimezoneType, "timestamptimezone")
	writes(t, typ,
		"2001-01-04 12:13:14.123456", "2001-01-04 12:13:14.123456",
		at(t, "2013-08-12 15:16:17.1234567"), "2013-08-12 15:16:17.123456+00:00",
		date, "2013-08-12 15:16:17.123456+00:00",
		at(t, "2013-08-12 15:16:17.123456+02:00"), "2013-08-12 15:16:17.123456+02:00")
	typ.SetDatabaseTimezone(kolkata)
	writes(t, typ, date, "2013-08-12 20:46:17.123456+05:30")
	typ.SetDatabaseTimezone(nil)
	writes(t, typ, date, "2013-08-12 15:16:17.123456+00:00")
}

// A time without a fraction is still written with six zeros, which is
// what fractional columns compare against.
//
// Ports: Database/Type/DateTimeFractionalTypeTest::testToDatabaseNoMicroseconds, Database/Type/DateTimeTimezoneTypeTest::testToDatabaseNoMicroseconds
func TestDateTimeTypeToDatabaseNoMicroseconds(t *testing.T) {
	kolkata := zone(t, "Asia/Kolkata")
	date := at(t, "2013-08-12 15:16:17")

	typ := utcDateTimeType(database.NewDateTimeFractionalType, "datetimefractional")
	writes(t, typ, date, "2013-08-12 15:16:17.000000")
	typ.SetDatabaseTimezone(kolkata)
	writes(t, typ, date, "2013-08-12 20:46:17.000000")
	typ.SetDatabaseTimezone(nil)
	writes(t, typ, date, "2013-08-12 15:16:17.000000", 1401906995, "2014-06-04 18:36:35.000000")

	typ = utcDateTimeType(database.NewDateTimeTimezoneType, "timestamptimezone")
	writes(t, typ, date, "2013-08-12 15:16:17.000000+00:00",
		at(t, "2013-08-12 15:16:17+02:00"), "2013-08-12 15:16:17.000000+02:00")
	typ.SetDatabaseTimezone(kolkata)
	writes(t, typ, date, "2013-08-12 20:46:17.000000+05:30")
	typ.SetDatabaseTimezone(nil)
	writes(t, typ, date, "2013-08-12 15:16:17.000000+00:00", int64(1401906995), "2014-06-04 18:36:35.000000+00:00")
}

type marshalCase struct {
	in   any
	want string // "" for nil, else text for at()
}

func checkTimeMarshal(t *testing.T, typ *database.DateTimeType, cases []marshalCase) {
	t.Helper()
	for _, c := range cases {
		got := typ.Marshal(c.in)
		if c.want == "" {
			if got != nil {
				t.Errorf("%s Marshal(%#v) = %#v, want nil", typ.Name(), c.in, got)
			}
			continue
		}
		want := at(t, c.want)
		if tm, ok := got.(time.Time); !ok || !tm.Equal(want) || tm.Location() != time.UTC {
			t.Errorf("%s Marshal(%#v) = %#v, want %v in UTC", typ.Name(), c.in, got, want)
		}
	}
}

// Request data that is not a date (booleans, junk text, half-filled
// selects) marshals to nil so validation can report it; every format a
// form or an API client sends becomes the instant it names.
//
// Ports: Database/Type/DateTimeTypeTest::testMarshal
func TestDateTimeTypeMarshal(t *testing.T) {
	typ := utcDateTimeType(database.NewDateTimeType, "datetime")
	checkTimeMarshal(t, typ, append(invalidTimeInputs(),
		marshalCase{"1392387900", "2014-02-14 14:25:00"},
		marshalCase{1392387900, "2014-02-14 14:25:00"},
		marshalCase{"2014-02-14", "2014-02-14 00:00:00"},
		marshalCase{"2014-02-14 12:02", "2014-02-14 12:02:00"},
		marshalCase{"2014-02-14 00:00:00", "2014-02-14 00:00:00"},
		marshalCase{"2014-02-14 13:14:15", "2014-02-14 13:14:15"},
		marshalCase{"2014-02-14T13:14", "2014-02-14 13:14:00"},
		marshalCase{"2014-02-14T13:14:15", "2014-02-14 13:14:15"},
		marshalCase{"2017-04-05T17:18:00+00:00", "2017-04-05 17:18:00"},
		marshalCase{"2024-03-02 15:46:00.000000", "2024-03-02 15:46:00"},
		marshalCase{at(t, "2017-04-05 17:18:00"), "2017-04-05 17:18:00"},
		marshalCase{map[string]any{"year": "", "month": "", "day": "", "hour": "", "minute": "", "second": ""}, ""},
		marshalCase{map[string]any{"year": 2014, "month": 2, "day": 14, "hour": 13, "minute": 14, "second": 15}, "2014-02-14 13:14:15"},
		marshalCase{map[string]any{"year": 2014, "month": 2, "day": 14, "hour": 1, "minute": 14, "second": 15, "meridian": "am"}, "2014-02-14 01:14:15"},
		marshalCase{map[string]any{"year": 2014, "month": 2, "day": 14, "hour": 12, "minute": 4, "second": 15, "meridian": "pm"}, "2014-02-14 12:04:15"},
		marshalCase{map[string]any{"year": 2014, "month": 2, "day": 14, "hour": 1, "minute": 14, "second": 15, "meridian": "pm"}, "2014-02-14 13:14:15"},
		marshalCase{map[string]any{"year": 2014, "month": 2, "day": 14}, "2014-02-14 00:00:00"},
		marshalCase{map[string]any{"year": 2014, "month": 2, "day": 14, "hour": 12, "minute": 30, "timezone": "Europe/Paris"}, "2014-02-14 11:30:00"},
		marshalCase{map[string]string{"year": "2014", "month": "02", "day": "14", "hour": "09"}, "2014-02-14 09:00:00"},
		marshalCase{map[string]any{"year": "farts", "month": "derp"}, ""},
		marshalCase{map[string]any{"year": "farts", "month": "derp", "day": "farts"}, ""},
		marshalCase{map[string]any{"year": "2014", "month": "02", "day": "14", "hour": "farts", "minute": "farts"}, ""},
	))
}

func invalidTimeInputs() []marshalCase {
	return []marshalCase{{nil, ""}, {false, ""}, {true, ""}, {"", ""}, {"derpy", ""}, {"2013-nope!", ""}, {[]int{1}, ""}}
}

// The fractional and time zone types read microseconds and offsets from
// request data, and refuse a seventh fraction digit rather than guess.
//
// Ports: Database/Type/DateTimeFractionalTypeTest::testMarshal, Database/Type/DateTimeTimezoneTypeTest::testMarshal
func TestDateTimeFractionalTypeMarshal(t *testing.T) {
	common := []marshalCase{
		{"2014-02-14T13:14:15.1234567", ""},
		{"2017-04-05T17:18:00.1234567+00:00", ""},
		{"2014-02-14 00:00:00", "2014-02-14 00:00:00"},
		{"2014-02-14 13:14:15", "2014-02-14 13:14:15"},
		{"2014-02-14 12:02:12", "2014-02-14 12:02:12"},
		{"2014-02-14 00:00:00.123456", "2014-02-14 00:00:00.123456"},
		{"2014-02-14 13:14:15.123456", "2014-02-14 13:14:15.123456"},
		{"2014-02-14T13:14", "2014-02-14 13:14:00"},
		{"2014-02-14T13:14:12", "2014-02-14 13:14:12"},
		{"2014-02-14T13:14:15.123456", "2014-02-14 13:14:15.123456"},
		{map[string]any{"year": "", "month": "", "day": "", "hour": "", "minute": "", "second": "", "microsecond": ""}, ""},
		{map[string]any{"year": 2014, "month": 2, "day": 14, "hour": 13, "minute": 14, "second": 15, "microsecond": 123456}, "2014-02-14 13:14:15.123456"},
		{map[string]any{"year": 2014, "month": 2, "day": 14, "hour": 1, "minute": 14, "second": 15, "microsecond": 123456, "meridian": "am"}, "2014-02-14 01:14:15.123456"},
		{map[string]any{"year": 2014, "month": 2, "day": 14, "hour": 12, "minute": 4, "second": 15, "microsecond": 123456, "meridian": "pm"}, "2014-02-14 12:04:15.123456"},
		{map[string]any{"year": 2014, "month": 2, "day": 14, "hour": 1, "minute": 14, "second": 15, "microsecond": 123456, "meridian": "pm"}, "2014-02-14 13:14:15.123456"},
		{map[string]any{"year": 2014, "month": 2, "day": 14, "hour": 12, "minute": 30, "microsecond": 123456, "timezone": "Europe/Paris"}, "2014-02-14 11:30:00.123456"},
	}
	fractional := append(invalidTimeInputs(), common...)
	fractional = append(fractional, marshalCase{"2017-04-05T17:18:00.123456+00:00", "2017-04-05 17:18:00.123456"})
	checkTimeMarshal(t, utcDateTimeType(database.NewDateTimeFractionalType, "datetimefractional"), fractional)

	zoned := append(invalidTimeInputs(), common...)
	zoned = append(zoned,
		marshalCase{"2017-04-05T17:18:00.123456+02:00", "2017-04-05 15:18:00.123456"},
		marshalCase{"2017-04-05T17:18:00.123456+0200", "2017-04-05 15:18:00.123456"},
		marshalCase{"2017-04-05T17:18:00.123456 Europe/Paris", "2017-04-05 15:18:00.123456"},
		marshalCase{"2017-04-05 17:18:00+02:00", "2017-04-05 15:18:00"},
	)
	checkTimeMarshal(t, utcDateTimeType(database.NewDateTimeTimezoneType, "timestamptimezone"), zoned)
}

// Without microseconds the same types still accept epoch timestamps and
// whole-second text.
//
// Ports: Database/Type/DateTimeFractionalTypeTest::testMarshalWithoutMicroseconds, Database/Type/DateTimeTimezoneTypeTest::testMarshalWithoutMicroseconds
func TestDateTimeFractionalTypeMarshalWithoutMicroseconds(t *testing.T) {
	cases := append(invalidTimeInputs(),
		marshalCase{"1392387900", "2014-02-14 14:25:00"},
		marshalCase{1392387900, "2014-02-14 14:25:00"},
		marshalCase{"2014-02-14 00:00:00", "2014-02-14 00:00:00"},
		marshalCase{"2014-02-14 13:14:15", "2014-02-14 13:14:15"},
		marshalCase{"2014-02-14T13:14:15", "2014-02-14 13:14:15"},
	)
	checkTimeMarshal(t, utcDateTimeType(database.NewDateTimeFractionalType, "datetimefractional"),
		append(cases, marshalCase{"2017-04-05T17:18:00+00:00", "2017-04-05 17:18:00"}))
	checkTimeMarshal(t, utcDateTimeType(database.NewDateTimeTimezoneType, "timestamptimezone"),
		append(cases, marshalCase{"2014-02-14", "2014-02-14 00:00:00"}, marshalCase{"2017-04-05T17:18:00+02:00", "2017-04-05 15:18:00"}))
}

// A time.Time keeps its instant and moves to the default zone, whatever
// zone it came in; the caller's value is not changed.
//
// Ports: Database/Type/DateTimeTypeTest::testMarshalWithTimezone, Database/Type/DateTimeTypeTest::testMarshalDateTimeInstance
func TestDateTimeTypeMarshalTime(t *testing.T) {
	typ := utcDateTimeType(database.NewDateTimeType, "datetime")
	now := time.Now().In(zone(t, "Europe/Vienna"))
	if got, ok := typ.Marshal(now).(time.Time); !ok || !got.Equal(now) {
		t.Errorf("Marshal(now) = %v, want %v", got, now)
	}

	paris := time.Date(2020, 5, 1, 23, 28, 0, 0, zone(t, "Europe/Paris"))
	got, ok := typ.Marshal(paris).(time.Time)
	if !ok || got.Location().String() != "UTC" {
		t.Fatalf("Marshal(paris) = %#v, want a time in UTC", got)
	}
	if s := got.Add(2 * time.Hour).Format(time.DateTime); s != "2020-05-01 23:28:00" {
		t.Errorf("Marshal(paris) + 2h = %s", s)
	}
	if paris.Location().String() != "Europe/Paris" {
		t.Error("Marshal changed the zone of the caller's time")
	}
}

// Request data without a zone is read in the user's zone, so a form
// filled in at +02:00 stores the instant the user meant.
//
// Ports: Database/Type/DateTimeTypeTest::testMarshalWithUserTimezone
func TestDateTimeTypeMarshalWithUserTimezone(t *testing.T) {
	typ := utcDateTimeType(database.NewDateTimeType, "datetime").SetUserTimezone(zone(t, "+0200"))
	checkTimeMarshal(t, typ, []marshalCase{
		{"2020-05-01 23:28:00", "2020-05-01 21:28:00"},
		{map[string]any{"year": 2020, "month": 5, "day": 1, "hour": 23, "minute": 28, "second": 0}, "2020-05-01 21:28:00"},
	})
}

// The date and time types are mapped under CakePHP's names, the
// timestamp* names included.
func TestDateTimeTypesMapped(t *testing.T) {
	for name, layout := range map[string]string{
		"datetime": "2006-01-02 15:04:05", "timestamp": "2006-01-02 15:04:05",
		"datetimefractional": "2006-01-02 15:04:05.000000", "timestampfractional": "2006-01-02 15:04:05.000000",
		"timestamptimezone": "2006-01-02 15:04:05.000000-07:00",
	} {
		typ, ok := database.BuildType(name).(*database.DateTimeType)
		if !ok {
			t.Fatalf("BuildType(%q) is %T", name, database.BuildType(name))
		}
		tm := time.Date(2001, 2, 3, 4, 5, 6, 7000, time.UTC)
		if got, _ := typ.ToDatabase(tm, sqliteDriver(t)); got != tm.Format(layout) {
			t.Errorf("%s writes %v, want %s", name, got, tm.Format(layout))
		}
	}
}

// Text the database cannot have written is an error, not a zero time.
func TestDateTimeTypeToGoInvalid(t *testing.T) {
	typ := database.NewDateTimeType("datetime")
	for _, in := range []any{"derpy", "2001-13-01 00:00:00", "2001-01-01 25:00:00", "2001-01-01 10:00:00 Nowhere/Land", []int{1}} {
		if got, err := typ.ToGo(in, sqliteDriver(t)); err == nil {
			t.Errorf("ToGo(%#v) = %v, want an error", in, got)
		}
	}
}

// A UTC time.Time from a driver of a column without a zone is a wall
// clock in the database zone; one with another offset (SQLite parses an
// offset in the text) and any for the time zone type is the instant it is.
func TestDateTimeTypeToGoDriverTime(t *testing.T) {
	kolkata := zone(t, "Asia/Kolkata")
	wall := time.Date(2001, 1, 4, 12, 0, 0, 0, time.UTC)
	typ := utcDateTimeType(database.NewDateTimeType, "datetime").SetDatabaseTimezone(kolkata)
	if got := toGoTime(t, typ, wall); !got.Equal(at(t, "2001-01-04 06:30:00")) {
		t.Errorf("datetime ToGo(%v) = %v", wall, got)
	}
	offset := time.Date(2001, 1, 4, 12, 0, 0, 0, time.FixedZone("", 2*3600))
	if got := toGoTime(t, typ, offset); !got.Equal(offset) {
		t.Errorf("datetime ToGo(%v) = %v, want the instant the text's offset gives", offset, got)
	}
	zoned := utcDateTimeType(database.NewDateTimeTimezoneType, "timestamptimezone").SetDatabaseTimezone(kolkata)
	if got := toGoTime(t, zoned, wall); !got.Equal(wall) {
		t.Errorf("timestamptimezone ToGo(%v) = %v", wall, got)
	}
}

// Disabling locale parsing returns Marshal to strict ISO/SQL formats.
//
// Ports: Database/Type/DateTimeTypeTest::testLocaleParserDisable
func TestDateTimeTypeLocaleParserDisable(t *testing.T) {
	origLocale := i18n.GetLocale()
	t.Cleanup(func() { i18n.SetLocale(origLocale) })
	i18n.SetLocale("en_US")

	typ := utcDateTimeType(database.NewDateTimeType, "datetime")
	expected := at(t, "2013-10-13 23:28:00")

	typ.UseLocaleParser()
	got, ok := typ.Marshal("10/13/2013 11:28pm").(time.Time)
	if !ok || !got.Equal(expected) {
		t.Fatalf("Marshal with locale parser = %v, want %v", got, expected)
	}

	typ.UseLocaleParser(false)
	if res := typ.Marshal("10/13/2013 11:28pm"); res != nil {
		if tm, ok := res.(time.Time); ok && tm.Equal(expected) {
			t.Fatalf("Marshal with locale parser disabled still parsed localized input: %v", tm)
		}
	}
}

// Locale-aware parsing reads localized strings in the user timezone and
// returns them in the default timezone, returning nil for invalid text.
//
// Ports: Database/Type/DateTimeTypeTest::testMarshalWithLocaleParsing
func TestDateTimeTypeMarshalWithLocaleParsing(t *testing.T) {
	origLocale := i18n.GetLocale()
	t.Cleanup(func() { i18n.SetLocale(origLocale) })
	i18n.SetLocale("en_US")

	typ := utcDateTimeType(database.NewDateTimeType, "datetime").UseLocaleParser()
	expected := at(t, "2013-10-13 23:28:00")

	got, ok := typ.Marshal("10/13/2013 11:28pm").(time.Time)
	if !ok || !got.Equal(expected) {
		t.Fatalf("Marshal = %v, want %v", got, expected)
	}
	if res := typ.Marshal("11/derp/2013 11:28pm"); res != nil {
		t.Errorf("Marshal invalid = %v, want nil", res)
	}

	typ.SetUserTimezone(zone(t, "+0200"))
	got, ok = typ.Marshal("10/13/2013 11:28pm").(time.Time)
	if !ok {
		t.Fatalf("Marshal with user timezone returned non-time")
	}
	if got.Location().String() != "UTC" {
		t.Errorf("zone = %q, want UTC", got.Location().String())
	}
	if !got.Add(2 * time.Hour).Equal(expected) {
		t.Errorf("got+2h = %v, want %v", got.Add(2*time.Hour), expected)
	}
	typ.SetUserTimezone(nil).UseLocaleParser(false)
}

// A custom ICU format passed to SetLocaleFormat governs locale-aware Marshal.
//
// Ports: Database/Type/DateTimeTypeTest::testMarshalWithLocaleParsingWithFormat
func TestDateTimeTypeMarshalWithLocaleParsingWithFormat(t *testing.T) {
	origLocale := i18n.GetLocale()
	t.Cleanup(func() { i18n.SetLocale(origLocale) })
	i18n.SetLocale("en_US")

	typ := utcDateTimeType(database.NewDateTimeType, "datetime").UseLocaleParser().SetLocaleFormat("dd MMM, y hh:mma")
	expected := at(t, "2013-10-13 13:54:00")
	got, ok := typ.Marshal("13 Oct, 2013 01:54pm").(time.Time)
	if !ok || !got.Equal(expected) {
		t.Fatalf("Marshal with custom format = %v, want %v", got, expected)
	}
}
