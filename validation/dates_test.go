package validation

import (
	"regexp"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/i18n"
)

// Civil values expose the same text-marshaling contract as database.Date
// and database.TimeOfDay.
type civilValue string

func (v civilValue) MarshalText() ([]byte, error) { return []byte(v), nil }

// Day-first form inputs must preserve field order and reject impossible dates.
// Ports: Validation/ValidationTest::testDateDdmmyyyy
func TestDateDdmmyyyy(t *testing.T) {
	validate := func(v any) bool { return Date(v, "dmy") }
	checkAll(t, "Date", validate, true,
		"27-12-0001", "27-12-2006", "27.12.2006", "27/12/2006",
		"27 12 2006", "31-10-0001", "31-10-2006")
	checkAll(t, "Date", validate, false,
		"00-00-0000", "00.00.0000", "00/00/0000", "00 00 0000",
		"01-01-0000", "01-01-300", "31-11-2006", "31.11.2006",
		"31/11/2006", "31 11 2006", "30-0,-2006")

}

// February 29 must be accepted only when the submitted year is a leap year.
// Ports: Validation/ValidationTest::testDateDdmmyyyyLeapYear
func TestDateDdmmyyyyLeapYear(t *testing.T) {
	validate := func(v any) bool { return Date(v, "dmy") }
	checkAll(t, "Date", validate, true,
		"29-02-0004", "29-02-2004", "29.02.2004", "29/02/2004",
		"29 02 2004")
	checkAll(t, "Date", validate, false,
		"29-02-2006", "29.02.2006", "29/02/2006", "29 02 2006")

}

// Day-first form inputs must preserve field order and reject impossible dates.
// Ports: Validation/ValidationTest::testDateDdmmyy
func TestDateDdmmyy(t *testing.T) {
	validate := func(v any) bool { return Date(v, "dmy") }
	checkAll(t, "Date", validate, true,
		"27-12-06", "27.12.06", "27/12/06", "27 12 06")
	checkAll(t, "Date", validate, false,
		"00-00-00", "00.00.00", "00/00/00", "00 00 00",
		"31-11-06", "31.11.06", "31/11/06", "31 11 06",
		"30-0,-06")

}

// February 29 must be accepted only when the submitted year is a leap year.
// Ports: Validation/ValidationTest::testDateDdmmyyLeapYear
func TestDateDdmmyyLeapYear(t *testing.T) {
	validate := func(v any) bool { return Date(v, "dmy") }
	checkAll(t, "Date", validate, true,
		"29-02-04", "29.02.04", "29/02/04", "29 02 04")
	checkAll(t, "Date", validate, false,
		"29-02-06", "29.02.06", "29/02/06", "29 02 06")

}

// Day-first form inputs must preserve field order and reject impossible dates.
// Ports: Validation/ValidationTest::testDateDmyy
func TestDateDmyy(t *testing.T) {
	validate := func(v any) bool { return Date(v, "dmy") }
	checkAll(t, "Date", validate, true,
		"7-2-06", "7.2.06", "7/2/06", "7 2 06")
	checkAll(t, "Date", validate, false,
		"0-0-00", "0.0.00", "0/0/00", "0 0 00",
		"32-2-06", "32.2.06", "32/2/06", "32 2 06")

}

// February 29 must be accepted only when the submitted year is a leap year.
// Ports: Validation/ValidationTest::testDateDmyyLeapYear
func TestDateDmyyLeapYear(t *testing.T) {
	validate := func(v any) bool { return Date(v, "dmy") }
	checkAll(t, "Date", validate, true,
		"29-2-04", "29.2.04", "29/2/04", "29 2 04")
	checkAll(t, "Date", validate, false,
		"29-2-06", "29.2.06", "29/2/06", "29 2 06")

}

