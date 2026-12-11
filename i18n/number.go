package i18n

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/text/currency"
	"golang.org/x/text/feature/plural"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
	"golang.org/x/text/number"
)

// NumberType identifies the formatting style for Number operations, matching
// ICU / PHP NumberFormatter constants.
type NumberType int

const (
	// NumberTypeDecimal formats standard decimal numbers.
	NumberTypeDecimal NumberType = 1
	// NumberTypeCurrency formats standard currency values.
	NumberTypeCurrency NumberType = 2
	// NumberTypePercent formats percentage values.
	NumberTypePercent NumberType = 3
	// NumberTypeOrdinal formats ordinal numbers (1st, 2nd, 1er, 2e).
	NumberTypeOrdinal NumberType = 6
	// NumberTypeCurrencyAccounting formats accounting currency values (e.g. ($123.45)).
	NumberTypeCurrencyAccounting NumberType = 12
)

// Currency format constants matching CakePHP's Number::FORMAT_CURRENCY*.
const (
	FormatCurrency           = "currency"
	FormatCurrencyAccounting = "currency_accounting"
)

// RoundingMode controls decimal rounding in Number formatting.
type RoundingMode int

const (
	// RoundHalfEven rounds ties to the nearest even digit (ICU default).
	RoundHalfEven RoundingMode = iota
	// RoundHalfUp rounds ties away from zero.
	RoundHalfUp
	// RoundHalfDown rounds ties toward zero.
	RoundHalfDown
	// RoundUp rounds away from zero.
	RoundUp
	// RoundDown truncates toward zero.
	RoundDown
	// RoundCeiling rounds toward positive infinity.
	RoundCeiling
	// RoundFloor rounds toward negative infinity.
	RoundFloor
)

// NumberOptions configures Number formatting and parsing calls.
type NumberOptions struct {
	Locale           string
	Type             NumberType
	TypeName         string
	Places           *int
	Precision        *int
	RoundingMode     *RoundingMode
	Pattern          string
	UseIntlCode      bool
	Before           string
	After            string
	Multiply         bool
	Zero             *string
	FractionSymbol   string
	FractionDisabled bool
	FractionPosition string
}

// NumberOption mutates NumberOptions.
type NumberOption func(*NumberOptions)

// WithNumberLocale overrides the locale used for number formatting or parsing.
func WithNumberLocale(locale string) NumberOption {
	return func(o *NumberOptions) { o.Locale = locale }
}

// WithPlaces sets the minimum number of fraction digits.
func WithPlaces(places int) NumberOption {
	return func(o *NumberOptions) { o.Places = &places }
}

// WithPrecision sets the maximum number of fraction digits.
func WithPrecision(precision int) NumberOption {
	return func(o *NumberOptions) { o.Precision = &precision }
}

// WithRoundingMode sets the decimal rounding mode.
func WithRoundingMode(mode RoundingMode) NumberOption {
	return func(o *NumberOptions) { o.RoundingMode = &mode }
}

// WithPattern sets a custom ICU decimal/currency pattern.
func WithPattern(pattern string) NumberOption {
	return func(o *NumberOptions) { o.Pattern = pattern }
}

// WithBefore sets a prefix prepended to the formatted number.
func WithBefore(before string) NumberOption {
	return func(o *NumberOptions) { o.Before = before }
}

// WithAfter sets a suffix appended to the formatted number.
func WithAfter(after string) NumberOption {
	return func(o *NumberOptions) { o.After = after }
}

// WithNumberType sets the NumberType (decimal, currency, percent, ordinal, accounting).
func WithNumberType(t NumberType) NumberOption {
	return func(o *NumberOptions) { o.Type = t }
}

// WithUseIntlCode formats currency using its ISO 4217 code instead of symbol.
func WithUseIntlCode(use bool) NumberOption {
	return func(o *NumberOptions) { o.UseIntlCode = use }
}

// WithMultiply multiplies percentage inputs by 100 (e.g. 0.456 -> 45.60%).
func WithMultiply(multiply bool) NumberOption {
	return func(o *NumberOptions) { o.Multiply = multiply }
}

// WithZero sets a replacement string when formatting currency value 0.
func WithZero(s string) NumberOption {
	return func(o *NumberOptions) { o.Zero = &s }
}

// WithFractionSymbol formats fractional currency amounts (0 < |v| < 1) in minor
// units (e.g. 0.5 -> "50c"). Passing "" disables fractional formatting.
func WithFractionSymbol(sym string) NumberOption {
	return func(o *NumberOptions) {
		o.FractionSymbol = sym
		o.FractionDisabled = sym == ""
	}
}

