package testsuite

import "github.com/gocake-dev/gocake/utility/cakehash"

// TestSession provides read-only dot-path inspection of session data captured
// during an integration test, porting CakePHP 5's TestSuite\TestSession.
type TestSession struct {
	data map[string]any
}

// NewTestSession wraps data in a TestSession.
func NewTestSession(data map[string]any) *TestSession {
	return &TestSession{data: data}
}

// Check reports whether the session has data (when path is omitted or empty)
// or whether a non-nil value exists at the dot-separated path.
func (s *TestSession) Check(path ...string) bool {
	if s == nil || s.data == nil {
		return false
	}
	if len(path) == 0 || path[0] == "" {
		return len(s.data) > 0
	}
	return cakehash.Get(s.data, path[0], nil) != nil
}

// Read returns the entire session map (when path is omitted or empty) or the
// value at the dot-separated path (nil when absent).
func (s *TestSession) Read(path ...string) any {
	if s == nil || s.data == nil {
		return nil
	}
	if len(path) == 0 || path[0] == "" {
		return s.data
	}
	return cakehash.Get(s.data, path[0], nil)
}
