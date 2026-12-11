package testsuite_test

import (
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/testsuite"
)

// TestSessionReadAndCheck verifies TestSession dot-path reading and existence checks.
// Ports: TestSuite/TestSessionTest::testRead, TestSuite/TestSessionTest::testCheck
func TestSessionReadAndCheck(t *testing.T) {
	data := map[string]any{
		"root": map[string]any{
			"sub": map[string]any{
				"key": "value",
			},
		},
	}
	sess := testsuite.NewTestSession(data)

	if !reflect.DeepEqual(sess.Read(), data) {
		t.Fatalf("Read() mismatch: got %v, want %v", sess.Read(), data)
	}
	wantSub := map[string]any{"key": "value"}
	if !reflect.DeepEqual(sess.Read("root.sub"), wantSub) {
		t.Fatalf("Read(root.sub) = %v, want %v", sess.Read("root.sub"), wantSub)
	}
	if sess.Read("root.nonexistent") != nil {
		t.Fatalf("expected nil for missing path")
	}

	if !sess.Check() {
		t.Fatal("expected Check() true on non-empty session")
	}
	if !sess.Check("root.sub") {
		t.Fatal("expected Check(root.sub) true")
	}
	if sess.Check("root.nonexistent") {
		t.Fatal("expected Check(root.nonexistent) false")
	}

	nilSess := testsuite.NewTestSession(nil)
	if nilSess.Check() || nilSess.Read() != nil {
		t.Fatal("expected nil session Check=false and Read=nil")
	}
}