// WithFractionPosition sets whether FractionSymbol is placed "before" or "after" (default).
func WithFractionPosition(pos string) NumberOption {
	return func(o *NumberOptions) { o.FractionPosition = pos }
}

type numberFormatterKey struct {
	locale string
	typ    NumberType
}

var (
	numberMu              sync.RWMutex
	defaultCurrency       string
	defaultCurrencyFormat = FormatCurrency
	useIECUnits           bool
	numberConfigs         = map[numberFormatterKey]NumberOptions{}
)

// ConfigNumberFormat stores reusable default NumberOptions for (locale, numType),
// matching CakePHP's Number::config.
func ConfigNumberFormat(locale string, numType NumberType, opts ...NumberOption) {
	var cfg NumberOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	key := numberFormatterKey{locale: normalizeLocaleKey(locale), typ: numType}
	numberMu.Lock()
	numberConfigs[key] = cfg
	numberMu.Unlock()
}

// AddNumberFormat is an alias for ConfigNumberFormat for configuring custom
// locale number/currency formats.
func AddNumberFormat(locale string, numType NumberType, opts ...NumberOption) {
	ConfigNumberFormat(locale, numType, opts...)
}

// ResetNumberFormatters clears all configurations registered with ConfigNumberFormat.
func ResetNumberFormatters() {
	numberMu.Lock()
	numberConfigs = map[numberFormatterKey]NumberOptions{}
	numberMu.Unlock()
}

// SetUseIECUnits configures whether ToReadableSize defaults to binary IEC units
// (KiB/MiB/GiB/TiB, base 1024) instead of decimal SI units (KB/MB/GB/TB, base 1000).
func SetUseIECUnits(iec bool) {
	numberMu.Lock()
	useIECUnits = iec
	numberMu.Unlock()
}

// UseIECUnits reports the current default IEC unit setting for ToReadableSize.
func UseIECUnits() bool {
	numberMu.RLock()
	defer numberMu.RUnlock()
	return useIECUnits
}

// DefaultCurrency returns the default ISO 4217 currency code. When not explicitly
// set via SetDefaultCurrency, it is derived from the active locale via
// golang.org/x/text/currency.FromTag.
func DefaultCurrency() string {
	numberMu.RLock()
	cur := defaultCurrency
	numberMu.RUnlock()
	if cur != "" {
		return cur
	}
	derived := deriveCurrencyForLocale(GetLocale())
	numberMu.Lock()
	if defaultCurrency == "" {
		defaultCurrency = derived
	}
	cur = defaultCurrency
	numberMu.Unlock()
	return cur
}

// SetDefaultCurrency sets the default currency code, or clears the cached
// default when currencyCode is "" so it will be re-derived from GetLocale().
func SetDefaultCurrency(currencyCode string) {
	numberMu.Lock()
	defaultCurrency = currencyCode
	numberMu.Unlock()
}

// DefaultCurrencyFormat returns the default currency format name ("currency" or
// "currency_accounting").
func DefaultCurrencyFormat() string {
	numberMu.RLock()
	f := defaultCurrencyFormat
	numberMu.RUnlock()
	if f == "" {
		return FormatCurrency
	}
	return f
}

// SetDefaultCurrencyFormat sets the default currency format name ("" resets to
// FormatCurrency).
func SetDefaultCurrencyFormat(format string) {
	numberMu.Lock()
	if format == "" {
		defaultCurrencyFormat = FormatCurrency
	} else {
		defaultCurrencyFormat = format
	}
	numberMu.Unlock()
}

func deriveCurrencyForLocale(locale string) string {
	tag := parseLanguageTag(locale)
	unit, conf := currency.FromTag(tag)
	if conf != language.No && unit != currency.XXX {
		return unit.String()
	}
	return "USD"
}

func normalizeLocaleKey(locale string) string {
	if locale == "" {
		return ""
	}
	if canon, err := canonicalizeLocale(locale); err == nil {
		return canon
	}
	return locale
}

// DecimalSeparators returns the localized decimal separator and grouping
// separator for locale, extracted dynamically from golang.org/x/text/number.
// When locale is "", GetLocale() is used.
func DecimalSeparators(locale string) (decimalSep, groupingSep string) {
	if locale == "" {
		locale = GetLocale()
	}
	tag := parseLanguageTag(locale)
	p := message.NewPrinter(tag)
	sample := p.Sprint(number.Decimal(1234.5))
	// sample has the form "1<grp>234<dec>5" (possibly with non-ASCII digits for some locales).
	// Extract substrings between the 1st and 2nd digits and between the 4th and 5th digits.
	runes := []rune(sample)
	var digitIdx []int
	for i, r := range runes {
		if r >= '0' && r <= '9' {
			digitIdx = append(digitIdx, i)
		}
	}
	if len(digitIdx) == 5 {
		groupingSep = string(runes[digitIdx[0]+1 : digitIdx[1]])
		decimalSep = string(runes[digitIdx[3]+1 : digitIdx[4]])
		if decimalSep != "" {
			return decimalSep, groupingSep
		}
	}
	return ".", ","
}

