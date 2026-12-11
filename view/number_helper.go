package view

import (
	"html"

	"github.com/gocake-dev/gocake/i18n"
)

// NumberHelper wraps i18n's number formatting helpers with HTML escaping and
// nil defaults, CakePHP's NumberHelper.
type NumberHelper struct {
	*BaseHelper
}

// NewNumberHelper creates a NumberHelper bound to v.
func NewNumberHelper(v *View, config ...map[string]any) *NumberHelper {
	var cfg map[string]any
	if len(config) > 0 {
		cfg = config[0]
	}
	return &NumberHelper{BaseHelper: NewBaseHelper(v, nil, cfg)}
}

func parseNumberOpts(options map[string]any) (opts []i18n.NumberOption, escape bool, def string) {
	escape = true
	if options == nil {
		return nil, true, ""
	}
	if e, ok := options["escape"].(bool); ok {
		escape = e
	}
	if d, ok := options["default"].(string); ok {
		def = d
	}
	if loc, ok := options["locale"].(string); ok && loc != "" {
		opts = append(opts, i18n.WithNumberLocale(loc))
	}
	if places, ok := options["places"].(int); ok {
		opts = append(opts, i18n.WithPlaces(places))
	}
	if prec, ok := options["precision"].(int); ok {
		opts = append(opts, i18n.WithPrecision(prec))
	}
	if before, ok := options["before"].(string); ok {
		opts = append(opts, i18n.WithBefore(before))
	}
	if after, ok := options["after"].(string); ok {
		opts = append(opts, i18n.WithAfter(after))
	}
	if pat, ok := options["pattern"].(string); ok && pat != "" {
		opts = append(opts, i18n.WithPattern(pat))
	}
	if z, ok := options["zero"].(string); ok {
		opts = append(opts, i18n.WithZero(z))
	}
	if fs, ok := options["fractionSymbol"].(string); ok {
		opts = append(opts, i18n.WithFractionSymbol(fs))
	}
	if fp, ok := options["fractionPosition"].(string); ok {
		opts = append(opts, i18n.WithFractionPosition(fp))
	}
	if uic, ok := options["useIntlCode"].(bool); ok {
		opts = append(opts, i18n.WithUseIntlCode(uic))
	}
	if m, ok := options["multiply"].(bool); ok {
		opts = append(opts, i18n.WithMultiply(m))
	}
	if rm, ok := options["roundingMode"].(i18n.RoundingMode); ok {
		opts = append(opts, i18n.WithRoundingMode(rm))
	}
	return opts, escape, def
}

// Format formats a number for the locale, NumberHelper::format.
func (h *NumberHelper) Format(number any, options ...map[string]any) string {
	var optMap map[string]any
	if len(options) > 0 {
		optMap = options[0]
	}
	opts, escape, def := parseNumberOpts(optMap)
	if number == nil {
		return def
	}
	out := i18n.FormatNumber(number, opts...)
	if escape {
		return html.EscapeString(out)
	}
	return out
}

// Currency formats a number as currency, NumberHelper::currency.
func (h *NumberHelper) Currency(number any, currency string, options ...map[string]any) string {
	var optMap map[string]any
	if len(options) > 0 {
		optMap = options[0]
	}
	opts, escape, def := parseNumberOpts(optMap)
	if number == nil {
		return def
	}
	out := i18n.Currency(number, currency, opts...)
	if escape {
		return html.EscapeString(out)
	}
	return out
}

// FormatDelta formats a signed difference, NumberHelper::formatDelta.
func (h *NumberHelper) FormatDelta(value any, options ...map[string]any) string {
	var optMap map[string]any
	if len(options) > 0 {
		optMap = options[0]
	}
	opts, escape, _ := parseNumberOpts(optMap)
	out := i18n.FormatDelta(value, opts...)
	if escape {
		return html.EscapeString(out)
	}
	return out
}

// Precision formats a number to precision decimal places, NumberHelper::precision.
func (h *NumberHelper) Precision(number any, precision int, options ...map[string]any) string {
	var optMap map[string]any
	if len(options) > 0 {
		optMap = options[0]
	}
	opts, _, _ := parseNumberOpts(optMap)
	return i18n.Precision(number, precision, opts...)
}

// ToPercentage formats a number as a percentage, NumberHelper::toPercentage.
func (h *NumberHelper) ToPercentage(value any, precision int, options ...map[string]any) string {
	var optMap map[string]any
	if len(options) > 0 {
		optMap = options[0]
	}
	opts, _, _ := parseNumberOpts(optMap)
	return i18n.ToPercentage(value, precision, opts...)
}

// ToReadableSize formats a byte size into a human-readable string,
// NumberHelper::toReadableSize.
func (h *NumberHelper) ToReadableSize(size any) string {
	return i18n.ToReadableSize(size)
}

// Ordinal formats an integer with its ordinal suffix, NumberHelper::ordinal.
func (h *NumberHelper) Ordinal(value int, options ...map[string]any) string {
	var optMap map[string]any
	if len(options) > 0 {
		optMap = options[0]
	}
	opts, _, _ := parseNumberOpts(optMap)
	return i18n.Ordinal(value, opts...)
}