// Day-first form inputs must preserve field order and reject impossible dates.
// Ports: Validation/ValidationTest::testDateDmyyyy
func TestDateDmyyyy(t *testing.T) {
	validate := func(v any) bool { return Date(v, "dmy") }
	checkAll(t, "Date", validate, true,
		"1-1-0001", "7-2-2006", "7.2.2006", "7/2/2006",
		"7 2 2006")
	checkAll(t, "Date", validate, false,
		"0-0-0000", "0.0.0000", "0/0/0000", "0 0 0000",
		"1 1 300", "32-2-2006", "32.2.2006", "32/2/2006",
		"32 2 2006")

}

// February 29 must be accepted only when the submitted year is a leap year.
// Ports: Validation/ValidationTest::testDateDmyyyyLeapYear
func TestDateDmyyyyLeapYear(t *testing.T) {
	validate := func(v any) bool { return Date(v, "dmy") }
	checkAll(t, "Date", validate, true,
		"29-2-0004", "29-2-2004", "29.2.2004", "29/2/2004",
		"29 2 2004")
	checkAll(t, "Date", validate, false,
		"29-2-2006", "29.2.2006", "29/2/2006", "29 2 2006")

}

// Month-first form inputs must preserve field order and reject impossible dates.
// Ports: Validation/ValidationTest::testDateMmddyyyy
func TestDateMmddyyyy(t *testing.T) {
	validate := func(v any) bool { return Date(v, "mdy") }
	checkAll(t, "Date", validate, true,
		"01-01-0001", "12-27-2006", "12.27.2006", "12/27/2006",
		"12 27 2006")
	checkAll(t, "Date", validate, false,
		"00-00-0000", "00.00.0000", "00/00/0000", "00 00 0000",
		"10-31-300", "11-31-2006", "11.31.2006", "11/31/2006",
		"11 31 2006", "0,-30-2006")

}

// February 29 must be accepted only when the submitted year is a leap year.
// Ports: Validation/ValidationTest::testDateMmddyyyyLeapYear
func TestDateMmddyyyyLeapYear(t *testing.T) {
	validate := func(v any) bool { return Date(v, "mdy") }
	checkAll(t, "Date", validate, true,
		"02-29-0004", "02-29-2004", "02.29.2004", "02/29/2004",
		"02 29 2004")
	checkAll(t, "Date", validate, false,
		"02-29-2006", "02.29.2006", "02/29/2006", "02 29 2006")

}

// Month-first form inputs must preserve field order and reject impossible dates.
// Ports: Validation/ValidationTest::testDateMmddyy
func TestDateMmddyy(t *testing.T) {
	validate := func(v any) bool { return Date(v, "mdy") }
	checkAll(t, "Date", validate, true,
		"12-27-06", "12.27.06", "12/27/06", "12 27 06")
	checkAll(t, "Date", validate, false,
		"00-00-00", "00.00.00", "00/00/00", "00 00 00",
		"11-31-06", "11.31.06", "11/31/06", "11 31 06",
		"0,-30-06")

}

// February 29 must be accepted only when the submitted year is a leap year.
// Ports: Validation/ValidationTest::testDateMmddyyLeapYear
func TestDateMmddyyLeapYear(t *testing.T) {
	validate := func(v any) bool { return Date(v, "mdy") }
	checkAll(t, "Date", validate, true,
		"02-29-04", "02.29.04", "02/29/04", "02 29 04")
	checkAll(t, "Date", validate, false,
		"02-29-06", "02.29.06", "02/29/06", "02 29 06")

}

// Month-first form inputs must preserve field order and reject impossible dates.
// Ports: Validation/ValidationTest::testDateMdyy
func TestDateMdyy(t *testing.T) {
	validate := func(v any) bool { return Date(v, "mdy") }
	checkAll(t, "Date", validate, true,
		"2-7-06", "2.7.06", "2/7/06", "2 7 06")
	checkAll(t, "Date", validate, false,
		"0-0-00", "0.0.00", "0/0/00", "0 0 00",
		"2-32-06", "2.32.06", "2/32/06", "2 32 06")

}