// FormatNumber formats a numeric value according to locale and options
// (port of Cake\I18n\Number::format).
func FormatNumber(value any, opts ...NumberOption) string {
	f, _ := toFloat64(value)
	o := resolveNumberOptions(NumberTypeDecimal, opts)
	formatted := formatWithOptions(f, "", o)
	return o.Before + formatted + o.After
}

// Precision formats a numeric value with fixed precision (both min and max
// fraction digits equal to precision), matching CakePHP's Number::precision.
func Precision(value any, precision int, opts ...NumberOption) string {
	f, _ := toFloat64(value)
	allOpts := make([]NumberOption, 0, len(opts)+2)
	allOpts = append(allOpts, opts...)
	// Explicit precision argument wins over any Places/Precision in opts.
	allOpts = append(allOpts, WithPrecision(precision), WithPlaces(precision))
	o := resolveNumberOptions(NumberTypeDecimal, allOpts)
	formatted := formatWithOptions(f, "", o)
	return o.Before + formatted + o.After
}

// ToPercentage formats a numeric value as a localized percentage
// (port of Cake\I18n\Number::toPercentage). By default value is treated as
// already multiplied (e.g. 45 -> "45.00%"); pass WithMultiply(true) for ratios
// (0.456 -> "45.60%").
func ToPercentage(value any, precision int, opts ...NumberOption) string {
	f, _ := toFloat64(value)
	var probe NumberOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&probe)
		}
	}
	if !probe.Multiply {
		f /= 100
	}
	allOpts := make([]NumberOption, 0, len(opts)+3)
	allOpts = append(allOpts, WithNumberType(NumberTypePercent))
	allOpts = append(allOpts, opts...)
	allOpts = append(allOpts, WithPrecision(precision), WithPlaces(precision))
	o := resolveNumberOptions(NumberTypePercent, allOpts)
	formatted := formatWithOptions(f, "", o)
	return o.Before + formatted + o.After
}

// FormatDelta formats a numeric change with an explicit leading "+" for
// positive rounded values (port of Cake\I18n\Number::formatDelta).
func FormatDelta(value any, opts ...NumberOption) string {
	f, _ := toFloat64(value)
	var probe NumberOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&probe)
		}
	}
	places := 0
	if probe.Places != nil {
		places = *probe.Places
	}
	// Match CakePHP: pre-round with half-away-from-zero to `places` decimal digits.
	roundedStr := roundDecimalString(f, places, RoundHalfUp)
	roundedVal, _ := strconv.ParseFloat(roundedStr, 64)
	if math.Signbit(f) && roundedVal != 0 {
		roundedVal = -roundedVal
	}
	sign := ""
	if roundedVal > 0 {
		sign = "+"
	}
	before := probe.Before + sign
	allOpts := make([]NumberOption, 0, len(opts)+2)
	allOpts = append(allOpts, WithPlaces(places))
	allOpts = append(allOpts, opts...)
	allOpts = append(allOpts, WithBefore(before))
	return FormatNumber(roundedVal, allOpts...)
}

// Currency formats a numeric amount as a localized currency string
// (port of Cake\I18n\Number::currency). When currencyCode is "", DefaultCurrency()
// is used.
func Currency(value any, currencyCode string, opts ...NumberOption) string {
	f, _ := toFloat64(value)
	if currencyCode == "" {
		currencyCode = DefaultCurrency()
	}

	var probe NumberOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&probe)
		}
	}
	if probe.Zero != nil && f == 0 {
		return *probe.Zero
	}

	// Fractional currency branch: 0 < |value| < 1 with non-empty FractionSymbol.
	abs := math.Abs(f)
	if probe.FractionSymbol != "" && !probe.FractionDisabled && abs > 0 && abs < 1 {
		minor := f * 100
		pos := probe.FractionPosition
		if pos == "" {
			pos = "after"
		}
		if pos == "before" {
			return FormatNumber(minor, WithPrecision(0), WithBefore(probe.FractionSymbol))
		}
		return FormatNumber(minor, WithPrecision(0), WithAfter(probe.FractionSymbol))
	}

	defaultType := NumberTypeCurrency
	if DefaultCurrencyFormat() == FormatCurrencyAccounting {
		defaultType = NumberTypeCurrencyAccounting
	}
	// CakePHP merges ['type' => getDefaultCurrencyFormat()] + $options, so default
	// currency format takes precedence for Currency().
	allOpts := make([]NumberOption, 0, len(opts)+1)
	allOpts = append(allOpts, opts...)
	allOpts = append(allOpts, WithNumberType(defaultType))
	o := resolveNumberOptions(defaultType, allOpts)
	formatted := formatWithOptions(f, currencyCode, o)
	return o.Before + formatted + o.After
}

