package i18n

import (
	"fmt"
	"strings"
	"sync"

	"github.com/leonelquinteros/gotext/plurals"
	"golang.org/x/text/language"
)

// maxLocaleLen matches ICU's ULOC_FULLNAME_CAPACITY (INTL_MAX_LOCALE_LEN = 157).
const maxLocaleLen = 157

// builtInPluralExprs holds the 18 CakePHP / gettext plural rule formulas,
// compiled once via gotext/plurals.Compile.
var builtInPluralExprs = [18]string{
	0:  "0",
	1:  "n == 1 ? 0 : 1",
	2:  "n > 1 ? 1 : 0",
	3:  "n%10==1 && n%100!=11 ? 0 : (n%10>=2 && n%10<=4 && (n%100<10 || n%100>=20) ? 1 : 2)",
	4:  "n==1 ? 0 : (n>=2 && n<=4 ? 1 : 2)",
	5:  "n==1 ? 0 : (n==2 ? 1 : (n<7 ? 2 : (n<11 ? 3 : 4)))",
	6:  "n%10==1 && n%100!=11 ? 0 : (n%10>=2 && (n%100<10 || n%100>=20) ? 1 : 2)",
	7:  "n%100==1 ? 1 : (n%100==2 ? 2 : (n%100==3 || n%100==4 ? 3 : 0))",
	8:  "n%10==1 ? 0 : (n%10==2 ? 1 : 2)",
	9:  "n==1 ? 0 : (n==0 || (n%100>0 && n%100<=10) ? 1 : (n%100>10 && n%100<20 ? 2 : 3))",
	10: "n%10==1 && n%100!=11 ? 0 : (n!=0 ? 1 : 2)",
	11: "n==1 ? 0 : (n%10>=2 && n%10<=4 && (n%100<10 || n%100>=20) ? 1 : 2)",
	12: "n==1 ? 0 : (n==0 || (n%100>0 && n%100<20) ? 1 : 2)",
	13: "n==0 ? 0 : (n==1 ? 1 : (n==2 ? 2 : (n%100>=3 && n%100<=10 ? 3 : (n%100>=11 ? 4 : 5))))",
	14: "n==1 ? 0 : (n==2 ? 1 : (n!=8 && n!=11 ? 2 : 3))",
	15: "n%10!=1 || n%100==11 ? 1 : 0",
	16: "n==0 || n==1 ? 0 : (n%1000000==0 ? 1 : 2)",
	17: "n==1 ? 0 : (n!=0 && n%1000000==0 ? 1 : 2)",
}

var compiledBuiltInPlurals [18]plurals.Expression

func init() {
	for i, exprStr := range builtInPluralExprs {
		expr, err := plurals.Compile(exprStr)
		if err != nil {
			panic(fmt.Sprintf("i18n: failed to compile built-in plural rule %d: %v", i, err))
		}
		compiledBuiltInPlurals[i] = expr
	}
}

// pluralRulesMap mirrors CakePHP's PluralRules::$_rulesMap.
var pluralRulesMap = map[string]int{
	"af": 1, "am": 2, "ar": 13, "az": 1, "be": 3, "bg": 1, "bh": 2, "bn": 1,
	"bo": 0, "bs": 3, "ca": 1, "cs": 4, "cy": 14, "da": 1, "de": 1, "dz": 0,
	"el": 1, "en": 1, "eo": 1, "es": 17, "et": 1, "eu": 1, "fa": 1, "fi": 1,
	"fil": 2, "fo": 1, "fr": 16, "fur": 1, "fy": 1, "ga": 5, "gl": 1, "gu": 1,
	"gun": 2, "ha": 1, "he": 1, "hi": 2, "hr": 3, "hu": 1, "id": 0, "is": 15,
	"it": 17, "ja": 0, "jv": 0, "ka": 0, "km": 0, "kn": 0, "ko": 0, "ku": 1,
	"lb": 1, "ln": 2, "lt": 6, "lv": 10, "mg": 2, "mk": 8, "ml": 1, "mn": 1,
	"mr": 1, "ms": 0, "mt": 9, "nah": 1, "nb": 1, "ne": 1, "nl": 1, "nn": 1,
	"no": 1, "nso": 2, "om": 1, "or": 1, "pa": 1, "pap": 1, "pl": 11, "ps": 1,
	"pt": 16, "pt_PT": 17, "ro": 12, "ru": 3, "sk": 4, "sl": 7, "so": 1, "sq": 1,
	"sr": 3, "sv": 1, "sw": 1, "ta": 1, "te": 1, "th": 0, "ti": 2, "tk": 1,
	"tr": 1, "uk": 3, "ur": 1, "vi": 0, "wa": 2, "zh": 0, "zu": 1,
}

var (
	pluralMu      sync.RWMutex
	customPlurals = map[string]func(int) int{}
)

// CompilePluralForms parses a gettext Plural-Forms header value (e.g.
// "nplurals=2; plural=(n != 1);") using gotext/plurals and returns the
// compiled Expression along with nplurals.
func CompilePluralForms(header string) (plurals.Expression, error) {
	exprStr := strings.TrimSpace(header)
	for _, part := range strings.Split(header, ";") {
		part = strings.TrimSpace(part)
		if k, v, ok := strings.Cut(part, "="); ok && strings.EqualFold(strings.TrimSpace(k), "plural") {
			exprStr = strings.TrimSpace(v)
			break
		}
	}
	expr, err := plurals.Compile(exprStr)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidFormat, err)
	}
	return expr, nil
}