// February 29 must be accepted only when the submitted year is a leap year.
// Ports: Validation/ValidationTest::testDateMdyyLeapYear
func TestDateMdyyLeapYear(t *testing.T) {
	validate := func(v any) bool { return Date(v, "mdy") }
	checkAll(t, "Date", validate, true,
		"2-29-04", "2.29.04", "2/29/04", "2 29 04")
	checkAll(t, "Date", validate, false,
		"2-29-06", "2.29.06", "2/29/06", "2 29 06")

}

// Month-first form inputs must preserve field order and reject impossible dates.
// Ports: Validation/ValidationTest::testDateMdyyyy
func TestDateMdyyyy(t *testing.T) {
	validate := func(v any) bool { return Date(v, "mdy") }
	checkAll(t, "Date", validate, true,
		"1-1-0001", "2-7-2006", "2.7.2006", "2/7/2006",
		"2 7 2006")
	checkAll(t, "Date", validate, false,
		"0-0-0000", "0.0.0000", "0/0/0000", "0 0 0000",
		"2-21-300", "2-32-2006", "2.32.2006", "2/32/2006",
		"2 32 2006")

}

// February 29 must be accepted only when the submitted year is a leap year.
// Ports: Validation/ValidationTest::testDateMdyyyyLeapYear
func TestDateMdyyyyLeapYear(t *testing.T) {
	validate := func(v any) bool { return Date(v, "mdy") }
	checkAll(t, "Date", validate, true,
		"2-29-0004", "2-29-2004", "2.29.2004", "2/29/2004",
		"2 29 2004")
	checkAll(t, "Date", validate, false,
		"2-29-2006", "2.29.2006", "2/29/2006", "2 29 2006")

}

// Year-first dates must accept supported separators and reject impossible dates.
// Ports: Validation/ValidationTest::testDateYyyymmdd
func TestDateYyyymmdd(t *testing.T) {
	validate := func(v any) bool { return Date(v, "ymd") }
	checkAll(t, "Date", validate, true,
		"0001-01-01", "0401-01-01", "2006-12-27", "2006.12.27",
		"2006/12/27", "2006 12 27")
	checkAll(t, "Date", validate, false,
		"300-01-31", "2006-11-31", "2006.11.31", "2006/11/31",
		"2006 11 31", "2006-0,-30")

}

// February 29 must be accepted only when the submitted year is a leap year.
// Ports: Validation/ValidationTest::testDateYyyymmddLeapYear
func TestDateYyyymmddLeapYear(t *testing.T) {
	validate := func(v any) bool { return Date(v, "ymd") }
	checkAll(t, "Date", validate, true,
		"0004-02-29", "2004-02-29", "2004.02.29", "2004/02/29",
		"2004 02 29")
	checkAll(t, "Date", validate, false,
		"0000-02-29", "2006-02-29", "2006.02.29", "2006/02/29",
		"2006 02 29")

}

// Year-first dates must accept supported separators and reject impossible dates.
// Ports: Validation/ValidationTest::testDateYymmdd
func TestDateYymmdd(t *testing.T) {
	validate := func(v any) bool { return Date(v, "ymd") }
	checkAll(t, "Date", validate, true,
		"06-12-27", "06.12.27", "06/12/27", "06 12 27")
	checkAll(t, "Date", validate, false,
		"12/27/2600", "12.27.2600", "12/27/2600", "12 27 2600",
		"06-11-31", "06.11.31", "06/11/31", "06 11 31",
		"06-0,-30")

}

// February 29 must be accepted only when the submitted year is a leap year.
// Ports: Validation/ValidationTest::testDateYymmddLeapYear
func TestDateYymmddLeapYear(t *testing.T) {
	validate := func(v any) bool { return Date(v, "ymd") }
	checkAll(t, "Date", validate, true,
		"0004-04-29", "2004-02-29", "2004.02.29", "2004/02/29",
		"2004 02 29")
	checkAll(t, "Date", validate, false,
		"2006-02-29", "2006.02.29", "2006/02/29", "2006 02 29")

}

