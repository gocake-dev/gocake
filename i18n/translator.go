package i18n

import (
	"fmt"
	"maps"
	"math"
)

// Translator looks up message keys in a Package (with optional fallback
// Translator) and formats them using a Formatter (port of Cake\I18n\Translator).
type Translator struct {
	locale    string
	pkg       *Package
	formatter Formatter
	fallback  *Translator
}

// NewTranslator constructs a Translator for locale using pkg, formatter, and an
// optional fallback Translator.
func NewTranslator(locale string, pkg *Package, formatter Formatter, fallback *Translator) *Translator {
	if pkg == nil {
		pkg = NewPackage(DefaultFormatterName, "", nil)
	}
	if formatter == nil {
		formatter = IcuFormatter{}
	}
	return &Translator{
		locale:    locale,
		pkg:       pkg,
		formatter: formatter,
		fallback:  fallback,
	}
}

// Package returns the underlying message catalog Package.
func (t *Translator) Package() *Package {
	return t.pkg
}

// Locale returns the locale configured on this Translator.
func (t *Translator) Locale() string {
	return t.locale
}

func (t *Translator) getMessage(key string) (MessageEntry, bool) {
	if entry, ok := t.pkg.Message(key); ok && !entry.isEmpty() {
		return entry, true
	}
	if t.fallback != nil {
		if entry, ok := t.fallback.getMessage(key); ok && !entry.isEmpty() {
			t.pkg.AddMessage(key, entry)
			return entry, true
		}
	}
	return MessageEntry{}, false
}

// Translate resolves key in the package (and fallback), selects context and
// plural form when requested, and applies the configured Formatter.
func (t *Translator) Translate(key string, tokenValues map[string]any) (string, error) {
	vars := make(map[string]any, len(tokenValues))
	maps.Copy(vars, tokenValues)

	_, hasCount := vars["_count"]

	var entry MessageEntry
	var found bool
	if hasCount {
		entry, found = t.getMessage(PluralPrefix + key)
		if !found {
			entry, found = t.getMessage(key)
		}
	} else {
		entry, found = t.getMessage(key)
		if !found {
			entry, found = t.getMessage(PluralPrefix + key)
		}
	}

	var singular string
	var plurals []string
	var isPlural bool

	if !found {
		singular = key
	} else if len(entry.Contexts) > 0 {
		singular, plurals, isPlural = resolveContextEntry(key, entry, vars)
		delete(vars, "_context")
	} else if len(entry.Plural) > 0 {
		plurals = entry.Plural
		isPlural = true
	} else {
		singular = entry.Singular
	}

	// Fast path: no token values left (also avoids invoking sprintf/ICU when
	// callers translate literal format strings without arguments).
	if len(vars) == 0 {
		if isPlural {
			if len(plurals) > 0 {
				return plurals[0], nil
			}
			return "", nil
		}
		return singular, nil
	}

	singularArg, hasSingularArg := vars["_singular"]
	var singularFallback string
	if hasSingularArg {
		if s, ok := singularArg.(string); ok {
			singularFallback = s
		}
	}

	// If a singular message was resolved for a plural call, combine [_singular, msg].
	if !isPlural && hasSingularArg {
		plurals = []string{singularFallback, singular}
		isPlural = true
	}

	var message string
	if isPlural {
		count := 0
		if rawCount, ok := vars["_count"]; ok {
			count = anyToInt(rawCount)
		}
		form, err := CalculatePlural(t.locale, count)
		if err != nil {
			form = 0
		}
		switch {
		case len(plurals) == 0:
			message = ""
		case form >= 0 && form < len(plurals):
			message = plurals[form]
		default:
			message = plurals[len(plurals)-1]
		}
	} else {
		message = singular
	}

	if message == "" {
		message = key
		if hasSingularArg && anyToInt(vars["_count"]) == 1 {
			message = singularFallback
		}
	}

	delete(vars, "_count")
	delete(vars, "_singular")

	out, err := t.formatter.Format(t.locale, message, vars)
	if err != nil {
		return "", err
	}
	return out, nil
}

func resolveContextEntry(key string, entry MessageEntry, vars map[string]any) (singular string, plurals []string, isPlural bool) {
	rawCtx, hasCtx := vars["_context"]
	if !hasCtx || rawCtx == nil {
		if val, ok := entry.Contexts[""]; ok {
			if val.IsPlural {
				return "", val.Plural, true
			}
			if val.Singular == "" {
				return key, nil, false
			}
			return val.Singular, nil, false
		}
		if len(entry.ContextOrder) > 0 {
			first := entry.Contexts[entry.ContextOrder[0]]
			if first.IsPlural {
				return "", first.Plural, true
			}
			return first.Singular, nil, false
		}
		return key, nil, false
	}

	ctxName := fmt.Sprint(rawCtx)
	val, ok := entry.Contexts[ctxName]
	if !ok {
		return key, nil, false
	}
	if val.IsPlural {
		return "", val.Plural, true
	}
	if val.Singular == "" {
		return key, nil, false
	}
	return val.Singular, nil, false
}

func anyToInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case int32:
		return int(x)
	case uint:
		if x > math.MaxInt {
			return math.MaxInt
		}
		return int(x)
	case uint64:
		if x > math.MaxInt {
			return math.MaxInt
		}
		return int(x)
	case float64:
		return int(x)
	case float32:
		return int(x)
	default:
		return 0
	}
}
