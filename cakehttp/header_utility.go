package cakehttp

import (
	"net/url"
	"regexp"
	"strings"
)

var (
	linkItemRe  = regexp.MustCompile(`(?i)<(.*)>[; ]?[; ]?(.*)?`)
	titleStarRe = regexp.MustCompile(`(?i)(.*)'(.*)'(.*)`)
	wwwAuthRe   = regexp.MustCompile(`(\w+)=(?:"([^"]+)"|([^\s,$]+))`)
)

// ParseLinks parses HTTP Link header values into maps containing "link" and
// any link parameters, porting CakePHP's HeaderUtility::parseLinks.
// RFC 8187 extended "title*" parameters are decoded into a map with
// "language", "encoding", and "value".
func ParseLinks(linkHeaders []string) []map[string]any {
	result := make([]map[string]any, 0, len(linkHeaders))
	for _, header := range linkHeaders {
		result = append(result, parseLinkItem(header))
	}
	return result
}

func parseLinkItem(value string) map[string]any {
	matches := linkItemRe.FindStringSubmatch(value)
	if len(matches) == 0 {
		return map[string]any{}
	}
	parsed := map[string]any{"link": matches[1]}
	params := ""
	if len(matches) > 2 {
		params = matches[2]
	}
	if params == "" {
		return parsed
	}
	for param := range strings.SplitSeq(params, ";") {
		k, v, ok := strings.Cut(param, "=")
		if !ok {
			continue
		}
		key := strings.TrimSpace(k)
		val := strings.Trim(v, `"`)
		if key == "title*" {
			if m := titleStarRe.FindStringSubmatch(val); len(m) == 4 && m[1] != "" && m[2] != "" && m[3] != "" {
				decoded, err := url.QueryUnescape(m[3])
				if err != nil {
					decoded = m[3]
				}
				parsed[key] = map[string]string{
					"language": m[2],
					"encoding": m[1],
					"value":    decoded,
				}
				continue
			}
		}
		parsed[key] = val
	}
	return parsed
}

// ParseWwwAuthenticate parses key=value or key="value" parameters from a
// WWW-Authenticate header, porting CakePHP's HeaderUtility::parseWwwAuthenticate.
func ParseWwwAuthenticate(value string) map[string]string {
	matches := wwwAuthRe.FindAllStringSubmatch(value, -1)
	out := make(map[string]string, len(matches))
	for _, m := range matches {
		if m[3] != "" {
			out[m[1]] = m[3]
		} else {
			out[m[1]] = m[2]
		}
	}
	return out
}
