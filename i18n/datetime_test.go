package i18n_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/i18n"
)

func mustLoc(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("LoadLocation(%q): %v", name, err)
	}
	return loc
}

func normalizeDateText(s string) string {
	r := strings.NewReplacer(",", "", "(", "", ")", "", "\u202f", " ", " at ", " ", " à ", " ")
	out := r.Replace(s)
	for strings.Contains(out, "  ") {
		out = strings.ReplaceAll(out, "  ", " ")
	}
	return strings.TrimSpace(out)
}

// Ports: I18n/DateTimeTest::testConstructFromAnotherInstance, I18n/DateTimeTest::testGetSetDefaultLocale, I18n/DateTimeTest::testNice, I18n/DateTimeTest::testToString, I18n/DateTimeTest::testToStringInvalid
// Verifies DateTime construction with microsecond precision, default locale override, Nice, and String formatting.
func TestDateTimeConstructNiceAndString(t *testing.T) {
	resetI18nState(t)

	chi := mustLoc(t, "America/Chicago")
	dt, err := i18n.NewDateTime("2015-01-22 10:33:44.123456", chi)
	if err != nil {
		t.Fatalf("NewDateTime: %v", err)
	}
	dtCopy := i18n.DateTimeFromTime(dt.Time())
	if got := dtCopy.Format("Y-m-d H:i:s.u"); got != "2015-01-22 10:33:44.123456" {
		t.Fatalf("microseconds = %q", got)
	}

	// Default locale getter/setter.
	i18n.SetDateTimeDefaultLocale("fr-FR")
	if got := i18n.DateTimeDefaultLocale(); got != "fr-FR" {
		t.Fatalf("default locale = %q", got)
	}
	i18n.SetDateTimeDefaultLocale("")

	// Nice.
	dt2, _ := i18n.NewDateTime("2014-04-20 20:00", time.UTC)
	if got := dt2.Nice(nil, ""); got != "Apr 20, 2014, 8:00 PM" {
		t.Fatalf("Nice default = %q", got)
	}
	ny := mustLoc(t, "America/New_York")
	if got := dt2.Nice(ny, ""); got != "Apr 20, 2014, 4:00 PM" {
		t.Fatalf("Nice NY = %q", got)
	}
	if dt2.TimezoneName() != "UTC" {
		t.Fatalf("Nice mutated timezone to %q", dt2.TimezoneName())
	}
	if got := dt2.Nice(nil, "fr-FR"); got != "20 avr. 2014 20:00" {
		t.Fatalf("Nice fr-FR = %q", got)
	}
	if got := dt2.Nice(ny, "fr-FR"); got != "20 avr. 2014 16:00" {
		t.Fatalf("Nice NY fr-FR = %q", got)
	}
	i18n.SetDateTimeDefaultLocale("fr-FR")
	if got := dt2.Nice(nil, ""); got != "20 avr. 2014 20:00" {
		t.Fatalf("Nice with default fr-FR = %q", got)
	}

	// ToString with FULL format.
	dt3, _ := i18n.NewDateTime("2014-04-20 22:10", time.UTC)
	i18n.SetDateTimeToStringFormat(i18n.StyleFormat(i18n.DateStyleFull))
	if got := dt3.String(); got != "dimanche 20 avril 2014 22:10:00 UTC" {
		t.Fatalf("String FULL fr-FR = %q", got)
	}

	// Empty input defaults to now and formats as non-empty string.
	i18n.ResetDateTimeToStringFormat()
	i18n.SetDateTimeDefaultLocale("")
	emptyDT, err := i18n.NewDateTime("")
	if err != nil || emptyDT.String() == "" {
		t.Fatalf("empty NewDateTime = %v, %v", emptyDT, err)
	}
}

// Ports: I18n/DateTimeTest::testI18nFormat, I18n/DateTimeTest::testI18nFormatUsingSystemLocale, I18n/DateTimeTest::testI18nFormatWithOffsetTimezone
// Verifies ICU formatting across styles, timezones, locales, Arabic-Indic digits, Japanese era calendar, milliseconds, and offset timezones.
func TestDateTimeI18nFormat(t *testing.T) {
	resetI18nState(t)

	dt, err := i18n.NewDateTime("Thu Jan 14 13:59:28 2010", time.UTC)
	if err != nil {
		t.Fatalf("NewDateTime: %v", err)
	}
	if got := dt.String(); got != "1/14/10, 1:59 PM" {
		t.Fatalf("default format = %q", got)
	}
	syd := mustLoc(t, "Australia/Sydney")
	if got, _ := dt.I18nFormat(i18n.PatternFormat("HH:mm:ss"), syd, ""); got != "00:59:28" {
		t.Fatalf("Sydney HH:mm:ss = %q", got)
	}
	if got, _ := dt.I18nFormat(i18n.DateTimeStyleFormat(i18n.DateStyleNone, i18n.DateStyleShort), nil, ""); got != "1:59 PM" {
		t.Fatalf("[NONE, SHORT] = %q", got)
	}
	if got, _ := dt.I18nFormat(i18n.StyleFormat(i18n.DateStyleFull), nil, "es-ES"); got != "jueves, 14 de enero de 2010, 13:59:28 (GMT)" {
		t.Fatalf("es-ES FULL = %q", got)
	}
	i18n.SetDateTimeDefaultLocale("fr-FR")
	if got, _ := dt.I18nFormat(i18n.StyleFormat(i18n.DateStyleFull), nil, ""); got != "jeudi 14 janvier 2010 13:59:28 UTC" {
		t.Fatalf("fr-FR FULL = %q", got)
	}
	tokyo := mustLoc(t, "Asia/Tokyo")
	if got, _ := dt.I18nFormat(i18n.StyleFormat(i18n.DateStyleFull), tokyo, "ja-JP@calendar=japanese"); got != "平成22年1月14日木曜日 22時59分28秒 日本標準時" {
		t.Fatalf("ja-JP japanese era = %q", got)
	}
	i18n.SetDateTimeDefaultLocale("")

	dtMs, err := i18n.NewDateTime("2014-07-06T13:09:01.523000+00:00")
	if err != nil {
		t.Fatalf("dtMs: %v", err)
	}
	if got, _ := dtMs.I18nFormat(i18n.PatternFormat("yyyy-MM-dd'T'HH':'mm':'ss.SSSxxx"), nil, "en-US"); got != "2014-07-06T13:09:01.523+00:00" {
		t.Fatalf("milliseconds = %q", got)
	}

	// System locale with Arabic-Indic digits.
	dtTs := i18n.DateTimeFromTimestamp(1556864870)
	i18n.SetLocale("ar-u-nu-arab")
	if got, _ := dtTs.I18nFormat(i18n.PatternFormat("yyyy-MM-dd"), nil, ""); got != "٢٠١٩-٠٥-٠٣" {
		t.Fatalf("ar-u-nu-arab = %q", got)
	}
	i18n.SetLocale("en")
	if got, _ := dtTs.I18nFormat(i18n.PatternFormat("yyyy-MM-dd"), nil, ""); got != "2019-05-03" {
		t.Fatalf("en = %q", got)
	}

	// Offset timezones.
	i18n.SetLocale("en_US")
	offsetCases := []struct {
		in   string
		want string
	}{
		{"2014-01-01T00:00:00+00", "Wednesday January 1 2014 12:00:00 AM GMT"},
		{"2014-01-01T00:00:00+09", "Wednesday January 1 2014 12:00:00 AM GMT+09:00"},
		{"2014-01-01T00:00:00-01:30", "Wednesday January 1 2014 12:00:00 AM GMT-01:30"},
		{"2014-01-01T00:00Z", "Wednesday January 1 2014 12:00:00 AM GMT"},
	}
	for _, tc := range offsetCases {
		d, err := i18n.NewDateTime(tc.in)
		if err != nil {
			t.Fatalf("NewDateTime(%q): %v", tc.in, err)
		}
		got, _ := d.I18nFormat(i18n.StyleFormat(i18n.DateStyleFull), nil, "")
		if normalizeDateText(got) != tc.want {
			t.Errorf("offset %q = %q (norm %q), want %q", tc.in, got, normalizeDateText(got), tc.want)
		}
	}
}

