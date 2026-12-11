package validation

import "testing"

type articleStatus string
type taskPriority int

const (
	published    articleStatus = "Y"
	unpublished  articleStatus = "N"
	lowPriority  taskPriority  = 1
	highPriority taskPriority  = 2
)

// An enum value and its backing scalar are interchangeable in submitted data.
// Ports: Validation/ValidationTest::testEnum
func TestEnum(t *testing.T) {
	statuses := []articleStatus{published, unpublished}
	priorities := []taskPriority{lowPriority, highPriority}
	for _, tc := range []struct {
		value            any
		status, priority bool
	}{
		{published, true, false}, {"Y", true, false},
		{lowPriority, false, true}, {1, false, true},
		{"non-existent", false, false}, {"wrong type", false, false}, {123, false, false},
		{"1", false, true}, {"a1", false, false},
	} {
		if got := Enum(tc.value, statuses); got != tc.status {
			t.Errorf("Enum(%#v, statuses) = %t, want %t", tc.value, got, tc.status)
		}
		if got := Enum(tc.value, priorities); got != tc.priority {
			t.Errorf("Enum(%#v, priorities) = %t, want %t", tc.value, got, tc.priority)
		}
	}
}

// A field can require or prohibit a particular subset of cases.
// Ports: Validation/ValidationTest::testEnumOnly, Validation/ValidationTest::testEnumExcept
func TestEnumSubsets(t *testing.T) {
	for _, tc := range []struct {
		subset []articleStatus
		only   bool
	}{{[]articleStatus{published}, true}, {[]articleStatus{unpublished}, false}} {
		if got := EnumOnly(published, tc.subset); got != tc.only {
			t.Errorf("EnumOnly(%q, %v) = %t", published, tc.subset, got)
		}
		if got := EnumExcept(published, []articleStatus{published, unpublished}, tc.subset); got == tc.only {
			t.Errorf("EnumExcept(%q, %v) = %t", published, tc.subset, got)
		}
	}
}
