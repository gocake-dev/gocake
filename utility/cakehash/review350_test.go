package cakehash

import "testing"

// Review 350: a path condition compares a float as PHP's (string) cast
// writes it, "1.0E+20", not Go's "1E+20"; a regular expression written
// against PHP's text must match the same rows.
func TestPathConditionFloatText(t *testing.T) {
	data := l{m{"n": 1e20}, m{"n": 2.5}}
	same(t, l{m{"n": 1e20}}, Extract(data, `{n}[n=/^1\.0E\+20$/]`))
	same(t, "1.0E-5", String(0.00001))
}
