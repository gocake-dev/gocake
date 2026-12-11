package i18n_test

import (
	"errors"
	"math"
	"regexp"
	"testing"

	"github.com/gocake-dev/gocake/i18n"
)

// Ports: I18n/NumberTest::testFormat, I18n/NumberTest::testPrecisionLocalized, I18n/NumberTest::testFormatDelta
// Verifies locale decimal formatting, negative-zero preservation, rounding modes, precision, and delta sign prefixes.
func TestNumberFormatPrecisionAndDelta(t *testing.T) {
	resetI18nState(t)

	if got := i18n.FormatNumber("100100100"); got != "100,100,100" {
		t.Fatalf("got %q", got)
	}
	if got := i18n.FormatNumber("100100100", i18n.WithBefore("#")); got != "#100,100,100" {
		t.Fatalf("got %q", got)
	}
	if got := i18n.FormatNumber("100100100", i18n.WithPlaces(3)); got != "100,100,100.000" {
		t.Fatalf("got %q", got)
	}
	if got := i18n.FormatNumber("100100100", i18n.WithNumberLocale("es_VE")); got != "100.100.100" {
		t.Fatalf("got %q", got)
	}
	if got := i18n.FormatNumber(0.00001, i18n.WithPlaces(1), i18n.WithBefore("$")); got != "$0.0" {
		t.Fatalf("got %q", got)
	}
	if got := i18n.FormatNumber(-0.00001, i18n.WithPlaces(1), i18n.WithBefore("$")); got != "$-0.0" {
		t.Fatalf("got %q", got)
	}
	if got := i18n.FormatNumber(1.23, i18n.WithNumberLocale("fr_FR"), i18n.WithAfter(" €")); got != "1,23 €" {
		t.Fatalf("got %q", got)
	}
	if got := i18n.FormatNumber(1.665, i18n.WithNumberLocale("cs_CZ"), i18n.WithPrecision(2)); got != "1,66" {
		t.Fatalf("half-even got %q, want 1,66", got)
	}
	if got := i18n.FormatNumber(1.665, i18n.WithNumberLocale("cs_CZ"), i18n.WithPrecision(2), i18n.WithRoundingMode(i18n.RoundHalfUp)); got != "1,67" {
		t.Fatalf("half-up got %q, want 1,67", got)
	}

	// Precision localized.
	i18n.SetLocale("fr_FR")
	if got := i18n.Precision(1.234, 3); got != "1,234" {
		t.Fatalf("Precision fr_FR got %q", got)
	}
	i18n.SetLocale("en_US")

	// FormatDelta.
	deltaCases := []struct {
		val  any
		opts []i18n.NumberOption
		want string
	}{
		{"100100100", []i18n.NumberOption{i18n.WithPlaces(0)}, "+100,100,100"},
		{"100100100", []i18n.NumberOption{i18n.WithBefore(""), i18n.WithAfter("")}, "+100,100,100"},
		{"100100100", []i18n.NumberOption{i18n.WithBefore("["), i18n.WithAfter("]")}, "[+100,100,100]"},
		{-100100100, []i18n.NumberOption{i18n.WithBefore("["), i18n.WithAfter("]")}, "[-100,100,100]"},
		{-100100100, []i18n.NumberOption{i18n.WithBefore("[ "), i18n.WithAfter(" ]")}, "[ -100,100,100 ]"},
		{0, []i18n.NumberOption{i18n.WithPlaces(1), i18n.WithBefore("["), i18n.WithAfter("]")}, "[0.0]"},
		{0.0001, []i18n.NumberOption{i18n.WithPlaces(1), i18n.WithBefore("["), i18n.WithAfter("]")}, "[0.0]"},
		{9876.1234, []i18n.NumberOption{i18n.WithPlaces(1), i18n.WithNumberLocale("de_DE")}, "+9.876,1"},
	}
	for _, tc := range deltaCases {
		if got := i18n.FormatDelta(tc.val, tc.opts...); got != tc.want {
			t.Errorf("FormatDelta(%v) = %q, want %q", tc.val, got, tc.want)
		}
	}
}