// Day-first written dates use the English month name or abbreviation.
// Ports: Validation/ValidationTest::testDateDdMMMMyyyy
func TestDateDdMMMMyyyy(t *testing.T) {
	validate := func(v any) bool { return Date(v, "dMy") }
	checkAll(t, "Date", validate, true,
		"01 January 0001", "27 December 2006", "27 Dec 2006")
	checkAll(t, "Date", validate, false,
		"2006 Dec 27", "2006 December 27")

}

// February 29 must be accepted only when the submitted year is a leap year.
// Ports: Validation/ValidationTest::testDateDdMMMMyyyyLeapYear
func TestDateDdMMMMyyyyLeapYear(t *testing.T) {
	validate := func(v any) bool { return Date(v, "dMy") }
	checkAll(t, "Date", validate, true,
		"29 February 0004", "29 February 2004")
	checkAll(t, "Date", validate, false,
		"29 February 2006")

}

// Written English dates allow an optional comma after the day.
// Ports: Validation/ValidationTest::testDateMmmmDdyyyy
func TestDateMmmmDdyyyy(t *testing.T) {
	validate := func(v any) bool { return Date(v, "Mdy") }
	checkAll(t, "Date", validate, true,
		"January 01, 0001", "December 27, 2006", "Dec 27, 2006", "December 27 2006",
		"Dec 27 2006", "Sep 12, 2011")
	checkAll(t, "Date", validate, false,
		"27 Dec 2006", "2006 December 27")

}

// February 29 must be accepted only when the submitted year is a leap year.
// Ports: Validation/ValidationTest::testDateMmmmDdyyyyLeapYear
func TestDateMmmmDdyyyyLeapYear(t *testing.T) {
	validate := func(v any) bool { return Date(v, "Mdy") }
	checkAll(t, "Date", validate, true,
		"February 29, 0004", "February 29, 2004", "Feb 29, 2004", "February 29 2004",
		"Feb 29 2004")
	checkAll(t, "Date", validate, false,
		"February 29, 2006")

}

// Month-only forms can send a full or abbreviated English month name.
// Ports: Validation/ValidationTest::testDateMy
func TestDateMy(t *testing.T) {
	validate := func(v any) bool { return Date(v, "My") }
	checkAll(t, "Date", validate, true,
		"January 0001", "December 2006", "Dec 2006", "December/2006",
		"Dec/2006")

}

// Month and year forms accept supported separators in month-first order.
// Ports: Validation/ValidationTest::testDateMyNumeric
func TestDateMyNumeric(t *testing.T) {
	validate := func(v any) bool { return Date(v, "my") }
	checkAll(t, "Date", validate, true,
		"01/0001", "01/2006", "12-2006", "12.2006",
		"12 2006", "01/06", "12-06", "12.06",
		"12 06")
	checkAll(t, "Date", validate, false,
		"13 06", "13 2006")

}

// Year and month forms enforce month bounds and reject leftover text.
// Ports: Validation/ValidationTest::testDateYmNumeric
func TestDateYmNumeric(t *testing.T) {
	validate := func(v any) bool { return Date(v, "ym") }
	checkAll(t, "Date", validate, true,
		"0001/01", "2006/12", "2006-12", "2006-12",
		"2006 12", "2006 12", "1900-01", "2153-01",
		"06/12", "06-12", "06-12", "06 12")
	checkAll(t, "Date", validate, false,
		"2006/12 ", "2006/12/", "06/12 ", "06/13 ")

}

// Standalone year inputs require four digits in the supported range.
// Ports: Validation/ValidationTest::testDateY
func TestDateY(t *testing.T) {
	validate := func(v any) bool { return Date(v, "y") }
	checkAll(t, "Date", validate, true,
		"0001", "1900", "1984", "2006",
		"2008", "2013", "2104", "1899")
	checkAll(t, "Date", validate, false,
		"20009", "0000", " 2012", "3000")

}

