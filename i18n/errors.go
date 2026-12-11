// Package i18n ports CakePHP 5's Cake\I18n package: locale management,
// message catalogs backed by gotext (.po/.mo), ICU and sprintf message
// formatters, locale-aware number/currency formatting and parsing, and
// localized DateTime, Date, Time, and relative-time types.
package i18n

import "errors"

// Sentinel errors returned by package i18n.
var (
	// ErrNotFound reports a missing package, formatter, or translator.
	ErrNotFound = errors.New("i18n: not found")

	// ErrInvalidLocale reports a malformed or overlong locale identifier.
	ErrInvalidLocale = errors.New("i18n: invalid locale")

	// ErrInvalidFormat reports a malformed ICU or sprintf format string.
	ErrInvalidFormat = errors.New("i18n: invalid format")

	// ErrInvalidPrefix reports a cache key prefix containing disallowed characters.
	ErrInvalidPrefix = errors.New("i18n: invalid cache key prefix")

	// ErrCacheConfigLocked reports calling SetCacheConfig after the registry has been built.
	ErrCacheConfigLocked = errors.New("i18n: cache config locked")

	// ErrInvalidResource reports an unreadable or malformed translation resource file.
	ErrInvalidResource = errors.New("i18n: invalid resource")

	// ErrUnsupportedFormat reports a format option unsupported by the target type.
	ErrUnsupportedFormat = errors.New("i18n: unsupported format")

	// ErrParse reports a localized number, date, or time parsing failure.
	ErrParse = errors.New("i18n: parse error")
)
