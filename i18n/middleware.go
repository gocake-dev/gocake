package i18n

import (
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"golang.org/x/text/language"
)

// LocaleAttribute is the cakehttp.ServerRequest attribute key set by
// LocaleSelectorMiddleware when a request locale is matched.
const LocaleAttribute = "locale"

// LocaleSelectorMiddleware inspects the HTTP Accept-Language header and sets
// the matched locale on the request (via LocaleAttribute) and on I18n
// (port of Cake\I18n\Middleware\LocaleSelectorMiddleware).
type LocaleSelectorMiddleware struct {
	locales []string
}

// NewLocaleSelectorMiddleware creates a middleware restricted to the given
// allowed locales. Pass "*" to accept any valid locale from Accept-Language.
func NewLocaleSelectorMiddleware(locales ...string) *LocaleSelectorMiddleware {
	return &LocaleSelectorMiddleware{
		locales: slices.Clone(locales),
	}
}

// Process negotiates the locale from req's Accept-Language header against the
// middleware's allowed list before invoking next.
func (m *LocaleSelectorMiddleware) Process(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
	header := req.HeaderLine("Accept-Language")
	if header == "" {
		return next.Handle(req)
	}

	accepted := acceptFromHTTP(header)
	if accepted == "" {
		return next.Handle(req)
	}

	var matched string
	if len(m.locales) == 1 && m.locales[0] == "*" {
		matched = accepted
	} else {
		matched = lookupLocale(m.locales, accepted)
	}

	if matched != "" {
		SetLocale(matched)
		req = req.WithAttribute(LocaleAttribute, matched)
	}
	return next.Handle(req)
}

// acceptFromHTTP parses an HTTP Accept-Language header using x/text/language
// and returns the highest-priority valid locale canonicalized with underscores
// (matching ICU's Locale::acceptFromHttp).
func acceptFromHTTP(header string) string {
	tags, qs, err := language.ParseAcceptLanguage(header)
	if err != nil || len(tags) == 0 {
		return ""
	}
	for i, tag := range tags {
		if i < len(qs) && qs[i] <= 0 {
			continue
		}
		if tag == language.Und {
			continue
		}
		// Reject syntactically valid tags whose base language is unknown/non-existent (e.g. "garbage").
		base, conf := tag.Base()
		if conf == language.No {
			continue
		}
		s := tag.String()
		if s == "" || s == "und" {
			continue
		}
		// Validate that the base language is a recognized 2- or 3-letter ISO 639 code.
		bStr := base.String()
		if len(bStr) < 2 || len(bStr) > 3 {
			continue
		}
		canon, err := canonicalizeLocale(s)
		if err != nil {
			continue
		}
		return canon
	}
	return ""
}

// lookupLocale implements RFC 4647 lookup matching ICU's Locale::lookup($allowed, $locale, true):
// progressively truncates subtags from the right (e.g. "es_ES" -> "es") until
// an entry in allowed matches case-insensitively.
func lookupLocale(allowed []string, locale string) string {
	if len(allowed) == 0 || locale == "" {
		return ""
	}
	canonAllowed := make([]string, len(allowed))
	for i, a := range allowed {
		if c, err := canonicalizeLocale(a); err == nil {
			canonAllowed[i] = c
		} else {
			canonAllowed[i] = a
		}
	}

	candidate := locale
	for candidate != "" {
		for _, a := range canonAllowed {
			if strings.EqualFold(a, candidate) {
				return a
			}
		}
		idx := strings.LastIndexByte(candidate, '_')
		if idx < 0 {
			break
		}
		candidate = candidate[:idx]
	}
	return ""
}
