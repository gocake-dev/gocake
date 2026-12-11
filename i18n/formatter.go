package i18n

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/internal/phpfmt"
	"golang.org/x/text/feature/plural"
	"golang.org/x/text/language"
)

// DefaultFormatterName is the built-in ICU formatter name ("default").
const DefaultFormatterName = "default"

// SprintfFormatterName is the built-in sprintf formatter name ("sprintf").
const SprintfFormatterName = "sprintf"

// Formatter interpolates tokenValues into a translated message string for a locale.
type Formatter interface {
	Format(locale, message string, tokenValues map[string]any) (string, error)
}

// FormatterLocator stores named Formatter instances (port of Cake\I18n\FormatterLocator).
type FormatterLocator struct {
	mu       sync.RWMutex
	registry map[string]Formatter
}

// NewFormatterLocator creates a FormatterLocator initialized with the given map.
func NewFormatterLocator(initial map[string]Formatter) *FormatterLocator {
	reg := make(map[string]Formatter, len(initial))
	for k, v := range initial {
		reg[k] = v
	}
	return &FormatterLocator{registry: reg}
}

// Set registers a Formatter under name.
func (l *FormatterLocator) Set(name string, f Formatter) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.registry == nil {
		l.registry = make(map[string]Formatter)
	}
	l.registry[name] = f
}

// Get retrieves the Formatter registered under name.
func (l *FormatterLocator) Get(name string) (Formatter, error) {
	l.mu.RLock()
	f, ok := l.registry[name]
	l.mu.RUnlock()
	if !ok || f == nil {
		return nil, fmt.Errorf("%w: formatter named `%s` has not been registered", ErrNotFound, name)
	}
	return f, nil
}

// SprintfFormatter formats messages using PHP-compatible sprintf/vsprintf rules
// (port of Cake\I18n\Formatter\SprintfFormatter).
type SprintfFormatter struct{}

// Format formats message with positional arguments extracted from tokenValues.
func (SprintfFormatter) Format(_ string, message string, tokenValues map[string]any) (string, error) {
	if message == "" {
		return "", nil
	}
	args := positionalArgs(tokenValues)
	out, err := phpfmt.Sprintf(message, args...)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidFormat, err)
	}
	return out, nil
}

// positionalArgs extracts "0", "1", ... keys from tokenValues in numeric order.
func positionalArgs(tokenValues map[string]any) []any {
	if len(tokenValues) == 0 {
		return nil
	}
	maxIdx := -1
	for k := range tokenValues {
		if idx, err := strconv.Atoi(k); err == nil && idx >= 0 && idx > maxIdx {
			maxIdx = idx
		}
	}
	if maxIdx < 0 {
		return nil
	}
	args := make([]any, maxIdx+1)
	for i := 0; i <= maxIdx; i++ {
		args[i] = tokenValues[strconv.Itoa(i)]
	}
	return args
}

// IcuFormatter formats ICU MessageFormat patterns supporting `{0}`/`{name}`
// interpolation, `number`, `plural`, `select`, and `selectordinal` (port of
// Cake\I18n\Formatter\IcuFormatter).
type IcuFormatter struct{}

// Format parses and evaluates an ICU MessageFormat pattern for locale and tokenValues.
func (IcuFormatter) Format(locale, message string, tokenValues map[string]any) (string, error) {
	if message == "" {
		return "", nil
	}
	return formatICUMessage(locale, message, tokenValues, nil)
}

// formatICUMessage parses and formats an ICU MessageFormat pattern.
// pluralHash, when non-nil, substitutes unescaped '#' inside plural/selectordinal branches.
func formatICUMessage(locale, pattern string, vars map[string]any, pluralHash *string) (string, error) {
	var b strings.Builder
	n := len(pattern)
	i := 0
	for i < n {
		c := pattern[i]
		if c == '\'' {
			// ICU apostrophe quoting rules:
			// '' -> literal '
			// ' followed by syntax char ({, }, or # inside plural) begins quoted literal until closing ' (or end)
			// Otherwise apostrophe is a literal character (e.g. "I've", "I'm").
			if i+1 < n && pattern[i+1] == '\'' {
				b.WriteByte('\'')
				i += 2
				continue
			}
			if i+1 < n && isICUSyntaxChar(pattern[i+1], pluralHash != nil) {
				i++ // skip opening quote
				for i < n {
					if pattern[i] == '\'' {
						if i+1 < n && pattern[i+1] == '\'' {
							b.WriteByte('\'')
							i += 2
							continue
						}
						i++ // skip closing quote
						break
					}
					b.WriteByte(pattern[i])
					i++
				}
				continue
			}
			b.WriteByte('\'')
			i++
			continue
		}
		if c == '#' && pluralHash != nil {
			b.WriteString(*pluralHash)
			i++
			continue
		}
		if c == '}' {
			return "", fmt.Errorf("%w: unexpected '}' in ICU message pattern", ErrInvalidFormat)
		}
		if c == '{' {
			end, err := findMatchingBrace(pattern, i)
			if err != nil {
				return "", err
			}
			inner := pattern[i+1 : end]
			rendered, err := evalICUPlaceholder(locale, inner, vars)
			if err != nil {
				return "", err
			}
			b.WriteString(rendered)
			i = end + 1
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String(), nil
}

func isICUSyntaxChar(c byte, inPlural bool) bool {
	if c == '{' || c == '}' {
		return true
	}
	return inPlural && c == '#'
}

func findMatchingBrace(s string, openIdx int) (int, error) {
	depth := 0
	inQuote := false
	for i := openIdx; i < len(s); i++ {
		c := s[i]
		if inQuote {
			if c == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					i++
					continue
				}
				inQuote = false
			}
			continue
		}
		if c == '\'' {
			if i+1 < len(s) && s[i+1] == '\'' {
				i++
				continue
			}
			if i+1 < len(s) && (s[i+1] == '{' || s[i+1] == '}' || s[i+1] == '#') {
				inQuote = true
			}
			continue
		}
		switch c {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i, nil
			}
		}
	}
	return -1, fmt.Errorf("%w: unmatched '{' in ICU message pattern", ErrInvalidFormat)
}