// Ports: I18n/DateTimeTest::testJsonEncode, I18n/DateTimeTest::testJsonEncodeSideEffectFree, I18n/DateTimeTest::testSetJsonEncodeFormat, I18n/DateTimeTest::testToQuarter, I18n/DateTimeTest::testToQuarterRange
// Verifies DateTime JSON serialization modes (default ISO, pattern, unix integer, custom func), immutability, and calendar quarter calculations.
func TestDateTimeJSONAndQuarter(t *testing.T) {
	resetI18nState(t)

	dt, _ := i18n.NewDateTime("2014-04-20 10:10:10", time.UTC)
	b, err := json.Marshal(dt)
	if err != nil || string(b) != `"2014-04-20T10:10:10+00:00"` {
		t.Fatalf("default JSON = %s, %v", b, err)
	}
	if dt.TimezoneName() != "UTC" {
		t.Fatalf("MarshalJSON mutated timezone")
	}

	i18n.SetDateTimeJSONEncodeFormat(i18n.PatternFormat("yyyy-MM-dd HH:mm:ss"))
	b, _ = json.Marshal(dt)
	if string(b) != `"2014-04-20 10:10:10"` {
		t.Fatalf("pattern JSON = %s", b)
	}

	i18n.SetDateTimeJSONEncodeFormat(i18n.UnixFormat())
	b, _ = json.Marshal(dt)
	if string(b) != "1397988610" {
		t.Fatalf("unix JSON = %s, want 1397988610", b)
	}

	i18n.SetDateTimeJSONEncodeFunc(func(d i18n.DateTime) any { return d.Format("c") })
	b, _ = json.Marshal(dt)
	if string(b) != `"2014-04-20T10:10:10+00:00"` {
		t.Fatalf("func JSON = %s", b)
	}

	i18n.SetDateTimeJSONEncodeFormat(i18n.PatternFormat("yyyy-MM-dd'T'HH':'mm':'ssZZZZZ"))
	b, _ = json.Marshal(dt)
	if string(b) != `"2014-04-20T10:10:10Z"` {
		t.Fatalf("ZZZZZ JSON = %s", b)
	}

	// Quarters & quarter ranges.
	qCases := []struct {
		in    string
		q     int
		start string
		end   string
	}{
		{"2007-12-25", 4, "2007-10-01", "2007-12-31"},
		{"2007-01-01", 1, "2007-01-01", "2007-03-31"},
		{"2007-05-15", 2, "2007-04-01", "2007-06-30"},
		{"2007-08-20", 3, "2007-07-01", "2007-09-30"},
	}
	for _, tc := range qCases {
		d, _ := i18n.NewDateTime(tc.in, time.UTC)
		if got := d.ToQuarter(); got != tc.q {
			t.Errorf("%s ToQuarter = %d, want %d", tc.in, got, tc.q)
		}
		if got := d.ToQuarterRange(); got != [2]string{tc.start, tc.end} {
			t.Errorf("%s ToQuarterRange = %v, want [%s %s]", tc.in, got, tc.start, tc.end)
		}
	}
}

// Ports: I18n/DateTimeTest::testParseDateTime, I18n/DateTimeTest::testParseDate, I18n/DateTimeTest::testParseTime, I18n/DateTimeTest::testLenientParseDate, I18n/DateTimeTest::testParseDateDifferentTimezone
// Verifies localized DateTime/Date/Time parsing across locales, timezones, and lenient vs strict month/day validation.
func TestDateTimeLocalizedParsing(t *testing.T) {
	resetI18nState(t)

	dt, err := i18n.ParseDateTime("01/01/1970 00:00am", nil, nil)
	if err != nil || dt.Format("Y-m-d H:i") != "1970-01-01 00:00" {
		t.Fatalf("01/01/1970 = %v, %v", dt, err)
	}
	dt, err = i18n.ParseDateTime("10/13/2013 12:54am", nil, nil)
	if err != nil || dt.Format("Y-m-d H:i") != "2013-10-13 00:54" {
		t.Fatalf("10/13/2013 = %v, %v", dt, err)
	}
	dt, err = i18n.ParseDateTime("10/13/2013 12:54am GMT+08:00", nil, nil)
	if err != nil || dt.Format("Y-m-d H:i") != "2013-10-13 00:54" {
		t.Fatalf("trailing tz ignored = %v, %v", dt, err)
	}
	shortFull := i18n.DateTimeStyleFormat(i18n.DateStyleShort, i18n.DateStyleFull)
	dt, err = i18n.ParseDateTime("10/13/2013 12:54:00am GMT+08:00", &shortFull, nil)
	if err != nil || dt.Format("Y-m-d H:i") != "2013-10-12 16:54" {
		t.Fatalf("SHORT/FULL with GMT+08:00 = %v, %v", dt, err)
	}
	london := mustLoc(t, "Europe/London")
	dt, err = i18n.ParseDateTime("10/13/2013 12:54am", nil, london)
	if err != nil || dt.Format("Y-m-d H:i") != "2013-10-13 00:54" || dt.TimezoneName() != "Europe/London" {
		t.Fatalf("Europe/London = %v, %v", dt, err)
	}

	i18n.SetDateTimeDefaultLocale("fr-FR")
	dt, err = i18n.ParseDateTime("13 10, 2013 12:54", nil, nil)
	if err != nil || dt.Format("Y-m-d H:i") != "2013-10-13 12:54" {
		t.Fatalf("fr-FR ParseDateTime = %v, %v", dt, err)
	}
	if _, err := i18n.ParseDateTime("13 foo 10 2013 12:54", nil, nil); !errors.Is(err, i18n.ErrParse) {
		t.Fatalf("expected ErrParse for bad fr-FR string, got %v", err)
	}

	// ParseDateTimeAsDate.
	i18n.SetDateTimeDefaultLocale("")
	d1, err := i18n.ParseDateTimeAsDate("10/13/2013 12:54am", nil)
	if err != nil || d1.Format("Y-m-d H:i") != "2013-10-13 00:00" {
		t.Fatalf("ParseDateTimeAsDate = %v, %v", d1, err)
	}
	d2, err := i18n.ParseDateTimeAsDate("10/13/2013", nil)
	if err != nil || d2.Format("Y-m-d H:i") != "2013-10-13 00:00" {
		t.Fatalf("ParseDateTimeAsDate short = %v, %v", d2, err)
	}
	pat := i18n.PatternFormat("dd M, y")
	d3, err := i18n.ParseDateTimeAsDate("13 10, 2013", &pat)
	if err != nil || d3.Format("Y-m-d") != "2013-10-13" {
		t.Fatalf("ParseDateTimeAsDate pattern = %v, %v", d3, err)
	}

	// ParseDateTimeAsTime.
	tm1, err := i18n.ParseDateTimeAsTime("12:54am", nil)
	if err != nil || tm1.Format("H:i:s") != "00:54:00" {
		t.Fatalf("ParseDateTimeAsTime en = %v, %v", tm1, err)
	}
	i18n.SetDateTimeDefaultLocale("fr-FR")
	tm2, err := i18n.ParseDateTimeAsTime("23:54", nil)
	if err != nil || tm2.Format("H:i:s") != "23:54:00" {
		t.Fatalf("ParseDateTimeAsTime fr = %v, %v", tm2, err)
	}
	if _, err := i18n.ParseDateTimeAsTime("31c2:54", nil); !errors.Is(err, i18n.ErrParse) {
		t.Fatalf("expected ErrParse for bad time, got %v", err)
	}

	// Lenient vs strict parsing (pt_BR: dd/MM/yyyy).
	i18n.SetDateTimeDefaultLocale("pt_BR")
	i18n.DisableLenientParsing()
	if _, err := i18n.ParseDateTimeAsDate("04/21/2013", nil); !errors.Is(err, i18n.ErrParse) {
		t.Fatalf("strict parsing should reject month 21, got %v", err)
	}
	i18n.EnableLenientParsing()
	rolled, err := i18n.ParseDateTimeAsDate("04/21/2013", nil)
	if err != nil || rolled.Format("Y-m-d") != "2014-09-04" {
		t.Fatalf("lenient rollover = %v, %v (want 2014-09-04)", rolled, err)
	}

	// Different default timezone (Europe/Paris).
	paris := mustLoc(t, "Europe/Paris")
	i18n.SetDefaultTimezone(paris)
	i18n.SetDateTimeDefaultLocale("fr-FR")
	parisDT, err := i18n.ParseDateTimeAsDate("12/03/2015", nil)
	if err != nil || parisDT.Format("Y-m-d") != "2015-03-12" || parisDT.TimezoneName() != "Europe/Paris" {
		t.Fatalf("Paris parse = %v, %v", parisDT, err)
	}

	// Exported helpers for database and validation.
	locTime, err := i18n.ParseLocalizedDateTime("13/10/2013 12:54", "", "fr-FR", time.UTC)
	if err != nil || locTime.Year() != 2013 || locTime.Month() != 10 || locTime.Day() != 13 {
		t.Fatalf("ParseLocalizedDateTime = %v, %v", locTime, err)
	}
	locDate, err := i18n.ParseLocalizedDate("13/10/2013", "", "fr-FR")
	if err != nil || locDate.Format("Y-m-d") != "2013-10-13" {
		t.Fatalf("ParseLocalizedDate = %v, %v", locDate, err)
	}
	locT, err := i18n.ParseLocalizedTime("23:54", "", "fr-FR")
	if err != nil || locT.Format("H:i:s") != "23:54:00" {
		t.Fatalf("ParseLocalizedTime = %v, %v", locT, err)
	}
}