// Form timestamps preserve am/pm notation, including a comma after the date.
// Ports: Validation/ValidationTest::testDateTimeWithMeriadian
func TestDateTimeWithMeriadian(t *testing.T) {
	validate := func(v any) bool { return DateTime(v, "dmy") }
	checkAll(t, "DateTime", validate, true,
		"10/04/2007 1:50 AM", "12/04/2017 1:38 PM", "10/04/2007 1:50 am", "12/04/2017 1:38 pm",
		"12/04/2017 1:38pm", "12/04/2017 1:38AM", "12/04/2017, 1:38AM", "28/10/2015, 3:21 PM")
	checkAll(t, "DateTime", validate, false,
		"12/04/2017 58:38AM")

}

// A T separator works with explicit field orders and both clock notations.
// Ports: Validation/ValidationTest::testDateTimeISO
func TestDateTimeISO(t *testing.T) {
	cases := []struct {
		v       string
		formats []string
		want    bool
	}{
		{"2007/10/04T01:50", nil, true},
		{"2017/12/04T15:38", nil, true},
		{"04.12.2017T15:38", []string{"dmy"}, true},
		{"24-02-2019T2:38am", []string{"dmy"}, true},
		{"2007/10/04T1:50", nil, false},
		{"2007/10/04T58:38", nil, false},
	}
	for _, c := range cases {
		if got := DateTime(c.v, c.formats...); got != c.want {
			t.Errorf("DateTime(%q, %v) = %v, want %v", c.v, c.formats, got, c.want)
		}
	}
}

// A timestamp requires both a valid calendar date and a valid clock reading.
// Ports: Validation/ValidationTest::testDatetime
func TestDatetime(t *testing.T) {
	validate := func(v any) bool { return DateTime(v, "dmy") }
	checkAll(t, "DateTime", validate, true,
		"27-12-2006 01:00", "27-12-2006 01:00", "27.12.2006 1:00pm", "27/12/2006 1:00pm")
	checkAll(t, "DateTime", validate, false,
		"27-12-2006 1:00", "27.12.2006 13:00pm", "27/12/2006 9:00", "27 12 2006 1:00pm",
		"27 12 2006 24:00", "00-00-0000 1:00pm", "00.00.0000 1:00pm", "00/00/0000 1:00pm",
		"00 00 0000 1:00pm", "31-11-2006 1:00pm", "31.11.2006 1:00pm", "31/11/2006 1:00pm",
		"31 11 2006 1:00pm")

}

// Ambiguous forms may accept multiple explicit field orders.
// Ports: Validation/ValidationTest::testDateMultiple
func TestDateMultiple(t *testing.T) {
	validate := func(v any) bool { return Date(v, "ymd", "dmy") }
	checkAll(t, "Date", validate, true, "2011-12-31", "31-12-2011")
}

// A custom date pattern replaces the date format when validating text.
// Ports: Validation/ValidationTest::testDateCustomRegx
func TestDateCustomRegx(t *testing.T) {
	pattern := regexp.MustCompile(`^(19|20)[0-9]{2}[- /.](0[1-9]|1[012])[- /.](0[1-9]|[12][0-9]|3[01])$`)
	validate := func(v any) bool { return DateMatching(v, pattern) }
	checkAll(t, "DateMatching", validate, true, "2006-12-27")
	checkAll(t, "DateMatching", validate, false, "12-27-2006")
}