// Ports: I18n/NumberTest::testParseFloat, I18n/NumberTest::testParseFloatReturnsNullOnFailure
// Verifies locale-aware float and int parsing handles locale separators and rejects invalid strings with ErrParse.
func TestNumberParseFloatAndInt(t *testing.T) {
	resetI18nState(t)

	i18n.SetLocale("de_DE")
	got, err := i18n.ParseFloat("1.234.567,891")
	if err != nil || math.Abs(got-1234567.891) > 1e-9 {
		t.Fatalf("de_DE ParseFloat = %v, %v", got, err)
	}

	i18n.SetLocale("pt_BR")
	got, err = i18n.ParseFloat("1.234,37")
	if err != nil || math.Abs(got-1234.37) > 1e-9 {
		t.Fatalf("pt_BR ParseFloat = %v, %v", got, err)
	}
	got, err = i18n.ParseFloat("1,234.37", i18n.WithNumberLocale("en_US"))
	if err != nil || math.Abs(got-1234.37) > 1e-9 {
		t.Fatalf("en_US ParseFloat = %v, %v", got, err)
	}

	// Failure cases.
	i18n.SetLocale("en_US")
	for _, bad := range []string{"abc", "invalid", ""} {
		if _, err := i18n.ParseFloat(bad); !errors.Is(err, i18n.ErrParse) {
			t.Errorf("ParseFloat(%q) err = %v, want ErrParse", bad, err)
		}
	}

	// Exported helpers for database and validation.
	n, err := i18n.ParseLocalizedInt("1.234.567", "de_DE")
	if err != nil || n != 1234567 {
		t.Fatalf("ParseLocalizedInt de_DE = %d, %v", n, err)
	}
	if _, err := i18n.ParseLocalizedInt("12,34", "de_DE"); !errors.Is(err, i18n.ErrParse) {
		t.Fatalf("expected ErrParse for fractional int, got %v", err)
	}
	dec, grp := i18n.DecimalSeparators("de_DE")
	if dec != "," || grp != "." {
		t.Fatalf("DecimalSeparators(de_DE) = (%q, %q), want (',', '.')", dec, grp)
	}
}