// Ports: I18n/DateTimeTest::testListTimezones, I18n/DateTimeTest::testListTimezonesAbbrWithTestNow
// Verifies IANA timezone enumeration supports grouping, regex/region/country filters, and DST-accurate abbreviations respecting SetTestNow.
func TestDateTimeListTimezones(t *testing.T) {
	resetI18nState(t)

	grouped, err := i18n.ListTimezonesGrouped(i18n.ListTimezonesOptions{})
	if err != nil {
		t.Fatalf("ListTimezonesGrouped: %v", err)
	}
	if grouped["Asia"]["Asia/Bangkok"] != "Bangkok" {
		t.Fatalf("Asia/Bangkok = %q", grouped["Asia"]["Asia/Bangkok"])
	}
	if grouped["America"]["America/Argentina/Buenos_Aires"] != "Argentina/Buenos_Aires" {
		t.Fatalf("Buenos Aires = %q", grouped["America"]["America/Argentina/Buenos_Aires"])
	}
	if grouped["UTC"]["UTC"] != "UTC" {
		t.Fatalf("UTC = %q", grouped["UTC"]["UTC"])
	}
	if _, ok := grouped["Cuba"]; ok {
		t.Fatalf("legacy zone Cuba should not be included")
	}

	// Regex filter.
	asiaRE, err := i18n.ListTimezonesGrouped(i18n.ListTimezonesOptions{Pattern: "#^Asia/#"})
	if err != nil || asiaRE["Asia"]["Asia/Bangkok"] != "Bangkok" || asiaRE["Pacific"] != nil {
		t.Fatalf("regex filter failed: %v", err)
	}

	// Abbreviations & custom before/after.
	withAbbr, _ := i18n.ListTimezonesGrouped(i18n.ListTimezonesOptions{Abbr: true})
	if withAbbr["Asia"]["Asia/Jakarta"] != "Jakarta - WIB" {
		t.Fatalf("Jakarta abbr = %q", withAbbr["Asia"]["Asia/Jakarta"])
	}
	if withAbbr["America"]["America/Regina"] != "Regina - CST" {
		t.Fatalf("Regina abbr = %q", withAbbr["America"]["America/Regina"])
	}
	customAbbr, _ := i18n.ListTimezonesGrouped(i18n.ListTimezonesOptions{Abbr: true, Before: " (", After: ")"})
	if customAbbr["Asia"]["Asia/Jayapura"] != "Jayapura (WIT)" || customAbbr["America"]["America/Regina"] != "Regina (CST)" {
		t.Fatalf("custom abbr = %q / %q", customAbbr["Asia"]["Asia/Jayapura"], customAbbr["America"]["America/Regina"])
	}

	// Flat list with regex.
	flat, _ := i18n.ListTimezonesFlat(i18n.ListTimezonesOptions{Pattern: "#^(America|Pacific)/#"})
	if flat["America/Argentina/Buenos_Aires"] != "America/Argentina/Buenos_Aires" || flat["Pacific/Tahiti"] != "Pacific/Tahiti" {
		t.Fatalf("flat regex failed")
	}

	// Region filter & per-country filter.
	asiaOnly, _ := i18n.ListTimezonesGrouped(i18n.ListTimezonesOptions{Filter: i18n.TimezoneAsia})
	if asiaOnly["Asia"]["Asia/Bangkok"] != "Bangkok" || asiaOnly["Pacific"] != nil {
		t.Fatalf("TimezoneAsia filter failed")
	}
	usZones, _ := i18n.ListTimezonesFlat(i18n.ListTimezonesOptions{Filter: i18n.TimezonePerCountry, Country: "US"})
	if usZones["Pacific/Honolulu"] != "Pacific/Honolulu" || usZones["Asia/Bangkok"] != "" {
		t.Fatalf("TimezonePerCountry US failed")
	}

	// Abbreviations respect SetTestNow (winter CET vs summer CEST).
	winter, _ := i18n.NewDateTime("2021-01-15 12:00:00", time.UTC)
	i18n.SetTestNow(&winter)
	zWinter, _ := i18n.ListTimezonesGrouped(i18n.ListTimezonesOptions{Abbr: true})
	if zWinter["Europe"]["Europe/Berlin"] != "Berlin - CET" {
		t.Fatalf("Berlin winter = %q, want Berlin - CET", zWinter["Europe"]["Europe/Berlin"])
	}

	summer, _ := i18n.NewDateTime("2021-07-15 12:00:00", time.UTC)
	i18n.SetTestNow(&summer)
	zSummer, _ := i18n.ListTimezonesGrouped(i18n.ListTimezonesOptions{Abbr: true})
	if zSummer["Europe"]["Europe/Berlin"] != "Berlin - CEST" {
		t.Fatalf("Berlin summer = %q, want Berlin - CEST", zSummer["Europe"]["Europe/Berlin"])
	}
}

