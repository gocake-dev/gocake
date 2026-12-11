package ormtest

import (
	"testing"
)

// ToInt64 reads an integer a driver returned for COUNT(*).
func ToInt64(t *testing.T, v any) int64 {
	t.Helper()
	switch n := v.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	case int32:
		return int64(n)
	}
	t.Fatalf("counter %v is a %T", v, v)
	return 0
}
