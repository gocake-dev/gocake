package ormtest

import (
	"testing"
)

// Affected returns how many rows a write query changed, or fails the
// test.
func Affected(t *testing.T, res interface{ RowsAffected() (int64, error) }) int64 {
	t.Helper()
	n, err := res.RowsAffected()
	if err != nil {
		t.Fatal(err)
	}
	return n
}