// ISO syntax accepts reduced precision and week dates, while a datetime requires both a calendar date and a clock.
// Ports: Validation/ValidationTest::testDateTimeISO8601
func TestDateTimeISO8601(t *testing.T) {
	validateDateTime := func(v any) bool { return DateTime(v, DateTimeISO8601) }
	checkAll(t, "iso8601", ISO8601, true,
		"2007",
		"2007-12",
		"2009W511",
		"2007-12-26",
		"2007-12-26T15:20+02:00",
		"2007-12-26T15:20:39+02:00",
		"2007-12-26T15:20:39.59+02:00")
	checkAll(t, "iso8601", ISO8601, false,
		"2009-",
		"2009M511",
		"2009-05-19T14a39r",
		"2010-02-18T16:23.33.600")
	checkAll(t, "datetime", validateDateTime, true,
		"2007-12-26T15:20+02:00",
		"2007-12-26T15:20:39+02:00",
		"2007-12-26T15:20:39.59+02:00")
	checkAll(t, "datetime", validateDateTime, false,
		"2007",
		"2007-12",
		"2009W511",
		"2007-12-26",
		"2009-W21-2T01:22")
}

// Named form components determine field order independently of the expected text format.
// Ports: Validation/ValidationTest::testDateArray
func TestDateArray(t *testing.T) {
	fields := map[string]any{"year": 2014, "month": 2, "day": 14}
	cases := []struct {
		v       map[string]any
		formats []string
		want    bool
	}{
		{fields, nil, true},
		{map[string]any{"year": "farts", "month": "derp", "day": "farts"}, nil, false},
		{fields, []string{"mdy"}, true},
	}
	for _, c := range cases {
		if got := Date(c.v, c.formats...); got != c.want {
			t.Errorf("Date(%v,%v) = %v, want %v", c.v, c.formats, got, c.want)
		}
	}
}

// Named form fields can contain numeric strings, a meridian and fractions up to microsecond precision.
// Ports: Validation/ValidationTest::testDateTimeArray
func TestDateTimeArray(t *testing.T) {
	morning := map[string]any{"year": 2014, "month": 2, "day": 14, "hour": 1, "minute": 14, "second": 15, "meridian": "am"}
	cases := []struct {
		v       map[string]any
		formats []string
		want    bool
	}{
		{map[string]any{"year": 2014, "month": "02", "day": "14", "hour": "12", "minute": "14", "second": "15", "microsecond": "123456", "meridian": "pm"}, nil, true},
		{map[string]any{"year": 2014, "month": 2, "day": 14, "hour": 13, "minute": 14, "second": 15}, nil, true},
		{morning, nil, true}, {morning, []string{"mdy"}, true},
		{map[string]any{"year": 2014, "month": "02", "day": "14", "hour": "00", "minute": "00", "second": "00", "microsecond": "1234567"}, nil, false},
		{map[string]any{"year": "2014", "month": "02", "day": "14", "hour": "farts", "minute": "farts"}, nil, false},
	}
	for _, c := range cases {
		if got := DateTime(c.v, c.formats...); got != c.want {
			t.Errorf("DateTime(%v,%v) = %v, want %v", c.v, c.formats, got, c.want)
		}
	}
}

// A 24-hour clock needs a two-digit hour and minutes, while a meridian makes bare hours unambiguous.
// Ports: Validation/ValidationTest::testTime
func TestTime(t *testing.T) {
	checkAll(t, "Time", Time, true, "00:00", "23:59", "12:00", "12:01", "12:01am", "12:01pm", "1pm", "1 pm", "1 PM", "01:00", "1:00pm", civilValue("20:22:23"))
	checkAll(t, "Time", Time, false, "1:00", "13:00pm", "9:00", "00", "0", "09", "9", "10", "23", "24:00")
}

// Form clock fields support either a 24-hour clock or a meridian.
// Ports: Validation/ValidationTest::testTimeArray
func TestTimeArray(t *testing.T) {
	checkAll(t, "Time", Time, true,
		map[string]any{"hour": 13, "minute": 14, "second": 15},
		map[string]any{"hour": 1, "minute": 14, "second": 15, "meridian": "am"},
		map[string]any{"hour": 12, "minute": 14, "second": 15, "meridian": "pm"})
	checkAll(t, "Time", Time, false, map[string]any{"hour": "farts", "minute": "farts"}, map[string]any{})
}