// Ports: I18n/NumberTest::testCurrency, I18n/NumberTest::testCurrencyWithFractionAndPlaces, I18n/NumberTest::testCurrencyCentsNegative, I18n/NumberTest::testCurrencyZero, I18n/NumberTest::testCurrencyOptions, I18n/NumberTest::testCurrencyIntlCode
// Verifies currency formatting across locales, custom ICU patterns, fractional minor units, negative cents, before/after options, and ISO codes.
func TestNumberCurrency(t *testing.T) {
	resetI18nState(t)

	exactCases := []struct {
		val  any
		cur  string
		opts []i18n.NumberOption
		want string
	}{
		{"100100100", "", nil, "$100,100,100.00"},
		{"100100100", "USD", nil, "$100,100,100.00"},
		{"100100100", "EUR", nil, "€100,100,100.00"},
		{"100100100", "EUR", []i18n.NumberOption{i18n.WithNumberLocale("de_DE")}, "100.100.100,00\u00a0€"},
		{"100100100", "USD", []i18n.NumberOption{i18n.WithNumberLocale("de_DE")}, "100.100.100,00\u00a0$"},
		{"100100100", "USD", []i18n.NumberOption{i18n.WithNumberLocale("en_US")}, "$100,100,100.00"},
		{"100100100", "USD", []i18n.NumberOption{i18n.WithNumberLocale("en_CA")}, "US$100,100,100.00"},
		{"100100100", "INR", []i18n.NumberOption{i18n.WithNumberLocale("en_IN"), i18n.WithPattern("Rs'.' #,##,###")}, "Rs. 10,01,00,100"},
		{"100100100", "GBP", nil, "£100,100,100.00"},
		{"100100100", "GBP", []i18n.NumberOption{i18n.WithNumberLocale("da_DK")}, "100.100.100,00\u00a0£"},
		{0.5, "USD", []i18n.NumberOption{i18n.WithNumberLocale("en_US"), i18n.WithFractionSymbol("c")}, "50c"},
		{0.2, "USD", []i18n.NumberOption{i18n.WithFractionSymbol(" cents")}, "20 cents"},
		{0.2, "", []i18n.NumberOption{i18n.WithFractionSymbol("cents "), i18n.WithFractionPosition("before")}, "cents 20"},
		{0.2, "EUR", nil, "€0.20"},
		{0.5, "", []i18n.NumberOption{i18n.WithFractionSymbol(""), i18n.WithFractionPosition("before")}, "$0.50"},
		{0, "GBP", nil, "£0.00"},
		{0, "GBP", []i18n.NumberOption{i18n.WithPattern("¤#,###.00;¤-#,###.00")}, "£.00"},
		{0, "GBP", []i18n.NumberOption{i18n.WithPattern("¤#,##0.00;¤-#,##0.00")}, "£0.00"},
		{0.00000, "GBP", nil, "£0.00"},
		{"0.00000", "GBP", nil, "£0.00"},
		{"22.389", "CAD", nil, "CA$22.39"},
		// Fraction and places.
		{"1.23", "EUR", []i18n.NumberOption{i18n.WithNumberLocale("de_DE"), i18n.WithPlaces(3)}, "1,230\u00a0€"},
		{"1.665", "CZK", []i18n.NumberOption{i18n.WithNumberLocale("cs_CZ"), i18n.WithPlaces(2)}, "1,66\u00a0Kč"},
		{"1.665", "CZK", []i18n.NumberOption{i18n.WithNumberLocale("cs_CZ"), i18n.WithPlaces(2), i18n.WithRoundingMode(i18n.RoundHalfUp)}, "1,67\u00a0Kč"},
		{"0.23", "GBP", []i18n.NumberOption{i18n.WithPlaces(3), i18n.WithFractionSymbol("p")}, "23p"},
		{"0.001", "GBP", []i18n.NumberOption{i18n.WithPlaces(3), i18n.WithFractionSymbol("p")}, "0p"},
		{"1.23", "EUR", []i18n.NumberOption{i18n.WithNumberLocale("de_DE"), i18n.WithPrecision(1)}, "1,2\u00a0€"},
		// Negative cents.
		{"-0.99", "EUR", []i18n.NumberOption{i18n.WithNumberLocale("de_DE")}, "-0,99\u00a0€"},
		{"-0.99", "USD", []i18n.NumberOption{i18n.WithFractionSymbol("c")}, "-99c"},
		// Zero.
		{"0", "USD", nil, "$0.00"},
		{"0", "EUR", []i18n.NumberOption{i18n.WithNumberLocale("fr_FR")}, "0,00\u00a0€"},
		{0, "USD", []i18n.NumberOption{i18n.WithZero("free")}, "free"},
		// Before / after options.
		{"1234567.89", "", []i18n.NumberOption{i18n.WithBefore("Total: ")}, "Total: $1,234,567.89"},
		{"1234567.89", "", []i18n.NumberOption{i18n.WithAfter(" in Total")}, "$1,234,567.89 in Total"},
		// Intl code.
		{"123", "USD", []i18n.NumberOption{i18n.WithUseIntlCode(true)}, "USD 123.00"},
		{"123", "EUR", []i18n.NumberOption{i18n.WithUseIntlCode(true)}, "EUR 123.00"},
		{"123", "EUR", []i18n.NumberOption{i18n.WithUseIntlCode(true), i18n.WithNumberLocale("da_DK")}, "123,00\u00a0EUR"},
	}

	for _, tc := range exactCases {
		if got := i18n.Currency(tc.val, tc.cur, tc.opts...); got != tc.want {
			t.Errorf("Currency(%v, %q) = %q, want %q", tc.val, tc.cur, got, tc.want)
		}
	}

	// French custom patterns with locale grouping spaces.
	fr1 := i18n.Currency("100100100", "EUR", i18n.WithNumberLocale("fr_FR"), i18n.WithPattern("EUR #,###.00"))
	if !regexp.MustCompile(`^EUR\W+100\W+100\W+100,00$`).MatchString(fr1) {
		t.Fatalf("fr pattern 1 = %q", fr1)
	}
	fr2 := i18n.Currency("100100100", "EUR", i18n.WithNumberLocale("fr_FR"), i18n.WithPattern("#,###.00 ¤¤"))
	if !regexp.MustCompile(`^100\W+100\W+100,00\W+EUR$`).MatchString(fr2) {
		t.Fatalf("fr pattern 2 = %q", fr2)
	}
	fr3 := i18n.Currency(-1235.03, "EUR", i18n.WithNumberLocale("fr_FR"), i18n.WithPattern("#,###.00;(¤#,###.00)"))
	if !regexp.MustCompile(`^\(€1\W+235,03\)$`).MatchString(fr3) {
		t.Fatalf("fr pattern 3 = %q", fr3)
	}
}