// ToReadableSize formats a byte count into a human-readable string using SI
// (KB/MB/GB/TB) or IEC (KiB/MiB/GiB/TiB) units, localized through the "cake"
// translation domain (port of Cake\I18n\Number::toReadableSize).
func ToReadableSize(size any, iecOverride ...bool) string {
	f, _ := toFloat64(size)
	n := int64(f)

	iec := UseIECUnits()
	if len(iecOverride) > 0 {
		iec = iecOverride[0]
	}

	var divisor float64 = 1000
	units := [4]string{"KB", "MB", "GB", "TB"}
	if iec {
		divisor = 1024
		units = [4]string{"KiB", "MiB", "GiB", "TiB"}
	}

	if float64(n) < divisor {
		return Tdn("cake", "{0,number,integer} Byte", "{0,number,integer} Bytes", int(n), n)
	}
	if math.Round(float64(n)/divisor) < divisor {
		return Td("cake", "{0,number,#,###.##} {1}", float64(n)/divisor, units[0])
	}
	d2 := divisor * divisor
	if roundToPlaces(float64(n)/d2, 2) < divisor {
		return Td("cake", "{0,number,#,###.##} {1}", float64(n)/d2, units[1])
	}
	d3 := d2 * divisor
	if roundToPlaces(float64(n)/d3, 2) < divisor {
		return Td("cake", "{0,number,#,###.##} {1}", float64(n)/d3, units[2])
	}
	d4 := d3 * divisor
	return Td("cake", "{0,number,#,###.##} {1}", float64(n)/d4, units[3])
}

func roundToPlaces(v float64, places int) float64 {
	pow := math.Pow(10, float64(places))
	return math.Round(v*pow) / pow
}

// Ordinal formats an integer as a localized ordinal string (e.g. 1 -> "1st" in
// en_US, 1 -> "1er" and 2 -> "2e" in fr_FR) using golang.org/x/text/feature/plural.Ordinal.
func Ordinal(value int, opts ...NumberOption) string {
	var o NumberOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	locale := o.Locale
	if locale == "" {
		locale = GetLocale()
	}
	lang, _ := parseLocaleParts(locale)
	tag := parseLanguageTag(locale)

	absN := value
	if absN < 0 {
		absN = -absN
	}
	form := plural.Ordinal.MatchPlural(tag, absN, 0, 0, 0, 0)

	suffix := ""
	switch lang {
	case "en":
		switch form {
		case plural.One:
			suffix = "st"
		case plural.Two:
			suffix = "nd"
		case plural.Few:
			suffix = "rd"
		default:
			suffix = "th"
		}
	case "fr":
		if absN == 1 {
			suffix = "er"
		} else {
			suffix = "e"
		}
	case "es", "it", "pt":
		suffix = "º"
	case "de", "da", "fi", "cs", "sk", "no", "nb", "nn", "hr":
		suffix = "."
	default:
		suffix = "."
	}
	return FormatNumber(value, WithNumberLocale(locale), WithPrecision(0)) + suffix
}

// ParseFloat parses a localized floating-point number string (port of
// Cake\I18n\Number::parseFloat). Returns ErrParse on failure.
func ParseFloat(value string, opts ...NumberOption) (float64, error) {
	var o NumberOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	return ParseLocalizedFloat(value, o.Locale)
}

// ParseLocalizedFloat parses a locale-formatted float string (e.g. "1.234.567,891"
// in de_DE or "1,234.37" in en_US). When locale is "", GetLocale() is used.
// Intended for direct use by database and validation packages.
func ParseLocalizedFloat(value, locale string) (float64, error) {
	s := strings.TrimSpace(value)
	if s == "" {
		return 0, fmt.Errorf("%w: empty number string", ErrParse)
	}
	decSep, grpSep := DecimalSeparators(locale)
	normalized, err := normalizeLocalizedNumber(s, decSep, grpSep)
	if err != nil {
		return 0, err
	}
	f, err := strconv.ParseFloat(normalized, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("%w: invalid float %q for locale %q", ErrParse, value, locale)
	}
	return f, nil
}

// ParseInt parses a localized integer string, returning ErrParse on failure.
func ParseInt(value string, opts ...NumberOption) (int64, error) {
	var o NumberOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	return ParseLocalizedInt(value, o.Locale)
}

