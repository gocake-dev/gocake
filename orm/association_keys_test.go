package orm

import "testing"

// TestKeyTupleDistinctValuesDistinctKeys holds the map keys that the
// association loaders (keyTuple) and link/unlink bookkeeping (tupleKey)
// match rows by to the values they stand for: two rows whose composite
// keys differ must never land on one key, whatever bytes a value holds,
// or a row would be attached to, kept for or removed from the wrong
// parent.
func TestKeyTupleDistinctValuesDistinctKeys(t *testing.T) {
	columns := []string{"a", "b"}
	pairs := [][2]map[string]any{
		{{"a": "a\x00b", "b": "c"}, {"a": "a", "b": "b\x00c"}},
		{{"a": "x:1", "b": "y"}, {"a": "x", "b": "1:y"}},
		{{"a": "1", "b": "11"}, {"a": "11", "b": "1"}},
		{{"a": "", "b": "\x00"}, {"a": "\x00", "b": ""}},
	}
	for _, p := range pairs {
		_, k1, ok1 := keyTuple(p[0], columns)
		_, k2, ok2 := keyTuple(p[1], columns)
		if !ok1 || !ok2 {
			t.Fatalf("keyTuple(%q) or keyTuple(%q) reported a null key", p[0], p[1])
		}
		if k1 == k2 {
			t.Errorf("keyTuple(%q) and keyTuple(%q) are the same key %q", p[0], p[1], k1)
		}
	}
	if tupleKey([]any{"a\x00b", "c"}) == tupleKey([]any{"a", "b\x00c"}) {
		t.Error(`tupleKey("a\x00b","c") collides with tupleKey("a","b\x00c")`)
	}
	if tupleKey([]any{"a", "b"}) == tupleKey([]any{"a\x00b"}) {
		t.Error("a two-value key collides with a one-value key")
	}
	// The same values read as different Go types (an int field and the
	// int64 a driver returns, []byte and string) still match.
	if tupleKey([]any{1, []byte("x")}) != tupleKey([]any{int64(1), "x"}) {
		t.Error("an int and an int64, or []byte and string, of one value no longer match")
	}
}
