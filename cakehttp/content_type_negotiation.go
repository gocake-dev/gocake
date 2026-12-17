package cakehttp

import (
	"slices"
	"sort"
	"strconv"
	"strings"
)

// AcceptGroup is the values of an Accept-style header that share one
// quality, as written after `q=` ("1.0" when there is none).
type AcceptGroup struct {
	Quality string
	Values  []string
}

// ParseAccept splits an Accept-style header into groups of values by
// quality, the highest first; values of one quality keep the header's
// order, HeaderUtility::parseAccept. A value with quality "0" (or an
// empty `q=`) is refused by the client and left out, though its group
// is kept.
func ParseAccept(header string) []AcceptGroup {
	var groups []AcceptGroup
	index := map[string]int{}
	for _, value := range strings.Split(header, ",") {
		if value == "" || value == "0" {
			continue
		}
		quality := "1.0"
		value = strings.TrimSpace(value)
		if strings.Contains(value, ";") {
			params := strings.Split(value, ";")
			value = strings.TrimSpace(params[0])
			for _, p := range params[1:] {
				k, v, hasEq := strings.Cut(strings.TrimSpace(p), "=")
				if hasEq && strings.EqualFold(strings.TrimSpace(k), "q") {
					quality = strings.TrimSpace(v)
				}
			}
		}
		i, ok := index[quality]
		if !ok {
			i = len(groups)
			index[quality] = i
			groups = append(groups, AcceptGroup{Quality: quality})
		}
		if !isRefusedQuality(quality) {
			groups[i].Values = append(groups[i].Values, value)
		}
	}
	sort.SliceStable(groups, func(a, b int) bool {
		return compareQualities(groups[a].Quality, groups[b].Quality) > 0
	})
	return groups
}

// compareQualities compares two quality keys as PHP's krsort does:
// numerically when both are numbers, else as strings.
func compareQualities(a, b string) int {
	fa, errA := strconv.ParseFloat(strings.TrimSpace(a), 64)
	fb, errB := strconv.ParseFloat(strings.TrimSpace(b), 64)
	if errA == nil && errB == nil {
		switch {
		case fa > fb:
			return 1
		case fa < fb:
			return -1
		}
		return 0
	}
	return strings.Compare(a, b)
}

// ParseAcceptHeader returns the request's Accept header parsed by
// ParseAccept, ContentTypeNegotiation::parseAccept.
func ParseAcceptHeader(req *ServerRequest) []AcceptGroup {
	return ParseAccept(req.HeaderLine("Accept"))
}

// ParseAcceptLanguageHeader returns the request's Accept-Language header
// parsed by ParseAccept, ContentTypeNegotiation::parseAcceptLanguage.
func ParseAcceptLanguageHeader(req *ServerRequest) []AcceptGroup {
	return ParseAccept(req.HeaderLine("Accept-Language"))
}

// PreferredType returns the content type the client prefers among
// choices, ContentTypeNegotiation::preferredType: the first choice in the
// best quality group that has one. Without choices it is the first type
// of the best group. "" means no Accept header, or no acceptable choice.
func PreferredType(req *ServerRequest, choices ...string) string {
	groups := ParseAcceptHeader(req)
	if len(groups) == 0 {
		return ""
	}
	if len(choices) == 0 {
		if len(groups[0].Values) == 0 {
			return ""
		}
		return groups[0].Values[0]
	}
	for _, g := range groups {
		for _, v := range g.Values {
			for _, c := range choices {
				if strings.EqualFold(c, v) {
					return c
				}
			}
		}
	}
	return ""
}

func isRefusedQuality(quality string) bool {
	trimmed := strings.TrimSpace(quality)
	if trimmed == "" || trimmed == "0" {
		return true
	}
	if f, err := strconv.ParseFloat(trimmed, 64); err == nil && f <= 0 {
		return true
	}
	return false
}

// AcceptedLanguages returns the languages of the request's Accept-Language
// header, best first, lower-cased and with "_" written as "-",
// ContentTypeNegotiation::acceptedLanguages.
func AcceptedLanguages(req *ServerRequest) []string {
	var langs []string
	for _, g := range ParseAcceptLanguageHeader(req) {
		for _, lang := range g.Values {
			if strings.Index(lang, "_") > 0 {
				lang = strings.ReplaceAll(lang, "_", "-")
			}
			langs = append(langs, strings.ToLower(lang))
		}
	}
	return langs
}

// AcceptLanguage reports whether the client accepts lang (compared
// lower-cased, not otherwise normalized: "en-ca", not "en_CA"),
// ContentTypeNegotiation::acceptLanguage.
func AcceptLanguage(req *ServerRequest, lang string) bool {
	return slices.Contains(AcceptedLanguages(req), strings.ToLower(lang))
}
