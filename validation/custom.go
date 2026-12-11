package validation

import "regexp"

// Custom applies a caller-supplied expression to a scalar's printed value.
func Custom(check any, pattern *regexp.Regexp) bool {
	s, ok := scalarString(check)
	return ok && pattern != nil && pattern.MatchString(s)
}