// Ports: I18n/NumberTest::testGetDefaultCurrency, I18n/NumberTest::testSetDefaultCurrency, I18n/NumberTest::testGetDefaultCurrencyFormat, I18n/NumberTest::testSetDefaultCurrencyFormat, I18n/NumberTest::testConfig, I18n/NumberTest::testResetFormatters
// Verifies default currency derivation, accounting format selection, and per-locale formatter config registration/reset.
func TestNumberDefaultsAndConfig(t *testing.T) {
	resetI18nState(t)

	if got := i18n.DefaultCurrency(); got != "USD" {
		t.Fatalf("DefaultCurrency = %q, want USD", got)
	}
	i18n.SetDefaultCurrency("")
	i18n.SetLocale("es_ES")
	if got := i18n.DefaultCurrency(); got != "EUR" {
		t.Fatalf("es_ES DefaultCurrency = %q, want EUR", got)
	}
	i18n.SetDefaultCurrency("JPY")
	if got := i18n.DefaultCurrency(); got != "JPY" {
		t.Fatalf("override DefaultCurrency = %q, want JPY", got)
	}

	i18n.SetLocale("en_US")
	i18n.SetDefaultCurrency("")
	if got := i18n.DefaultCurrencyFormat(); got != i18n.FormatCurrency {
		t.Fatalf("DefaultCurrencyFormat = %q", got)
	}
	i18n.SetDefaultCurrencyFormat(i18n.FormatCurrencyAccounting)
	if got := i18n.DefaultCurrencyFormat(); got != i18n.FormatCurrencyAccounting {
		t.Fatalf("accounting format = %q", got)
	}
	if got := i18n.Currency(-123.45, ""); got != "($123.45)" {
		t.Fatalf("accounting currency = %q, want ($123.45)", got)
	}
	i18n.SetDefaultCurrencyFormat("")

	// Config & ResetFormatters.
	if got := i18n.Currency(150000, "USD", i18n.WithNumberLocale("en_US")); got != "$150,000.00" {
		t.Fatalf("before config = %q", got)
	}
	i18n.ConfigNumberFormat("en_US", i18n.NumberTypeCurrency, i18n.WithPattern("¤ #,##,##0"))
	if got := i18n.Currency(150000, "USD", i18n.WithNumberLocale("en_US")); got != "$ 1,50,000" {
		t.Fatalf("after config = %q, want '$ 1,50,000'", got)
	}
	i18n.ResetNumberFormatters()
	if got := i18n.Currency(150000, "USD", i18n.WithNumberLocale("en_US")); got != "$150,000.00" {
		t.Fatalf("after reset = %q", got)
	}
}