// ParseLocalizedInt parses a locale-formatted integer string (e.g. "1.234.567"
// in de_DE or "1,234,567" in en_US). Intended for direct use by database and
// validation packages.
func ParseLocalizedInt(value, locale string) (int64, error) {
	s := strings.TrimSpace(value)
	if s == "" {
		return 0, fmt.Errorf("%w: empty integer string", ErrParse)
	}
	decSep, grpSep := DecimalSeparators(locale)
	normalized, err := normalizeLocalizedNumber(s, decSep, grpSep)
	if err != nil {
		return 0, err
	}
	if strings.Contains(normalized, ".") {
		return 0, fmt.Errorf("%w: fractional part in integer %q", ErrParse, value)
	}
	n, err := strconv.ParseInt(normalized, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: invalid integer %q for locale %q", ErrParse, value, locale)
	}
	return n, nil
}

func normalizeLocalizedNumber(s, decSep, grpSep string) (string, error) {
	// Convert Arabic-Indic digits if present.
	s = convertNonASCIIDigits(s)

	// Handle leading sign.
	sign := ""
	if strings.HasPrefix(s, "-") || strings.HasPrefix(s, "+") {
		sign = s[:1]
		s = s[1:]
	}
	if s == "" {
		return "", fmt.Errorf("%w: missing digits", ErrParse)
	}

	// Split integer and fractional parts on decSep.
	intPart := s
	fracPart := ""
	hasFrac := false
	if decSep != "" && strings.Contains(s, decSep) {
		if strings.Count(s, decSep) > 1 {
			return "", fmt.Errorf("%w: multiple decimal separators in %q", ErrParse, s)
		}
		intPart, fracPart, hasFrac = strings.Cut(s, decSep)
	}

	// Remove grouping separators from intPart.
	if grpSep != "" {
		if isSpaceSep(grpSep) {
			intPart = strings.NewReplacer(" ", "", "\u00a0", "", "\u202f", "").Replace(intPart)
		} else {
			intPart = strings.ReplaceAll(intPart, grpSep, "")
		}
	}

	if intPart == "" && !hasFrac {
		return "", fmt.Errorf("%w: no digits in %q", ErrParse, s)
	}
	if !allASCIIDigits(intPart) {
		return "", fmt.Errorf("%w: non-digit in integer part %q", ErrParse, intPart)
	}
	if hasFrac && !allASCIIDigits(fracPart) {
		return "", fmt.Errorf("%w: non-digit in fractional part %q", ErrParse, fracPart)
	}
	if hasFrac {
		if intPart == "" {
			intPart = "0"
		}
		return sign + intPart + "." + fracPart, nil
	}
	return sign + intPart, nil
}

func isSpaceSep(sep string) bool {
	return sep == " " || sep == "\u00a0" || sep == "\u202f"
}

func allASCIIDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func convertNonASCIIDigits(s string) string {
	var b strings.Builder
	changed := false
	for _, r := range s {
		switch {
		case r >= '\u0660' && r <= '\u0669': // Arabic-Indic
			b.WriteByte(byte('0' + (r - '\u0660')))
			changed = true
		case r >= '\u06F0' && r <= '\u06F9': // Eastern Arabic-Indic
			b.WriteByte(byte('0' + (r - '\u06F0')))
			changed = true
		default:
			b.WriteRune(r)
		}
	}
	if !changed {
		return s
	}
	return b.String()
}

func resolveNumberOptions(defaultType NumberType, opts []NumberOption) NumberOptions {
	var call NumberOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&call)
		}
	}
	if call.Locale == "" {
		call.Locale = GetLocale()
	}
	if call.Type == 0 {
		call.Type = defaultType
	}

	// Merge any pre-registered config for (locale, type) as base defaults.
	key := numberFormatterKey{locale: normalizeLocaleKey(call.Locale), typ: call.Type}
	numberMu.RLock()
	base, hasBase := numberConfigs[key]
	numberMu.RUnlock()

	if !hasBase {
		return call
	}
	merged := base
	merged.Locale = call.Locale
	merged.Type = call.Type
	if call.Places != nil {
		merged.Places = call.Places
	}
	if call.Precision != nil {
		merged.Precision = call.Precision
	}
	if call.RoundingMode != nil {
		merged.RoundingMode = call.RoundingMode
	}
	if call.Pattern != "" {
		merged.Pattern = call.Pattern
	}
	if call.UseIntlCode {
		merged.UseIntlCode = true
	}
	if call.Before != "" {
		merged.Before = call.Before
	}
	if call.After != "" {
		merged.After = call.After
	}
	if call.Multiply {
		merged.Multiply = true
	}
	if call.Zero != nil {
		merged.Zero = call.Zero
	}
	if call.FractionSymbol != "" || call.FractionDisabled {
		merged.FractionSymbol = call.FractionSymbol
		merged.FractionDisabled = call.FractionDisabled
	}
	if call.FractionPosition != "" {
		merged.FractionPosition = call.FractionPosition
	}
	return merged
}

