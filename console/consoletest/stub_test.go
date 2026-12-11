package consoletest

import (
	"errors"
	"testing"
)

// A command test that gives too few replies must fail with a message that
// says which question went unanswered, not hang or read an empty answer.
func TestStubInputRunsOut(t *testing.T) {
	in := NewStubInput("yes", "no")
	for _, want := range []string{"yes", "no"} {
		if got, err := in.ReadLine(); got != want || err != nil {
			t.Fatalf("ReadLine = %q, %v", got, err)
		}
	}
	_, err := in.ReadLine()
	if !errors.Is(err, ErrMissingInput) {
		t.Fatalf("err = %v, want ErrMissingInput", err)
	}
	want := "console error: missing console input: there are no more input replies available. " +
		"This is the 3rd read operation, only 2 replies were set.\nThe provided replies are: yes, no"
	if err.Error() != want {
		t.Errorf("err = %q, want %q", err, want)
	}
}

func TestOrdinal(t *testing.T) {
	for n, want := range map[int]string{1: "1st", 2: "2nd", 3: "3rd", 4: "4th", 11: "11th", 12: "12th", 13: "13th", 21: "21st", 102: "102nd", 111: "111th"} {
		if got := ordinal(n); got != want {
			t.Errorf("ordinal(%d) = %q, want %q", n, got, want)
		}
	}
}