func evalICUPlaceholder(locale, inner string, vars map[string]any) (string, error) {
	// Split top-level comma-separated parts: argName [, argType [, argStyle]]
	argName, rest, hasType := splitTopLevelComma(inner)
	argName = strings.TrimSpace(argName)
	if argName == "" {
		return "", fmt.Errorf("%w: empty argument name in ICU placeholder", ErrInvalidFormat)
	}
	if !isValidICUArgName(argName) {
		return "", fmt.Errorf("%w: invalid argument name %q in ICU placeholder", ErrInvalidFormat, argName)
	}

	val, exists := vars[argName]

	if !hasType {
		if !exists {
			return "{" + argName + "}", nil
		}
		return formatSimpleICUValue(locale, val), nil
	}

	argType, argStyle, hasStyle := splitTopLevelComma(rest)
	argType = strings.TrimSpace(argType)
	argStyle = strings.TrimSpace(argStyle)

	switch argType {
	case "number":
		if !exists {
			return "{" + argName + "}", nil
		}
		return evalICUNumber(locale, val, argStyle)
	case "plural":
		if !hasStyle {
			return "", fmt.Errorf("%w: plural requires submessages", ErrInvalidFormat)
		}
		return evalICUPlural(locale, val, argStyle, vars, false)
	case "selectordinal":
		if !hasStyle {
			return "", fmt.Errorf("%w: selectordinal requires submessages", ErrInvalidFormat)
		}
		return evalICUPlural(locale, val, argStyle, vars, true)
	case "select":
		if !hasStyle {
			return "", fmt.Errorf("%w: select requires submessages", ErrInvalidFormat)
		}
		return evalICUSelect(locale, val, argStyle, vars)
	default:
		return "", fmt.Errorf("%w: unsupported ICU argument type %q", ErrInvalidFormat, argType)
	}
}

func splitTopLevelComma(s string) (left, right string, found bool) {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				return s[:i], s[i+1:], true
			}
		}
	}
	return s, "", false
}

func isValidICUArgName(name string) bool {
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '{' || c == '}' || c == ',' {
			return false
		}
	}
	return true
}

func formatSimpleICUValue(locale string, val any) string {
	if val == nil {
		return ""
	}
	switch v := val.(type) {
	case string:
		return v
	case bool:
		if v {
			return "1"
		}
		return ""
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		f, _ := toFloat64(v)
		return FormatNumber(f, WithNumberLocale(locale))
	case fmt.Stringer:
		return v.String()
	default:
		return fmt.Sprint(v)
	}
}

func evalICUNumber(locale string, val any, style string) (string, error) {
	f, ok := toFloat64(val)
	if !ok {
		return "", fmt.Errorf("%w: non-numeric value for number placeholder", ErrInvalidFormat)
	}
	switch style {
	case "":
		return FormatNumber(f, WithNumberLocale(locale)), nil
	case "integer":
		return FormatNumber(math.Round(f), WithNumberLocale(locale), WithPrecision(0)), nil
	case "percent":
		return ToPercentage(f, 0, WithNumberLocale(locale), WithMultiply(true)), nil
	case "currency":
		return Currency(f, "", WithNumberLocale(locale)), nil
	default:
		return FormatNumber(f, WithNumberLocale(locale), WithPattern(style)), nil
	}
}

type icuBranch struct {
	selector string
	body     string
}