// Ports: I18n/NumberTest::testToPercentage, I18n/NumberTest::testToReadableSize, I18n/NumberTest::testReadableSizeLocalized, I18n/NumberTest::testOrdinal
// Verifies percentages, SI/IEC readable sizes (localized), and locale-aware ordinal formatting.
func TestNumberPercentageReadableSizeAndOrdinal(t *testing.T) {
	resetI18nState(t)

	pctCases := []struct {
		val  any
		prec int
		opts []i18n.NumberOption
		want string
	}{
		{45, 0, nil, "45%"},
		{45, 2, nil, "45.00%"},
		{0, 0, nil, "0%"},
		{0, 4, nil, "0.0000%"},
		{45, 0, []i18n.NumberOption{i18n.WithMultiply(false)}, "45%"},
		{0.456, 0, []i18n.NumberOption{i18n.WithMultiply(true)}, "46%"},
		{0.456, 2, []i18n.NumberOption{i18n.WithMultiply(true)}, "45.60%"},
		{0.456, 2, []i18n.NumberOption{i18n.WithNumberLocale("de-DE"), i18n.WithMultiply(true)}, "45,60\u00a0%"},
		{13, 0, []i18n.NumberOption{i18n.WithNumberLocale("fi_FI")}, "13\u00a0%"},
		{0.13, 0, []i18n.NumberOption{i18n.WithNumberLocale("fi_FI"), i18n.WithMultiply(true)}, "13\u00a0%"},
		{"0.13", 0, []i18n.NumberOption{i18n.WithNumberLocale("fi_FI"), i18n.WithMultiply(true)}, "13\u00a0%"},
	}
	for _, tc := range pctCases {
		if got := i18n.ToPercentage(tc.val, tc.prec, tc.opts...); got != tc.want {
			t.Errorf("ToPercentage(%v, %d) = %q, want %q", tc.val, tc.prec, got, tc.want)
		}
	}

	// SI readable sizes.
	siCases := []struct {
		size any
		want string
	}{
		{0, "0 Bytes"},
		{1, "1 Byte"},
		{45, "45 Bytes"},
		{1000, "1 KB"},
		{1024, "1.02 KB"},
		{1024 + 123, "1.15 KB"},
		{1024 * 512, "524.29 KB"},
		{1024*1024 - 1, "1.05 MB"},
		{512.05 * 1024 * 1024, "536.92 MB"},
		{1024*1024*1024 - 1, "1.07 GB"},
		{1024 * 1024 * 1024 * 512, "549.76 GB"},
		{math.Pow(1024, 4) - 1, "1.1 TB"},
		{math.Pow(1024, 4) * 512, "562.95 TB"},
		{math.Pow(1024, 5) - 1, "1,125.9 TB"},
		{math.Pow(1024, 6), "1,152,921.5 TB"},
	}
	for _, tc := range siCases {
		if got := i18n.ToReadableSize(tc.size); got != tc.want {
			t.Errorf("ToReadableSize SI(%v) = %q, want %q", tc.size, got, tc.want)
		}
	}

	// IEC readable sizes.
	i18n.SetUseIECUnits(true)
	iecCases := []struct {
		size any
		want string
	}{
		{0, "0 Bytes"},
		{1, "1 Byte"},
		{45, "45 Bytes"},
		{1023, "1,023 Bytes"},
		{1024, "1 KiB"},
		{1024 + 123, "1.12 KiB"},
		{1024 * 512, "512 KiB"},
		{1024*1024 - 1, "1 MiB"},
		{512.05 * 1024 * 1024, "512.05 MiB"},
		{1024*1024*1024 - 1, "1 GiB"},
		{1024 * 1024 * 1024 * 512, "512 GiB"},
		{math.Pow(1024, 4) - 1, "1 TiB"},
		{math.Pow(1024, 4) * 512, "512 TiB"},
		{math.Pow(1024, 5) - 1, "1,024 TiB"},
		{math.Pow(1024, 6), "1,048,576 TiB"},
	}
	for _, tc := range iecCases {
		if got := i18n.ToReadableSize(tc.size); got != tc.want {
			t.Errorf("ToReadableSize IEC(%v) = %q, want %q", tc.size, got, tc.want)
		}
	}

	// Localized readable size (fr_FR).
	i18n.SetLocale("fr_FR")
	i18n.SetUseIECUnits(false)
	if got := i18n.ToReadableSize(1321205); got != "1,32 MB" {
		t.Fatalf("fr SI 1321205 = %q", got)
	}
	if got := i18n.ToReadableSize(512.05 * 1024 * 1024 * 1024); got != "549,81 GB" {
		t.Fatalf("fr SI 512.05G = %q", got)
	}
	i18n.SetUseIECUnits(true)
	if got := i18n.ToReadableSize(1321205); got != "1,26 MiB" {
		t.Fatalf("fr IEC 1321205 = %q", got)
	}
	if got := i18n.ToReadableSize(512.05 * 1024 * 1024 * 1024); got != "512,05 GiB" {
		t.Fatalf("fr IEC 512.05G = %q", got)
	}

	// Ordinals.
	i18n.SetLocale("en_US")
	if got := i18n.Ordinal(1); got != "1st" {
		t.Fatalf("Ordinal(1) = %q", got)
	}
	if got := i18n.Ordinal(2); got != "2nd" {
		t.Fatalf("Ordinal(2) = %q", got)
	}
	if got := i18n.Ordinal(2, i18n.WithNumberLocale("fr_FR")); got != "2e" {
		t.Fatalf("Ordinal(2, fr_FR) = %q", got)
	}
	if got := i18n.Ordinal(3); got != "3rd" {
		t.Fatalf("Ordinal(3) = %q", got)
	}
	if got := i18n.Ordinal(4); got != "4th" {
		t.Fatalf("Ordinal(4) = %q", got)
	}
	i18n.SetLocale("fr_FR")
	if got := i18n.Ordinal(1); got != "1er" {
		t.Fatalf("Ordinal(1) fr = %q", got)
	}
	if got := i18n.Ordinal(2); got != "2e" {
		t.Fatalf("Ordinal(2) fr = %q", got)
	}
}
