package database

import (
	"database/sql"
	"errors"
	"testing"
)

// sql.NullString is how most code binds an optional string; its text must
// meet the same check as a plain string (TestInvalidTextIsRefusedInEvery
// StringKind runs the other kinds through Execute on every database).
func TestCheckTextReadsValuers(t *testing.T) {
	for _, tc := range []struct {
		arg    any
		reason string
	}{
		{sql.NullString{String: "\xff", Valid: true}, "invalid UTF-8"},
		{&sql.NullString{String: "a\x00", Valid: true}, "NUL byte"},
		{sql.NullString{String: "\xff"}, ""},
		{sql.NullString{String: "fine", Valid: true}, ""},
		{(*sql.NullString)(nil), ""},
	} {
		err := checkText([]any{1, tc.arg})
		var ite *InvalidTextError
		errors.As(err, &ite)
		switch {
		case tc.reason == "" && err != nil:
			t.Errorf("checkText(%#v) = %v, want nil", tc.arg, err)
		case tc.reason != "" && (ite == nil || ite.Arg != 1 || ite.Reason != tc.reason):
			t.Errorf("checkText(%#v) = %v, want an InvalidTextError for argument 1 (%s)", tc.arg, err, tc.reason)
		}
	}
}