// formatWithOptions formats a float using ICU number pattern rules, locale
// separators from x/text/number, and currency symbols from x/text/currency.
func formatWithOptions(f float64, currencyCode string, o NumberOptions) string {
	locale := o.Locale
	if locale == "" {
		locale = GetLocale()
	}

	pattern := o.Pattern
	explicitPattern := pattern != ""
	if !explicitPattern {
		pattern = defaultPatternForType(locale, o.Type)
	}

	if o.UseIntlCode {
		pattern = strings.TrimSpace(strings.ReplaceAll(pattern, "¤", "¤¤ "))
	}

	mode := RoundHalfEven
	if o.RoundingMode != nil {
		mode = *o.RoundingMode
	}

	// In ICU, setting a custom pattern overrides previously set places/precision,
	// whereas without an explicit pattern, places/precision override the default pattern's
	// fraction digit counts.
	var placesOverride, precOverride *int
	if !explicitPattern {
		placesOverride = o.Places
		precOverride = o.Precision
	}

	val := f
	if o.Type == NumberTypePercent {
		val = f * 100
	}

	decSep, grpSep := DecimalSeparators(locale)
	sym := ""
	if currencyCode != "" {
		sym = resolveCurrencySymbol(locale, currencyCode)
	}
	return renderICUNumberPattern(val, pattern, decSep, grpSep, sym, currencyCode, placesOverride, precOverride, mode)
}

func defaultPatternForType(locale string, typ NumberType) string {
	lang, _ := parseLocaleParts(locale)
	switch typ {
	case NumberTypeCurrency:
		if isSuffixCurrencyLocale(lang) {
			return "#,##0.00\u00a0¤"
		}
		return "¤#,##0.00"
	case NumberTypeCurrencyAccounting:
		if isSuffixCurrencyLocale(lang) {
			return "#,##0.00\u00a0¤;(#,##0.00\u00a0¤)"
		}
		return "¤#,##0.00;(¤#,##0.00)"
	case NumberTypePercent:
		if isSpacedPercentLocale(lang) {
			return "#,##0\u00a0%"
		}
		return "#,##0%"
	default:
		return "#,##0.###"
	}
}

func isSuffixCurrencyLocale(lang string) bool {
	switch lang {
	case "de", "fr", "es", "da", "cs", "fi", "it", "pt", "pl", "ru", "sv", "sk", "sl", "hr", "sr", "uk", "ro", "hu", "lt", "lv", "et", "el", "bg", "no", "nb", "nn":
		return true
	default:
		return false
	}
}

func isSpacedPercentLocale(lang string) bool {
	switch lang {
	case "de", "fr", "fi", "cs", "sv", "sk", "da", "nb", "nn", "no", "pl", "ru", "uk", "bg":
		return true
	default:
		return false
	}
}

// resolveCurrencySymbol returns the localized symbol for an ISO 4217 currency
// code, using golang.org/x/text/currency with CLDR disambiguation rules.
func resolveCurrencySymbol(locale, code string) string {
	code = strings.ToUpper(strings.TrimSpace(code))
	unit, err := currency.ParseISO(code)
	if err != nil {
		return code
	}

	lang, region := parseLocaleParts(locale)
	// Handle locale-specific disambiguation (e.g. USD in en_CA is "US$", CAD in en_US is "CA$").
	switch code {
	case "USD":
		if lang == "en" && region != "" && region != "US" {
			return "US$"
		}
		return "$"
	case "CAD":
		if lang == "en" && region == "CA" {
			return "$"
		}
		return "CA$"
	case "EUR":
		return "€"
	case "GBP":
		return "£"
	case "CZK":
		if lang == "cs" {
			return "Kč"
		}
	case "JPY":
		return "¥"
	}

	tag := parseLanguageTag(locale)
	p := message.NewPrinter(tag)
	rendered := p.Sprint(currency.Symbol(unit.Amount(0)))
	// currency.Symbol prints "<sym> 0"; take prefix before the space and digit.
	if s, _, ok := strings.Cut(rendered, " "); ok && s != "" {
		return s
	}
	return code
}

// parsedSubpattern represents one side (positive or negative) of an ICU number pattern.
type parsedSubpattern struct {
	prefix       string
	suffix       string
	minInt       int
	minFrac      int
	maxFrac      int
	primaryGrp   int
	secondaryGrp int
	hasGrouping  bool
}