// Typed timestamps can be reused across temporal rules, while a civil date has no clock.
// Ports: Validation/ValidationTest::testDateTimeObject
func TestDateTimeObject(t *testing.T) {
	stamp := time.Date(2024, 2, 29, 12, 0, 0, 0, time.UTC)
	cakeDT := i18n.DateTimeFromTime(stamp)
	cakeDate := i18n.DateFromYMD(2024, time.February, 29)
	cases := []struct {
		input                            any
		date, clock, datetime, localized bool
	}{
		{stamp, true, true, true, true}, {&stamp, true, true, true, true},
		{cakeDT, true, true, true, true}, {&cakeDT, true, true, true, true},
		{struct{}{}, false, false, false, false},
		{civilValue("2024-02-29"), true, false, false, false},
		{cakeDate, true, false, false, false},
	}
	for _, c := range cases {
		if Date(c.input) != c.date || Time(c.input) != c.clock || DateTime(c.input) != c.datetime || LocalizedTime(c.input) != c.localized {
			t.Errorf("wrong temporal classification for %#v", c.input)
		}
	}
}

// A boolean form value cannot represent a timestamp in any format.
// Ports: Validation/ValidationTest::testDateTimeBoolean
func TestDateTimeBoolean(t *testing.T) {
	if Date(true) || Time(true) || DateTime(true) || LocalizedTime(true) {
		t.Error("a boolean passed a temporal rule")
	}
}

// LocalizedTime parses date, time, and datetime strings according to the active i18n locale.
// Ports: Validation/ValidationTest::testLocalizedTime
func TestLocalizedTime(t *testing.T) {
	origLocale := i18n.GetLocale()
	t.Cleanup(func() {
		i18n.SetLocale(origLocale)
	})

	if !LocalizedTime(i18n.TimeFromHMS(12, 0, 0, 0)) {
		t.Error("i18n.Time should pass LocalizedTime")
	}
	if !LocalizedTime(civilValue("18:40:00")) {
		t.Error("civil clock value should pass LocalizedTime")
	}

	for _, bad := range []any{"", "invalid", 1, []string{"an array"}} {
		if LocalizedTime(bad, "date") {
			t.Errorf("LocalizedTime(%#v, date) = true, want false", bad)
		}
	}

	// English (US)
	i18n.SetLocale("en_US")
	for _, tc := range []struct {
		input string
		kind  string
		want  bool
	}{
		{"12/31/2006", "date", true},
		{"6.40pm", "time", true},
		{"12/31/2006 6.40pm", "datetime", true},
		{"December 31, 2006", "date", true},
		{"31. Dezember 2006", "date", false},
		{"18:40", "time", false},
	} {
		if got := LocalizedTime(tc.input, tc.kind); got != tc.want {
			t.Errorf("en_US LocalizedTime(%q, %q) = %t, want %t", tc.input, tc.kind, got, tc.want)
		}
	}

	// German
	i18n.SetLocale("de_DE")
	for _, tc := range []struct {
		input string
		kind  string
		want  bool
	}{
		{"31.12.2006", "date", true},
		{"31. Dezember 2006", "date", true},
		{"18:40", "time", true},
		{"December 31, 2006", "date", false},
	} {
		if got := LocalizedTime(tc.input, tc.kind); got != tc.want {
			t.Errorf("de_DE LocalizedTime(%q, %q) = %t, want %t", tc.input, tc.kind, got, tc.want)
		}
	}

	// Russian
	i18n.SetLocale("ru_RU")
	if !LocalizedTime("31 декабря 2006", "date") {
		t.Error("ru_RU LocalizedTime(31 декабря 2006, date) = false, want true")
	}
	if LocalizedTime("December 31, 2006", "date") {
		t.Error("ru_RU LocalizedTime(December 31, 2006, date) = true, want false")
	}
}
