package testsuite_test

import (
	"fmt"
	"strings"
	"testing"
)

// spyTB captures assertion failures for verifying that testsuite assertions
// fail with clear diagnostics when expectations are not met.
type spyTB struct {
	testing.TB
	errors   []string
	cleanups []func()
}

func newSpyTB(t testing.TB) *spyTB {
	return &spyTB{TB: t}
}

func (s *spyTB) Helper() {}

func (s *spyTB) Error(args ...any) {
	s.errors = append(s.errors, fmt.Sprint(args...))
}

func (s *spyTB) Errorf(format string, args ...any) {
	s.errors = append(s.errors, fmt.Sprintf(format, args...))
}

func (s *spyTB) Fatal(args ...any) {
	s.errors = append(s.errors, fmt.Sprint(args...))
}

func (s *spyTB) Fatalf(format string, args ...any) {
	s.errors = append(s.errors, fmt.Sprintf(format, args...))
}

func (s *spyTB) Failed() bool {
	return len(s.errors) > 0
}

func (s *spyTB) Cleanup(fn func()) {
	s.cleanups = append(s.cleanups, fn)
}

func (s *spyTB) runCleanups() {
	for i := len(s.cleanups) - 1; i >= 0; i-- {
		s.cleanups[i]()
	}
	s.cleanups = nil
}

func (s *spyTB) reset() {
	s.errors = nil
}

func (s *spyTB) joined() string {
	return strings.Join(s.errors, "\n")
}

func requireFailure(t *testing.T, spy *spyTB, wantSubstr string) {
	t.Helper()
	if !spy.Failed() {
		t.Fatalf("expected assertion failure containing %q, but assertion passed", wantSubstr)
	}
	if wantSubstr != "" && !strings.Contains(spy.joined(), wantSubstr) {
		t.Fatalf("failure message %q does not contain %q", spy.joined(), wantSubstr)
	}
}