func parseICUBranches(style string) (offset int, branches []icuBranch, err error) {
	s := strings.TrimSpace(style)
	if strings.HasPrefix(s, "offset:") {
		s = strings.TrimSpace(s[len("offset:"):])
		end := 0
		for end < len(s) && s[end] >= '0' && s[end] <= '9' {
			end++
		}
		if end == 0 {
			return 0, nil, fmt.Errorf("%w: invalid plural offset", ErrInvalidFormat)
		}
		off, err := strconv.Atoi(s[:end])
		if err != nil {
			return 0, nil, fmt.Errorf("%w: invalid plural offset: %w", ErrInvalidFormat, err)
		}
		offset = off
		s = strings.TrimSpace(s[end:])
	}

	i := 0
	for i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
			i++
		}
		if i >= len(s) {
			break
		}
		selStart := i
		for i < len(s) && s[i] != '{' && s[i] != ' ' && s[i] != '\t' && s[i] != '\n' && s[i] != '\r' {
			i++
		}
		selector := s[selStart:i]
		for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
			i++
		}
		if selector == "" || i >= len(s) || s[i] != '{' {
			return 0, nil, fmt.Errorf("%w: expected '{' after selector %q", ErrInvalidFormat, selector)
		}
		end, err := findMatchingBrace(s, i)
		if err != nil {
			return 0, nil, err
		}
		branches = append(branches, icuBranch{
			selector: selector,
			body:     s[i+1 : end],
		})
		i = end + 1
	}

	if len(branches) == 0 {
		return 0, nil, fmt.Errorf("%w: empty plural/select submessages", ErrInvalidFormat)
	}
	return offset, branches, nil
}

func evalICUPlural(locale string, val any, style string, vars map[string]any, ordinal bool) (string, error) {
	f, ok := toFloat64(val)
	if !ok {
		f = 0
	}
	offset, branches, err := parseICUBranches(style)
	if err != nil {
		return "", err
	}

	// 1. Exact numeric match (=0, =1, ...) checks the raw value before subtracting offset.
	for _, br := range branches {
		if strings.HasPrefix(br.selector, "=") {
			if target, err := strconv.ParseFloat(br.selector[1:], 64); err == nil && target == f {
				hashVal := FormatNumber(f-float64(offset), WithNumberLocale(locale))
				return formatICUMessage(locale, br.body, vars, &hashVal)
			}
		}
	}

	// 2. CLDR plural category match via golang.org/x/text/feature/plural.
	adjusted := f - float64(offset)
	cat := cldrPluralCategory(locale, adjusted, ordinal)
	for _, br := range branches {
		if br.selector == cat {
			hashVal := FormatNumber(adjusted, WithNumberLocale(locale))
			return formatICUMessage(locale, br.body, vars, &hashVal)
		}
	}

	// 3. Fallback to "other".
	for _, br := range branches {
		if br.selector == "other" {
			hashVal := FormatNumber(adjusted, WithNumberLocale(locale))
			return formatICUMessage(locale, br.body, vars, &hashVal)
		}
	}
	return "", fmt.Errorf("%w: missing 'other' branch in ICU plural pattern", ErrInvalidFormat)
}

func evalICUSelect(locale string, val any, style string, vars map[string]any) (string, error) {
	_, branches, err := parseICUBranches(style)
	if err != nil {
		return "", err
	}
	key := formatSimpleICUValue(locale, val)
	for _, br := range branches {
		if br.selector == key {
			return formatICUMessage(locale, br.body, vars, nil)
		}
	}
	for _, br := range branches {
		if br.selector == "other" {
			return formatICUMessage(locale, br.body, vars, nil)
		}
	}
	return "", fmt.Errorf("%w: missing 'other' branch in ICU select pattern", ErrInvalidFormat)
}

func cldrPluralCategory(locale string, n float64, ordinal bool) string {
	tag := parseLanguageTag(locale)
	rules := plural.Cardinal
	if ordinal {
		rules = plural.Ordinal
	}
	absN := math.Abs(n)
	intPart := int(absN)
	var form plural.Form
	if absN == float64(intPart) {
		form = rules.MatchPlural(tag, intPart, 0, 0, 0, 0)
	} else {
		s := strconv.FormatFloat(absN, 'f', -1, 64)
		_, frac, _ := strings.Cut(s, ".")
		v := len(frac)
		fVal, _ := strconv.Atoi(frac)
		form = rules.MatchPlural(tag, intPart, v, v, fVal, fVal)
	}
	switch form {
	case plural.Zero:
		return "zero"
	case plural.One:
		return "one"
	case plural.Two:
		return "two"
	case plural.Few:
		return "few"
	case plural.Many:
		return "many"
	default:
		return "other"
	}
}

func parseLanguageTag(locale string) language.Tag {
	basePart, _, _ := strings.Cut(strings.TrimSpace(locale), "@")
	if basePart == "" {
		return language.AmericanEnglish
	}
	tag, err := language.Parse(strings.ReplaceAll(basePart, "_", "-"))
	if err != nil {
		return language.AmericanEnglish
	}
	return tag
}

func toFloat64(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int8:
		return float64(x), true
	case int16:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint:
		return float64(x), true
	case uint8:
		return float64(x), true
	case uint16:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint64:
		return float64(x), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	default:
		return 0, false
	}
}
