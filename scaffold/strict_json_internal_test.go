package scaffold

import "testing"

// A JSON media type is application/json or a complete type/subtype with a
// "+json" structured suffix.
func TestIsJSONMediaType(t *testing.T) {
	for contentType, want := range map[string]bool{
		"application/json":                true,
		"application/json; charset=utf-8": true,
		"Application/JSON":                true,
		"application/vnd.api+json":        true,
		"application/problem+json; q=1":   true,
		"foo+json":                        false,
		"+json":                           false,
		"application/+json":               false,
		"/vnd.api+json":                   false,
		"application/vnd.api+json/x":      false,
		"application/jsonx":               false,
		"text/plain":                      false,
		"json":                            false,
		"":                                false,
	} {
		if got := isJSONMediaType(contentType); got != want {
			t.Errorf("isJSONMediaType(%q) = %v, want %v", contentType, got, want)
		}
	}
}