// Ports: I18n/DateTimeTest::testDiffForHumans, I18n/DateTimeTest::testDiffForHumansAbsolute, I18n/DateTimeTest::testDiffForHumansNow
// Verifies DiffForHumans produces single-unit relative phrases for before, after, ago, from now, and absolute modes.
func TestDateTimeDiffForHumans(t *testing.T) {
	resetI18nState(t)

	base, _ := i18n.NewDateTime("2014-04-20 10:10:10", time.UTC)
	cases := []struct {
		other string
		want  string
	}{
		{"2014-04-27 10:10:10", "1 week before"},
		{"2014-04-21 09:10:10", "23 hours before"},
		{"2014-04-13 09:10:10", "1 week after"},
		{"2014-04-06 09:10:10", "2 weeks after"},
		{"2014-04-21 10:10:10", "1 day before"},
		{"2014-04-22 10:10:10", "2 days before"},
		{"2014-04-20 10:11:10", "1 minute before"},
		{"2014-04-20 10:12:10", "2 minutes before"},
		{"2014-04-20 10:10:09", "1 second after"},
		{"2014-04-20 10:10:08", "2 seconds after"},
	}
	for _, tc := range cases {
		o, _ := i18n.NewDateTime(tc.other, time.UTC)
		if got := base.DiffForHumans(&o, false); got != tc.want {
			t.Errorf("DiffForHumans(%s) = %q, want %q", tc.other, got, tc.want)
		}
	}

	pinned, _ := i18n.NewDateTime("2015-12-12 10:10:10", time.UTC)
	i18n.SetTestNow(&pinned)
	future, _ := i18n.NewDateTime("2016-04-20 10:10:10", time.UTC)
	otherWeek, _ := i18n.NewDateTime("2014-04-27 10:10:10", time.UTC)

	if got := base.DiffForHumans(nil, true); got != "1 year" {
		t.Fatalf("abs 1 year = %q", got)
	}
	if got := base.DiffForHumans(&otherWeek, true); got != "1 week" {
		t.Fatalf("abs 1 week = %q", got)
	}
	if got := future.DiffForHumans(nil, true); got != "4 months" {
		t.Fatalf("abs 4 months = %q", got)
	}
	if got := base.DiffForHumans(nil, false); got != "1 year ago" {
		t.Fatalf("now 1 year ago = %q", got)
	}
	if got := future.DiffForHumans(nil, false); got != "4 months from now" {
		t.Fatalf("now 4 months from now = %q", got)
	}
}