// canonicalizeLocale normalizes a locale string (e.g. "pt-br" -> "pt_BR",
// "en-US" -> "en_US") similarly to ICU's Locale::canonicalize.
// Returns an error if the locale exceeds ICU's maximum length or is empty/invalid.
func canonicalizeLocale(locale string) (string, error) {
	if len(locale) > maxLocaleLen {
		return "", fmt.Errorf("%w: invalid locale `%s` provided", ErrInvalidLocale, locale)
	}
	raw := strings.TrimSpace(locale)
	if raw == "" {
		return "", fmt.Errorf("%w: invalid locale `%s` provided", ErrInvalidLocale, locale)
	}

	// Preserve @keywords suffix if present (e.g. "ja-JP@calendar=japanese").
	basePart, keywords, hasKeywords := strings.Cut(raw, "@")

	// Try BCP 47 parsing first via x/text/language; fall back to underscore normalization
	// for custom/test locale identifiers such as "special", "rule_1_po", or "jp".
	normalized := strings.ReplaceAll(basePart, "-", "_")
	parts := strings.Split(normalized, "_")
	for i, p := range parts {
		if p == "" {
			continue
		}
		switch {
		case i == 0:
			parts[i] = strings.ToLower(p)
		case len(p) == 2 && isASCIIAlpha(p):
			parts[i] = strings.ToUpper(p)
		case len(p) == 4 && isASCIIAlpha(p):
			parts[i] = strings.ToUpper(p[:1]) + strings.ToLower(p[1:])
		default:
			parts[i] = p
		}
	}
	res := strings.Join(parts, "_")
	if hasKeywords {
		res += "@" + keywords
	}
	return res, nil
}

func isASCIIAlpha(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			return false
		}
	}
	return len(s) > 0
}

// parseLocaleParts extracts the primary language and optional region from a locale string.
func parseLocaleParts(locale string) (lang, region string) {
	basePart, _, _ := strings.Cut(strings.TrimSpace(locale), "@")
	if tag, err := language.Parse(strings.ReplaceAll(basePart, "_", "-")); err == nil {
		b, bConf := tag.Base()
		if bConf != language.No {
			lang = b.String()
		}
		// Only take explicit region subtags, not maximized/likely regions.
		rawParts := strings.FieldsFunc(basePart, func(r rune) bool { return r == '_' || r == '-' })
		for _, p := range rawParts[1:] {
			if (len(p) == 2 && isASCIIAlpha(p)) || (len(p) == 3 && isASCIIDigits(p)) {
				region = strings.ToUpper(p)
				break
			}
		}
		if lang != "" {
			return lang, region
		}
	}
	rawParts := strings.FieldsFunc(basePart, func(r rune) bool { return r == '_' || r == '-' })
	if len(rawParts) > 0 {
		lang = strings.ToLower(rawParts[0])
	}
	if len(rawParts) > 1 && ((len(rawParts[1]) == 2 && isASCIIAlpha(rawParts[1])) || (len(rawParts[1]) == 3 && isASCIIDigits(rawParts[1]))) {
		region = strings.ToUpper(rawParts[1])
	}
	return lang, region
}

func isASCIIDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return len(s) > 0
}

// CalculatePlural returns the plural form index for count n in the given locale,
// matching CakePHP's PluralRules::calculate.
func CalculatePlural(locale string, n int) (int, error) {
	canon, err := canonicalizeLocale(locale)
	if err != nil {
		return 0, err
	}
	// Strip @keywords for plural rule lookup.
	lookup, _, _ := strings.Cut(canon, "@")

	pluralMu.RLock()
	_, hasBuiltIn := pluralRulesMap[lookup]
	_, hasCustom := customPlurals[lookup]
	if !hasBuiltIn && !hasCustom {
		if base, _, ok := strings.Cut(lookup, "_"); ok {
			lookup = base
		}
	}
	customFn, okCustom := customPlurals[lookup]
	pluralMu.RUnlock()

	if okCustom {
		return customFn(n), nil
	}

	ruleID, ok := pluralRulesMap[lookup]
	if !ok {
		return 0, nil
	}
	if n < 0 {
		n = -n
	}
	return compiledBuiltInPlurals[ruleID].Eval(uint32(n)), nil //nolint:gosec // n is guaranteed non-negative above
}

// SetPluralRule registers a custom plural rule resolver for a locale,
// matching CakePHP's PluralRules::setRule.
func SetPluralRule(locale string, resolver func(int) int) error {
	canon, err := canonicalizeLocale(locale)
	if err != nil {
		return err
	}
	pluralMu.Lock()
	customPlurals[canon] = resolver
	pluralMu.Unlock()
	return nil
}

// ResetPluralRules clears all custom plural rule resolvers registered via SetPluralRule.
func ResetPluralRules() {
	pluralMu.Lock()
	customPlurals = map[string]func(int) int{}
	pluralMu.Unlock()
}
