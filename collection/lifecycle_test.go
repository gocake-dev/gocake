package collection

import (
	"errors"
	"testing"
)

// A map read lazily cannot promise its size up front: a size taken when
// the collection was built made TakeLast skip to the wrong element after
// the map grew (FromMap(m).TakeLast(1) yielded the middle key).
func TestFromMapSizeFollowsTheMap(t *testing.T) {
	m := map[string]int{"a": 1, "b": 2}
	c := FromMap(m)
	m["c"] = 3
	equal(t, collect(c.TakeLast(1)), []pair{{"c", 3}})
	equal(t, c.Count(), 3)
	clear(m)
	equal(t, c.IsEmpty(), true)
}

// Close releases a source that was read only in part, so a cursor behind
// a Buffered collection is closed when the caller says so, not when the
// garbage collector gets round to it.
func TestBufferedCloseStopsTheSource(t *testing.T) {
	closed := false
	src := FromSeq(func(yield func(int) bool) {
		defer func() { closed = true }()
		for i := 0; ; i++ {
			if !yield(i) {
				return
			}
		}
	})
	b := src.Buffered()
	equal(t, b.Take(2).ToList(), []int{0, 1})
	if closed {
		t.Fatal("source stopped before Close")
	}
	b.Close()
	if !closed {
		t.Fatal("Close did not run the source's deferred cleanup")
	}
	// What was read stays readable; nothing more is read.
	equal(t, b.ToList(), []int{0, 1})
	b.Close()

	// Closing a buffer never read does not start its source.
	started := false
	unread := FromSeq(func(func(int) bool) { started = true }).Buffered()
	unread.Close()
	equal(t, unread.ToList(), []int{})
	if started {
		t.Fatal("Close started the source")
	}
}

// A panic in the source is the caller's to see: a later read must not
// treat the buffer as a complete, shorter collection.
func TestBufferedSourcePanicIsNotSilent(t *testing.T) {
	b := FromSeq(func(yield func(int) bool) {
		if !yield(1) {
			return
		}
		panic("cursor broke")
	}).Buffered()
	read := func() (got []int, recovered any) {
		defer func() { recovered = recover() }()
		for _, v := range b.All() {
			got = append(got, v)
		}
		return got, nil
	}
	for i := range 2 {
		got, r := read()
		if r != "cursor broke" {
			t.Fatalf("read %d: recovered %v, want the source's panic", i, r)
		}
		equal(t, got, []int{1})
	}
	// The buffered part can still be read on its own.
	equal(t, b.Take(1).ToList(), []int{1})
}

// The result of MapReduce is final: an emitter the mapper kept must not
// change it afterwards.
func TestMapReduceEmitterAfterRun(t *testing.T) {
	var kept *Emitter[string, int, int]
	res, err := MapReduce(New([]int{1, 2}), func(v int, _ int, e *Emitter[string, int, int]) {
		kept = e
		e.Emit(v)
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, emit := range map[string]func(){
		"Emit":              func() { kept.Emit(3) },
		"EmitKey":           func() { kept.EmitKey(3, "x") },
		"EmitIntermediate":  func() { kept.EmitIntermediate(3, "b") },
		"EmitIntermediateK": func() { kept.EmitIntermediateKey(3, "b", 1) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s after MapReduce returned did not panic", name)
				}
			}()
			emit()
		}()
	}
	equal(t, res.Values().ToList(), []int{1, 2})
	equal(t, res.Count(), 2)
}

// A bucket the reducer opens would never be reduced; that is an error,
// not a value that silently disappears.
func TestMapReduceReducerCannotOpenBuckets(t *testing.T) {
	_, err := MapReduce(New([]int{1, 2}),
		func(v int, _ int, e *Emitter[string, int, int]) { e.EmitIntermediate(v, "all") },
		func(values Collection[any, int], _ string, e *Emitter[string, int, int]) {
			e.EmitIntermediate(Sum(values), "late")
			e.Emit(Sum(values))
		})
	if !errors.Is(err, ErrIntermediateInReduce) {
		t.Fatalf("err = %v, want ErrIntermediateInReduce", err)
	}
}