// Ports: I18n/DateTimeTest::testTimeAgoInWords, I18n/DateTimeTest::testTimeAgoInWordsTimezone, I18n/DateTimeTest::testTimeAgoInWordsEnd, I18n/DateTimeTest::testTimeAgoInWordsCustomStrings, I18n/DateTimeTest::testRussianTimeAgoInWords
// Verifies TimeAgoInWords across past/future offsets, timezone conversion on fallback, custom end cutoffs, custom strings, and Russian locale.
func TestDateTimeTimeAgoInWordsCore(t *testing.T) {
	resetI18nState(t)

	// Pin a clean mid-month reference time so calendar math is deterministic every day of the year.
	ref, _ := i18n.NewDateTime("2025-05-15 12:00:00", time.UTC)
	i18n.SetTestNow(&ref)

	basic := []struct {
		in   string
		want string
	}{
		{"-12 seconds", "12 seconds ago"},
		{"-12 minutes", "12 minutes ago"},
		{"-2 hours", "2 hours ago"},
		{"-1 day", "1 day ago"},
		{"-2 days", "2 days ago"},
		{"-2 days -3 hours", "2 days, 3 hours ago"},
		{"-1 week", "1 week ago"},
		{"-2 weeks -2 days", "2 weeks, 2 days ago"},
		{"+1 week", "1 week"},
		{"+1 week 1 day", "1 week, 1 day"},
		{"+2 weeks 2 day", "2 weeks, 2 days"},
		{"2007-9-24", "on 9/24/07"},
		{"now", "just now"},
	}
	for _, tc := range basic {
		d, err := i18n.NewDateTime(tc.in, time.UTC)
		if err != nil {
			t.Fatalf("NewDateTime(%q): %v", tc.in, err)
		}
		if got := d.TimeAgoInWords(); got != tc.want {
			t.Errorf("TimeAgoInWords(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Timezone on fallback formatting.
	van := mustLoc(t, "America/Vancouver")
	tzDT, _ := i18n.NewDateTime("1990-07-31 20:33:00 UTC")
	fmtSpec := i18n.PatternFormat("dd-MM-YYYY HH:mm:ss")
	if got := tzDT.TimeAgoInWords(i18n.TimeAgoOptions{Timezone: van, End: "+1month", Format: &fmtSpec}); got != "on 31-07-1990 13:33:00" {
		t.Fatalf("timezone fallback = %q", got)
	}

	// End cutoffs.
	endCases := []struct {
		in, end, want string
	}{
		{"+4 months +2 weeks +3 days", "8 years", "4 months, 2 weeks, 3 days"},
		{"+4 months +2 weeks +1 day", "8 years", "4 months, 2 weeks, 1 day"},
		{"+3 months +2 weeks", "8 years", "3 months, 2 weeks"},
		{"+3 months +2 weeks +1 day", "8 years", "3 months, 2 weeks, 1 day"},
		{"+1 months +1 week +1 day", "8 years", "1 month, 1 week, 1 day"},
		{"+2 months +2 days", "+2 months +2 days", "2 months, 2 days"},
		{"+2 months +12 days", "3 months", "2 months, 1 week, 5 days"},
	}
	for _, tc := range endCases {
		d, _ := i18n.NewDateTime(tc.in, time.UTC)
		if got := d.TimeAgoInWords(i18n.TimeAgoOptions{End: tc.end}); got != tc.want {
			t.Errorf("End(%q, %q) = %q, want %q", tc.in, tc.end, got, tc.want)
		}
	}

	// Custom relative/absolute strings.
	dPast, _ := i18n.NewDateTime("-8 years -4 months -2 weeks -3 days", time.UTC)
	if got := dPast.TimeAgoInWords(i18n.TimeAgoOptions{
		RelativeString: "at least %s ago",
		Accuracy:       map[string]string{"year": "year"},
		End:            "+10 years",
	}); got != "at least 8 years ago" {
		t.Fatalf("custom relative = %q", got)
	}
	dFut, _ := i18n.NewDateTime("+4 months +2 weeks +3 days", time.UTC)
	if got := dFut.TimeAgoInWords(i18n.TimeAgoOptions{
		AbsoluteString: "exactly on %s",
		Accuracy:       map[string]string{"year": "year"},
		End:            "+2 months",
	}); got != "exactly on "+dFut.Format("n/j/y") {
		t.Fatalf("custom absolute = %q", got)
	}

	// Russian locale without catalog does not fail.
	i18n.SetLocale("ru_RU")
	dRu, _ := i18n.NewDateTime("5 days ago", time.UTC)
	if got := dRu.TimeAgoInWords(); got != "5 days ago" {
		t.Fatalf("ru TimeAgoInWords = %q", got)
	}
}

// Ports: I18n/DateTimeTest::testTimeAgoInWordsAccuracy, I18n/DateTimeTest::testTimeAgoInWordsWithFormat, I18n/DateTimeTest::testTimeAgoInWordsNegativeValues
// Verifies TimeAgoInWords accuracy truncation ("about a ..."), custom date fallback format, and multi-year negative offsets.
func TestDateTimeTimeAgoInWordsAccuracyAndNegative(t *testing.T) {
	resetI18nState(t)

	ref, _ := i18n.NewDateTime("2025-05-15 12:00:00", time.UTC)
	i18n.SetTestNow(&ref)

	d1, _ := i18n.NewDateTime("+8 years +4 months +2 weeks +3 days", time.UTC)
	if got := d1.TimeAgoInWords(i18n.TimeAgoOptions{Accuracy: map[string]string{"year": "year"}, End: "+10 years"}); got != "8 years" {
		t.Fatalf("year=>year = %q", got)
	}
	if got := d1.TimeAgoInWords(i18n.TimeAgoOptions{Accuracy: map[string]string{"year": "month"}, End: "+10 years"}); got != "8 years, 4 months" {
		t.Fatalf("year=>month = %q", got)
	}
	if got := d1.TimeAgoInWords(i18n.TimeAgoOptions{Accuracy: map[string]string{"year": "week"}, End: "+10 years"}); got != "8 years, 4 months, 2 weeks" {
		t.Fatalf("year=>week = %q", got)
	}
	if got := d1.TimeAgoInWords(i18n.TimeAgoOptions{Accuracy: map[string]string{"year": "day"}, End: "+10 years"}); got != "8 years, 4 months, 2 weeks, 3 days" {
		t.Fatalf("year=>day = %q", got)
	}
	d1y, _ := i18n.NewDateTime("+1 years +5 weeks", time.UTC)
	if got := d1y.TimeAgoInWords(i18n.TimeAgoOptions{Accuracy: map[string]string{"year": "year"}, End: "+10 years"}); got != "1 year" {
		t.Fatalf("+1y+5w = %q", got)
	}

	d58m, _ := i18n.NewDateTime("+58 minutes", time.UTC)
	if got := d58m.TimeAgoInWords(i18n.TimeAgoOptions{AccuracyAll: "hour"}); got != "in about an hour" {
		t.Fatalf("+58m = %q", got)
	}
	d23h, _ := i18n.NewDateTime("+23 hours", time.UTC)
	if got := d23h.TimeAgoInWords(i18n.TimeAgoOptions{AccuracyAll: "day"}); got != "in about a day" {
		t.Fatalf("+23h = %q", got)
	}
	d20d, _ := i18n.NewDateTime("+20 days", time.UTC)
	if got := d20d.TimeAgoInWords(i18n.TimeAgoOptions{AccuracyAll: "month"}); got != "in about a month" {
		t.Fatalf("+20d = %q", got)
	}

	// WithFormat.
	isoFmt := i18n.PatternFormat("yyyy-MM-dd")
	dOld, _ := i18n.NewDateTime("2007-9-25", time.UTC)
	if got := dOld.TimeAgoInWords(i18n.TimeAgoOptions{Format: &isoFmt}); got != "on 2007-09-25" {
		t.Fatalf("format old = %q", got)
	}
	d2w, _ := i18n.NewDateTime("+2 weeks +2 days", time.UTC)
	if got := d2w.TimeAgoInWords(i18n.TimeAgoOptions{Format: &isoFmt}); !regexp.MustCompile(`^2 weeks, [12] days?$`).MatchString(got) {
		t.Fatalf("format +2w2d = %q", got)
	}
	d2m, _ := i18n.NewDateTime("+2 months +2 days", time.UTC)
	if got := d2m.TimeAgoInWords(i18n.TimeAgoOptions{End: "1 month", Format: &isoFmt}); got != "on "+d2m.Format("Y-m-d") {
		t.Fatalf("format +2m2d = %q", got)
	}

	// Negative values.
	negCases := []struct {
		in   string
		opts i18n.TimeAgoOptions
		want string
	}{
		{"-2 months -2 days", i18n.TimeAgoOptions{End: "3 month"}, "2 months, 2 days ago"},
		{"-2 years -5 months -2 days", i18n.TimeAgoOptions{End: "3 years"}, "2 years, 5 months, 2 days ago"},
		{"-2 weeks -2 days", i18n.TimeAgoOptions{Format: &isoFmt}, "2 weeks, 2 days ago"},
		{"-1 month -1 week -6 days", i18n.TimeAgoOptions{End: "1 year", Accuracy: map[string]string{"month": "month"}}, "1 month ago"},
		{"-13 months -5 days", i18n.TimeAgoOptions{End: "2 years"}, "1 year, 1 month, 5 days ago"},
		{"-58 minutes", i18n.TimeAgoOptions{AccuracyAll: "hour"}, "about an hour ago"},
		{"-23 hours", i18n.TimeAgoOptions{AccuracyAll: "day"}, "about a day ago"},
		{"-20 days", i18n.TimeAgoOptions{AccuracyAll: "month"}, "about a month ago"},
	}
	for _, tc := range negCases {
		d, _ := i18n.NewDateTime(tc.in, time.UTC)
		if got := d.TimeAgoInWords(tc.opts); got != tc.want {
			t.Errorf("neg(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	dn2m, _ := i18n.NewDateTime("-2 months -2 days", time.UTC)
	if got := dn2m.TimeAgoInWords(i18n.TimeAgoOptions{End: "1 month", Format: &isoFmt}); got != "on "+dn2m.Format("Y-m-d") {
		t.Fatalf("neg -2m-2d fallback = %q", got)
	}
}

// Ports: I18n/DateTest::testConstructFromAnotherInstance, I18n/DateTest::testI18nFormat, I18n/DateTest::testDiffForHumans, I18n/DateTest::testToString, I18n/DateTest::testNice, I18n/DateTest::testJsonSerialize
// Verifies Date construction, ICU formatting, translated DiffForHumans, String, Nice, and JSON serialization.
func TestDateBasicsAndFormatting(t *testing.T) {
	resetI18nState(t)

	d1, err := i18n.NewDate("2015-01-22")
	if err != nil {
		t.Fatalf("NewDate: %v", err)
	}
	d1Copy := i18n.DateFromYMD(d1.Year(), d1.Month(), d1.Day())
	if d1Copy.Format("Y-m-d") != "2015-01-22" {
		t.Fatalf("copy = %q", d1Copy.Format("Y-m-d"))
	}

	d2, _ := i18n.NewDate("Thu Jan 14 13:59:28 2010")
	if got := d2.String(); got != "1/14/10" {
		t.Fatalf("Date String = %q", got)
	}
	if got, _ := d2.I18nFormat(i18n.PatternFormat("HH:mm:ss"), ""); got != "00:00:00" {
		t.Fatalf("Date HH:mm:ss = %q", got)
	}
	i18n.SetDateTimeDefaultLocale("fr-FR")
	if got, _ := d2.I18nFormat(i18n.StyleFormat(i18n.DateStyleFull), ""); !strings.HasPrefix(got, "jeudi 14 janvier 2010") {
		t.Fatalf("Date fr FULL = %q", got)
	}
	if got, _ := d2.I18nFormat(i18n.StyleFormat(i18n.DateStyleFull), "es-ES"); !strings.Contains(got, "14 de enero de 2010") {
		t.Fatalf("Date es FULL = %q", got)
	}
	i18n.SetDateTimeDefaultLocale("")
	d3, _ := i18n.NewDate("2014-01-01T00:00:00Z")
	if got, _ := d3.I18nFormat(i18n.StyleFormat(i18n.DateStyleFull), "en-US"); !strings.HasPrefix(got, "Wednesday, January 1, 2014") {
		t.Fatalf("Date en FULL = %q", got)
	}

	// Translated DiffForHumans.
	i18n.SetTranslator("cake", func(context.Context) (*i18n.Package, error) {
		return i18n.NewPackage("default", "", map[string]i18n.MessageEntry{
			"{0} ago": i18n.StringMessage("{0} ago (translated)"),
		}), nil
	}, "fr_FR")
	i18n.SetLocale("fr_FR")
	yest, _ := i18n.NewDate("yesterday")
	if got := yest.DiffForHumans(nil, false); got != "1 day ago (translated)" {
		t.Fatalf("Date DiffForHumans = %q", got)
	}
	i18n.SetLocale("en_US")

	// ToString, Nice, JSON.
	d4, _ := i18n.NewDate("2015-11-06 11:32:45")
	if got := d4.String(); got != "11/6/15" {
		t.Fatalf("d4 String = %q", got)
	}
	if got := d4.Nice(""); got != "Nov 6, 2015" {
		t.Fatalf("d4 Nice en = %q", got)
	}
	if got := d4.Nice("fr-FR"); got != "6 nov. 2015" {
		t.Fatalf("d4 Nice fr = %q", got)
	}
	b, err := json.Marshal(d4)
	if err != nil || string(b) != `"2015-11-06"` {
		t.Fatalf("d4 JSON = %s, %v", b, err)
	}
}

// Ports: I18n/DateTest::testSetJsonEncodeFormat, I18n/DateTest::testParseDate, I18n/DateTest::testLenientParseDate, I18n/DateTest::testParseDateDifferentTimezone, I18n/DateTest::testDefaultLocaleEffectsFormatting, I18n/DateTest::testGetTimestamp
// Verifies Date custom JSON encoding, localized/lenient parsing across timezones, default locale formatting, and midnight UTC timestamps.
func TestDateParsingJSONAndTimestamps(t *testing.T) {
	resetI18nState(t)

	d, _ := i18n.NewDate("2015-11-06 11:32:45")
	i18n.SetDateJSONEncodeFunc(func(x i18n.Date) any { return x.Format("c") })
	b, _ := json.Marshal(d)
	if string(b) != `"2015-11-06T00:00:00+00:00"` {
		t.Fatalf("Date JSON func = %s", b)
	}
	i18n.SetDateJSONEncodeFormat(i18n.PatternFormat("yyyy-MM-dd'T'HH':'mm':'ssZZZZZ"))
	b, _ = json.Marshal(d)
	if string(b) != `"2015-11-06T00:00:00Z"` {
		t.Fatalf("Date JSON ZZZZZ = %s", b)
	}

	// ParseDate.
	p1, err := i18n.ParseDate("11/6/15", nil)
	if err != nil || p1.Format("Y-m-d H:i:s") != "2015-11-06 00:00:00" {
		t.Fatalf("ParseDate en = %v, %v", p1, err)
	}
	i18n.SetDateTimeDefaultLocale("fr-FR")
	p2, err := i18n.ParseDate("13 10, 2015", nil)
	if err != nil || p2.Format("Y-m-d H:i:s") != "2015-10-13 00:00:00" {
		t.Fatalf("ParseDate fr = %v, %v", p2, err)
	}

	// Lenient ParseDate.
	i18n.SetDateTimeDefaultLocale("pt_BR")
	i18n.DisableLenientParsing()
	if _, err := i18n.ParseDate("04/21/2013", nil); !errors.Is(err, i18n.ErrParse) {
		t.Fatalf("strict Date parse should fail, got %v", err)
	}
	i18n.EnableLenientParsing()
	pRoll, err := i18n.ParseDate("04/21/2013", nil)
	if err != nil || pRoll.Format("Y-m-d") != "2014-09-04" {
		t.Fatalf("lenient Date rollover = %v, %v", pRoll, err)
	}

	// Different timezone does not shift Date.
	i18n.SetDefaultTimezone(mustLoc(t, "Europe/Paris"))
	i18n.SetDateTimeDefaultLocale("")
	dmy := i18n.PatternFormat("d-M-y")
	p3, err := i18n.ParseDate("25-02-2016", &dmy)
	if err != nil || p3.Format("d-m-Y") != "25-02-2016" {
		t.Fatalf("ParseDate Paris = %v, %v", p3, err)
	}

	// Default locale affects both parsing and Nice formatting.
	i18n.SetDefaultTimezone(time.UTC)
	pEn, _ := i18n.ParseDate("12/03/2015", nil)
	if pEn.Nice("") != "Dec 3, 2015" {
		t.Fatalf("en Nice = %q", pEn.Nice(""))
	}
	i18n.SetDateTimeDefaultLocale("fr-FR")
	pFr, _ := i18n.ParseDate("12/03/2015", nil)
	if pFr.Nice("") != "12 mars 2015" || pFr.Format("Y-m-d") != "2015-03-12" {
		t.Fatalf("fr Nice/Y-m-d = %q / %q", pFr.Nice(""), pFr.Format("Y-m-d"))
	}

	// GetTimestamp.
	d2000, _ := i18n.NewDate("2000-01-01")
	if d2000.GetTimestamp() != 946684800 {
		t.Fatalf("2000-01-01 ts = %d", d2000.GetTimestamp())
	}
	d1970, _ := i18n.NewDate("1970-01-01")
	if d1970.GetTimestamp() != 0 {
		t.Fatalf("1970-01-01 ts = %d", d1970.GetTimestamp())
	}
}

// Ports: I18n/DateTest::testGetTimestampConsistencyWithDateTime, I18n/DateTest::testTimeAgoInWords, I18n/DateTest::testTimeAgoInWordsTimezone, I18n/DateTest::testTimeAgoInWordsEnd, I18n/DateTest::testTimeAgoInWordsCustomStrings
// Verifies Date timestamp consistency with DateTime and DateAgoInWords for relative offsets, timezone invariance, end cutoffs, and custom strings.
func TestDateTimestampConsistencyAndTimeAgo(t *testing.T) {
	resetI18nState(t)

	dCon, _ := i18n.NewDate("2024-01-15")
	dtCon, _ := i18n.NewDateTime("2024-01-15 00:00:00", time.UTC)
	if dCon.GetTimestamp() != dtCon.Unix() {
		t.Fatalf("Date ts %d != DateTime ts %d", dCon.GetTimestamp(), dtCon.Unix())
	}

	ref, _ := i18n.NewDateTime("2025-05-15 12:00:00", time.UTC)
	i18n.SetTestNow(&ref)

	cases := []struct {
		in, want string
	}{
		{"-1 day", "1 day ago"},
		{"-2 days", "2 days ago"},
		{"-1 week", "1 week ago"},
		{"-2 weeks -2 days", "2 weeks, 2 days ago"},
		{"+1 second", "today"},
		{"+1 minute, +10 seconds", "today"},
		{"now", "today"},
		{"+1 week", "1 week"},
		{"+1 week 1 day", "1 week, 1 day"},
		{"+2 weeks 2 day", "2 weeks, 2 days"},
		{"2007-9-24", "on 9/24/07"},
	}
	for _, tc := range cases {
		d, err := i18n.NewDate(tc.in)
		if err != nil {
			t.Fatalf("NewDate(%q): %v", tc.in, err)
		}
		if got := d.TimeAgoInWords(); got != tc.want {
			t.Errorf("Date.TimeAgoInWords(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Date ignores timezone option on fallback formatting.
	dTz, _ := i18n.NewDate("1990-07-31 20:33:00 UTC")
	fmtSpec := i18n.PatternFormat("dd-MM-YYYY")
	if got := dTz.TimeAgoInWords(i18n.TimeAgoOptions{Timezone: mustLoc(t, "America/Vancouver"), End: "+1month", Format: &fmtSpec}); got != "on 31-07-1990" {
		t.Fatalf("Date timezone = %q", got)
	}

	// End cutoffs.
	dEnd, _ := i18n.NewDate("+4 months +2 weeks +3 days")
	if got := dEnd.TimeAgoInWords(i18n.TimeAgoOptions{End: "8 years"}); got != "4 months, 2 weeks, 3 days" {
		t.Fatalf("Date end = %q", got)
	}
	dEnd2, _ := i18n.NewDate("+2 months +12 days")
	if got := dEnd2.TimeAgoInWords(i18n.TimeAgoOptions{End: "3 months"}); got != "2 months, 1 week, 5 days" {
		t.Fatalf("Date end 2 = %q", got)
	}

	// Custom strings.
	dPast, _ := i18n.NewDate("-8 years -4 months -2 weeks -3 days")
	if got := dPast.TimeAgoInWords(i18n.TimeAgoOptions{RelativeString: "at least %s ago", Accuracy: map[string]string{"year": "year"}, End: "+10 years"}); got != "at least 8 years ago" {
		t.Fatalf("Date custom rel = %q", got)
	}
	if got := dEnd.TimeAgoInWords(i18n.TimeAgoOptions{AbsoluteString: "exactly on %s", Accuracy: map[string]string{"year": "year"}, End: "+2 months"}); got != "exactly on "+dEnd.Format("n/j/y") {
		t.Fatalf("Date custom abs = %q", got)
	}
}

// Ports: I18n/DateTest::testDateAgoInWordsAccuracy, I18n/DateTest::testDateAgoInWordsWithFormat, I18n/DateTest::testDateAgoInWordsNegativeValues
// Verifies DateAgoInWords accuracy caps, custom format strings, and negative multi-year intervals.
func TestDateAgoInWordsAccuracyFormatAndNegative(t *testing.T) {
	resetI18nState(t)

	ref, _ := i18n.NewDateTime("2025-05-15 12:00:00", time.UTC)
	i18n.SetTestNow(&ref)

	d1, _ := i18n.NewDate("+8 years +4 months +2 weeks +3 days")
	if got := d1.TimeAgoInWords(i18n.TimeAgoOptions{Accuracy: map[string]string{"year": "year"}, End: "+10 years"}); got != "8 years" {
		t.Fatalf("got %q", got)
	}
	if got := d1.TimeAgoInWords(i18n.TimeAgoOptions{Accuracy: map[string]string{"year": "day"}, End: "+10 years"}); got != "8 years, 4 months, 2 weeks, 3 days" {
		t.Fatalf("got %q", got)
	}
	dNow, _ := i18n.NewDate("now")
	if got := dNow.TimeAgoInWords(i18n.TimeAgoOptions{AccuracyAll: "day"}); got != "today" {
		t.Fatalf("today = %q", got)
	}

	isoFmt := i18n.PatternFormat("yyyy-MM-dd")
	dOld, _ := i18n.NewDate("2007-9-25")
	if got := dOld.TimeAgoInWords(i18n.TimeAgoOptions{Format: &isoFmt}); got != "on 2007-09-25" {
		t.Fatalf("old = %q", got)
	}
	d2m, _ := i18n.NewDate("+2 months +2 days")
	if got := d2m.TimeAgoInWords(i18n.TimeAgoOptions{End: "1 month", Format: &isoFmt}); got != "on "+d2m.Format("Y-m-d") {
		t.Fatalf("+2m2d = %q", got)
	}

	dn, _ := i18n.NewDate("-2 years -5 months -2 days")
	if got := dn.TimeAgoInWords(i18n.TimeAgoOptions{End: "3 years"}); got != "2 years, 5 months, 2 days ago" {
		t.Fatalf("neg = %q", got)
	}
	dn13, _ := i18n.NewDate("-13 months -5 days")
	if got := dn13.TimeAgoInWords(i18n.TimeAgoOptions{End: "2 years"}); got != "1 year, 1 month, 5 days ago" {
		t.Fatalf("neg 13m = %q", got)
	}
}

// Ports: I18n/TimeTest::testConstruct, I18n/TimeTest::testNice, I18n/TimeTest::testI18nFormat, I18n/TimeTest::testI18nFormatUsingSystemLocale, I18n/TimeTest::testToString
// Verifies Time construction with microseconds, Nice, I18nFormat with explicit/default/system locales, and String formatting.
func TestTimeConstructAndFormatting(t *testing.T) {
	resetI18nState(t)

	tm, err := i18n.NewTime("10:33:44.123456")
	if err != nil || tm.Format("H:i:s.u") != "10:33:44.123456" {
		t.Fatalf("NewTime = %v, %v", tm, err)
	}
	tm2, _ := i18n.NewTime("20:00")
	if got := tm2.Nice(""); got != "8:00:00 PM" {
		t.Fatalf("Time.Nice en = %q", got)
	}
	if got := tm2.Nice("fr-FR"); got != "20:00:00" {
		t.Fatalf("Time.Nice fr = %q", got)
	}
	i18n.SetDateTimeDefaultLocale("fr-FR")
	if got := tm2.Nice(""); got != "20:00:00" {
		t.Fatalf("Time.Nice default fr = %q", got)
	}

	i18n.SetDateTimeDefaultLocale("")
	tm3, _ := i18n.NewTime("13:59:28")
	if got, _ := tm3.I18nFormat(i18n.StyleFormat(i18n.DateStyleShort), ""); got != "1:59 PM" {
		t.Fatalf("Time SHORT = %q", got)
	}
	if got, _ := tm3.I18nFormat(i18n.StyleFormat(i18n.DateStyleMedium), ""); got != "1:59:28 PM" {
		t.Fatalf("Time MEDIUM = %q", got)
	}
	if got, _ := tm3.I18nFormat(i18n.StyleFormat(i18n.DateStyleMedium), "es-ES"); got != "13:59:28" {
		t.Fatalf("Time MEDIUM es-ES = %q", got)
	}
	i18n.SetDateTimeDefaultLocale("es-ES")
	if got, _ := tm3.I18nFormat(i18n.StyleFormat(i18n.DateStyleMedium), ""); got != "13:59:28" {
		t.Fatalf("Time default es-ES = %q", got)
	}

	i18n.SetDateTimeDefaultLocale("")
	i18n.SetLocale("es")
	tm4, _ := i18n.NewTime("12:00:00")
	if got, _ := tm4.I18nFormat(i18n.PatternFormat("HH':'mm':'ss"), ""); got != "12:00:00" {
		t.Fatalf("Time system locale = %q", got)
	}

	i18n.SetDateTimeDefaultLocale("fr-FR")
	i18n.SetTimeToStringFormat(i18n.StyleFormat(i18n.DateStyleMedium))
	tm5, _ := i18n.NewTime("22:10")
	if got := tm5.String(); got != "22:10:00" {
		t.Fatalf("Time String = %q", got)
	}
}

// Ports: I18n/TimeTest::testJsonEncode, I18n/TimeTest::testInvalidJsonEncodeFormat, I18n/TimeTest::testParseTime
// Verifies Time JSON serialization, rejection of UnixTimestampFormat on Time, and localized time parsing.
func TestTimeJSONAndParsing(t *testing.T) {
	resetI18nState(t)

	tm, _ := i18n.NewTime("10:10:10")
	b, err := json.Marshal(tm)
	if err != nil || string(b) != `"10:10:10"` {
		t.Fatalf("Time default JSON = %s, %v", b, err)
	}
	i18n.SetTimeJSONEncodeFormat(i18n.PatternFormat("HH:mm:ss"))
	b, _ = json.Marshal(tm)
	if string(b) != `"10:10:10"` {
		t.Fatalf("Time pattern JSON = %s", b)
	}
	i18n.SetTimeJSONEncodeFunc(func(i18n.Time) any { return "custom format" })
	b, _ = json.Marshal(tm)
	if string(b) != `"custom format"` {
		t.Fatalf("Time func JSON = %s", b)
	}

	// UnixTimestampFormat is unsupported for Time.
	i18n.SetTimeJSONEncodeFormat(i18n.UnixFormat())
	if _, err := json.Marshal(tm); !errors.Is(err, i18n.ErrUnsupportedFormat) {
		t.Fatalf("expected ErrUnsupportedFormat for Time unix JSON, got %v", err)
	}

	// ParseTime.
	p1, err := i18n.ParseTime("12:54am", nil)
	if err != nil || p1.Format("H:i:s") != "00:54:00" {
		t.Fatalf("ParseTime en = %v, %v", p1, err)
	}
	short := i18n.StyleFormat(i18n.DateStyleShort)
	p2, err := i18n.ParseTime("12:54am", &short)
	if err != nil || p2.Format("H:i:s") != "00:54:00" {
		t.Fatalf("ParseTime SHORT = %v, %v", p2, err)
	}
	hs := i18n.PatternFormat("HH':'ss")
	p3, err := i18n.ParseTime("12:54", &hs)
	if err != nil || p3.Format("H:i:s") != "12:00:54" {
		t.Fatalf("ParseTime HH:ss = %v, %v", p3, err)
	}
	i18n.SetDateTimeDefaultLocale("fr-FR")
	p4, err := i18n.ParseTime("23:54", nil)
	if err != nil || p4.Format("H:i:s") != "23:54:00" {
		t.Fatalf("ParseTime fr = %v, %v", p4, err)
	}
	if _, err := i18n.ParseTime("31c2:54", nil); !errors.Is(err, i18n.ErrParse) {
		t.Fatalf("expected ErrParse for bad time, got %v", err)
	}
}

// Ports: I18n/DatePeriodTest::testDatePeriod, I18n/DateTimePeriodTest::testDateTimePeriod
// Verifies DatePeriod and DateTimePeriod yield typed immutable sequences over calendar and duration intervals.
func TestDateAndDateTimePeriods(t *testing.T) {
	resetI18nState(t)

	startD, _ := i18n.NewDate("2025-01-01")
	dp := i18n.NewDatePeriod(startD, i18n.DateInterval{Days: 1}, 3)
	dates := dp.All()
	if len(dates) != 4 {
		t.Fatalf("DatePeriod len = %d, want 4", len(dates))
	}
	if dates[0].Format("Y-m-d H:i:s") != "2025-01-01 00:00:00" ||
		dates[1].Format("Y-m-d H:i:s") != "2025-01-02 00:00:00" ||
		dates[3].Format("Y-m-d H:i:s") != "2025-01-04 00:00:00" {
		t.Fatalf("unexpected DatePeriod values: %v", dates)
	}

	startDT, _ := i18n.NewDateTime("2025-01-01 00:00:00", time.UTC)
	dtp := i18n.NewDateTimePeriod(startDT, i18n.DateInterval{Hours: 1}, 3)
	var dts []i18n.DateTime
	for item := range dtp.Seq() {
		dts = append(dts, item)
	}
	if len(dts) != 4 {
		t.Fatalf("DateTimePeriod len = %d, want 4", len(dts))
	}
	if dts[0].Format("Y-m-d H:i:s") != "2025-01-01 00:00:00" ||
		dts[1].Format("Y-m-d H:i:s") != "2025-01-01 01:00:00" {
		t.Fatalf("unexpected DateTimePeriod values: %v", dts)
	}
}

// Ports: I18n/FunctionsTest::testToDateTime, I18n/FunctionsTest::testToDate
// Verifies ToDateTime and ToDate coerce timestamps, dates, custom PHP format strings (with day rollover), and reject NaN/Inf/invalid values.
func TestToDateTimeAndToDate(t *testing.T) {
	resetI18nState(t)

	// ToDateTime valid conversions.
	dtOrig, _ := i18n.NewDateTime("2024-07-01 14:30:00", time.UTC)
	if got := i18n.ToDateTime(dtOrig); got == nil || got.Unix() != dtOrig.Unix() {
		t.Fatalf("ToDateTime(DateTime) = %v", got)
	}
	if got := i18n.ToDateTime(dtOrig.Time()); got == nil || got.Unix() != dtOrig.Unix() {
		t.Fatalf("ToDateTime(time.Time) = %v", got)
	}
	dOrig, _ := i18n.NewDate("2024-07-01")
	if got := i18n.ToDateTime(dOrig); got == nil || got.Format("Y-m-d H:i:s") != "2024-07-01 00:00:00" {
		t.Fatalf("ToDateTime(Date) = %v", got)
	}
	if got := i18n.ToDateTime("2024-07-01T14:30:00+00:00"); got == nil || got.Format("Y-m-d H:i:s") != "2024-07-01 14:30:00" {
		t.Fatalf("ToDateTime(ATOM) = %v", got)
	}
	if got := i18n.ToDateTime("2024-07-01T14:30:00Z"); got == nil || got.Format("Y-m-d H:i:s") != "2024-07-01 14:30:00" {
		t.Fatalf("ToDateTime(Z) = %v", got)
	}
	if got := i18n.ToDateTime("1719844200"); got == nil || got.Unix() != 1719844200 {
		t.Fatalf("ToDateTime(numeric str) = %v", got)
	}
	if got := i18n.ToDateTime(0); got == nil || got.Unix() != 0 {
		t.Fatalf("ToDateTime(0) = %v", got)
	}
	if got := i18n.ToDateTime(-1000); got == nil || got.Unix() != -1000 {
		t.Fatalf("ToDateTime(-1000) = %v", got)
	}
	if got := i18n.ToDateTime(5.5); got == nil || got.Format("u") != "500000" {
		t.Fatalf("ToDateTime(5.5) = %v", got)
	}
	if got := i18n.ToDateTime("31-02-2024", "d-m-Y"); got == nil || got.Format("d-m-Y") != "02-03-2024" {
		t.Fatalf("ToDateTime(rollover) = %v", got)
	}
	if got := i18n.ToDateTime("01-07-2024 14:30:00", "d-m-Y H:i:s"); got == nil || got.Format("Y-m-d H:i:s") != "2024-07-01 14:30:00" {
		t.Fatalf("ToDateTime(custom) = %v", got)
	}
	for _, bad := range []any{nil, "", " ", "abc", "false", "true", math.NaN(), math.Inf(1), math.Inf(-1), []int{5}, struct{}{}} {
		if got := i18n.ToDateTime(bad); got != nil {
			t.Errorf("ToDateTime(%#v) = %v, want nil", bad, got)
		}
	}

	// ToDate valid conversions.
	if got := i18n.ToDate(dOrig); got == nil || got.Format("Y-m-d") != "2024-07-01" {
		t.Fatalf("ToDate(Date) = %v", got)
	}
	if got := i18n.ToDate(dtOrig); got == nil || got.Format("Y-m-d") != "2024-07-01" {
		t.Fatalf("ToDate(DateTime) = %v", got)
	}
	if got := i18n.ToDate("2024-07-01"); got == nil || got.Format("Y-m-d") != "2024-07-01" {
		t.Fatalf("ToDate(Y-m-d) = %v", got)
	}
	if got := i18n.ToDate("01-07-2024", "d-m-Y"); got == nil || got.Format("Y-m-d") != "2024-07-01" {
		t.Fatalf("ToDate(d-m-Y) = %v", got)
	}
	if got := i18n.ToDate("31-02-2024", "d-m-Y"); got == nil || got.Format("Y-m-d") != "2024-03-02" {
		t.Fatalf("ToDate(rollover) = %v", got)
	}
	if got := i18n.ToDate("07-2024", "m-Y"); got == nil || got.Format("Y-m-d") != "2024-07-01" {
		t.Fatalf("ToDate(m-Y) = %v", got)
	}
	if got := i18n.ToDate(-1000); got == nil || got.Format("Y-m-d") != "1969-12-31" {
		t.Fatalf("ToDate(-1000) = %v", got)
	}
	if got := i18n.ToDate(2147483647); got == nil || got.Format("Y-m-d") != "2038-01-19" {
		t.Fatalf("ToDate(2147483647) = %v", got)
	}
	if got := i18n.ToDate(5.5); got == nil || got.Format("Y-m-d") != "1970-01-01" {
		t.Fatalf("ToDate(5.5) = %v", got)
	}
	for _, bad := range []any{nil, "", " ", "abc", "false", "true", math.NaN(), math.Inf(1), math.Inf(-1), []string{"5"}} {
		if got := i18n.ToDate(bad); got != nil {
			t.Errorf("ToDate(%#v) = %v, want nil", bad, got)
		}
	}
}