func renderICUNumberPattern(
	val float64,
	pattern, decSep, grpSep, curSym, curCode string,
	placesOverride, precOverride *int,
	mode RoundingMode,
) string {
	posPat, negPat, hasNeg := splitICUPattern(pattern)
	posSub := parseICUSubpattern(posPat)

	isNeg := math.Signbit(val)
	absVal := math.Abs(val)

	sub := posSub
	explicitNeg := false
	if isNeg && hasNeg {
		sub = parseICUSubpattern(negPat)
		explicitNeg = true
	}

	minFrac := sub.minFrac
	maxFrac := sub.maxFrac
	if placesOverride != nil {
		minFrac = *placesOverride
		if maxFrac < minFrac {
			maxFrac = minFrac
		}
	}
	if precOverride != nil {
		maxFrac = *precOverride
		if minFrac > maxFrac {
			minFrac = maxFrac
		}
	}

	// Round magnitude cleanly in base-10.
	rounded := roundDecimalString(absVal, maxFrac, mode)
	intStr, fracStr, _ := strings.Cut(rounded, ".")

	// Trim trailing zeros down to minFrac.
	for len(fracStr) > minFrac && strings.HasSuffix(fracStr, "0") {
		fracStr = fracStr[:len(fracStr)-1]
	}
	for len(fracStr) < minFrac {
		fracStr += "0"
	}

	// Handle integer part minimum digits (minInt == 0 allows omitting leading 0 for 0.xx).
	if intStr == "0" && sub.minInt == 0 {
		intStr = ""
	} else {
		for len(intStr) < sub.minInt {
			intStr = "0" + intStr
		}
	}

	// Apply grouping separators (supports primary + secondary grouping, e.g. 3 then 2 for Indian format).
	if sub.hasGrouping && grpSep != "" && sub.primaryGrp > 0 && len(intStr) > sub.primaryGrp {
		intStr = applyGrouping(intStr, grpSep, sub.primaryGrp, sub.secondaryGrp)
	}

	numStr := intStr
	if len(fracStr) > 0 {
		numStr += decSep + fracStr
	}

	prefix := expandCurrencyPlaceholders(sub.prefix, curSym, curCode)
	suffix := expandCurrencyPlaceholders(sub.suffix, curSym, curCode)

	if isNeg && !explicitNeg {
		return "-" + prefix + numStr + suffix
	}
	return prefix + numStr + suffix
}

func splitICUPattern(pattern string) (pos, neg string, hasNeg bool) {
	inQuote := false
	for i := 0; i < len(pattern); i++ {
		if pattern[i] == '\'' {
			if i+1 < len(pattern) && pattern[i+1] == '\'' {
				i++
				continue
			}
			inQuote = !inQuote
			continue
		}
		if !inQuote && pattern[i] == ';' {
			return pattern[:i], pattern[i+1:], true
		}
	}
	return pattern, "", false
}

func parseICUSubpattern(pat string) parsedSubpattern {
	// Tokenize quoted literals vs pattern characters.
	type tok struct {
		ch     rune
		quoted bool
	}
	var toks []tok
	runes := []rune(pat)
	inQuote := false
	for i := 0; i < len(runes); i++ {
		if runes[i] == '\'' {
			if i+1 < len(runes) && runes[i+1] == '\'' {
				toks = append(toks, tok{ch: '\'', quoted: true})
				i++
				continue
			}
			inQuote = !inQuote
			continue
		}
		toks = append(toks, tok{ch: runes[i], quoted: inQuote})
	}

	isNumChar := func(t tok) bool {
		if t.quoted {
			return false
		}
		return t.ch == '#' || t.ch == '0' || t.ch == ',' || t.ch == '.'
	}

	firstNum := -1
	lastNum := -1
	for i, t := range toks {
		if isNumChar(t) {
			if firstNum < 0 {
				firstNum = i
			}
			lastNum = i
		}
	}

	var res parsedSubpattern
	if firstNum < 0 {
		var pb strings.Builder
		for _, t := range toks {
			pb.WriteRune(t.ch)
		}
		res.prefix = pb.String()
		return res
	}

	var pre, suf strings.Builder
	for i := 0; i < firstNum; i++ {
		pre.WriteRune(toks[i].ch)
	}
	for i := lastNum + 1; i < len(toks); i++ {
		suf.WriteRune(toks[i].ch)
	}
	res.prefix = pre.String()
	res.suffix = suf.String()

	inFrac := false
	var groupSizes []int
	curGroup := 0
	for i := firstNum; i <= lastNum; i++ {
		t := toks[i]
		if !t.quoted && t.ch == '.' {
			inFrac = true
			if res.hasGrouping {
				groupSizes = append(groupSizes, curGroup)
			}
			continue
		}
		if !inFrac {
			switch t.ch {
			case ',':
				if res.hasGrouping {
					groupSizes = append(groupSizes, curGroup)
				}
				res.hasGrouping = true
				curGroup = 0
			case '0':
				res.minInt++
				curGroup++
			case '#':
				curGroup++
			}
		} else {
			switch t.ch {
			case '0':
				res.minFrac++
				res.maxFrac++
			case '#':
				res.maxFrac++
			}
		}
	}
	if !inFrac && res.hasGrouping {
		groupSizes = append(groupSizes, curGroup)
	}
	if len(groupSizes) > 0 {
		res.primaryGrp = groupSizes[len(groupSizes)-1]
		if len(groupSizes) > 1 {
			res.secondaryGrp = groupSizes[len(groupSizes)-2]
		} else {
			res.secondaryGrp = res.primaryGrp
		}
	}
	return res
}

func expandCurrencyPlaceholders(s, curSym, curCode string) string {
	// Replace ¤¤ with ISO code first, then single ¤ with localized symbol.
	s = strings.ReplaceAll(s, "¤¤", curCode)
	s = strings.ReplaceAll(s, "¤", curSym)
	return s
}

func applyGrouping(digits, sep string, primary, secondary int) string {
	if secondary <= 0 {
		secondary = primary
	}
	var groups []string
	end := len(digits)
	size := primary
	for end > size {
		groups = append(groups, digits[end-size:end])
		end -= size
		size = secondary
	}
	groups = append(groups, digits[:end])
	// Reverse groups.
	for i, j := 0, len(groups)-1; i < j; i, j = i+1, j-1 {
		groups[i], groups[j] = groups[j], groups[i]
	}
	return strings.Join(groups, sep)
}

// roundDecimalString formats a non-negative float64 to exact decimal digits
// rounded to `places` decimal places using `mode` without IEEE 754 drift.
func roundDecimalString(val float64, places int, mode RoundingMode) string {
	if places < 0 {
		places = 0
	}
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return "0"
	}
	isNeg := math.Signbit(val)
	absVal := math.Abs(val)
	// Shortest exact decimal representation of absVal (e.g. 1.665 -> "1.665").
	raw := strconv.FormatFloat(absVal, 'f', -1, 64)
	intPart, fracPart, _ := strings.Cut(raw, ".")

	if len(fracPart) <= places {
		if places == 0 {
			return intPart
		}
		return intPart + "." + fracPart + strings.Repeat("0", places-len(fracPart))
	}

	kept := fracPart[:places]
	rest := fracPart[places:]
	firstDropped := rest[0] - '0'
	hasMoreNonZero := false
	for i := 1; i < len(rest); i++ {
		if rest[i] != '0' {
			hasMoreNonZero = true
			break
		}
	}

	roundUp := false
	switch mode {
	case RoundHalfEven:
		if firstDropped > 5 || (firstDropped == 5 && hasMoreNonZero) {
			roundUp = true
		} else if firstDropped == 5 {
			lastDigit := byte('0')
			if len(kept) > 0 {
				lastDigit = kept[len(kept)-1]
			} else if len(intPart) > 0 {
				lastDigit = intPart[len(intPart)-1]
			}
			roundUp = (lastDigit-'0')%2 != 0
		}
	case RoundHalfUp:
		roundUp = firstDropped >= 5
	case RoundHalfDown:
		roundUp = firstDropped > 5 || (firstDropped == 5 && hasMoreNonZero)
	case RoundUp:
		roundUp = firstDropped > 0 || hasMoreNonZero
	case RoundDown:
		roundUp = false
	case RoundCeiling:
		roundUp = !isNeg && (firstDropped > 0 || hasMoreNonZero)
	case RoundFloor:
		roundUp = isNeg && (firstDropped > 0 || hasMoreNonZero)
	}

	if roundUp {
		combined := []byte(intPart + kept)
		carry := byte(1)
		for i := len(combined) - 1; i >= 0 && carry > 0; i-- {
			d := (combined[i] - '0') + carry
			if d >= 10 {
				combined[i] = '0'
				carry = 1
			} else {
				combined[i] = '0' + d
				carry = 0
			}
		}
		res := string(combined)
		if carry > 0 {
			res = "1" + res
		}
		if places == 0 {
			return res
		}
		split := len(res) - places
		return res[:split] + "." + res[split:]
	}

	if places == 0 {
		return intPart
	}
	return intPart + "." + kept
}
