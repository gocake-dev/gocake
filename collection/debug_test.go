package collection

import (
	"iter"
	"reflect"
	"testing"
)

// A collection printed in a log or a debugger shows its items when they
// are in memory, and shows the same items again on a second look; a
// collection over a one-shot source (a generator, a database cursor) or
// with a callback that fails is described without being read, so that
// debugging never consumes the data or runs the callback.
//
// Ports: Collection/CollectionTest::testDebug
func TestDebugInfo(t *testing.T) {
	items := []int{1, 2, 3}
	c := New(items)
	want := DebugInfo[int, int]{Count: 3, Items: map[int]int{0: 1, 1: 2, 2: 3}}
	for range 2 {
		if got := c.DebugInfo(-1); !reflect.DeepEqual(got, want) {
			t.Errorf("DebugInfo = %+v, want %+v", got, want)
		}
	}

	// A one-shot source (PHP's NoRewindIterator) is not read, twice over.
	next, stop := iter.Pull(func(yield func(int) bool) {
		for _, v := range items {
			if !yield(v) {
				return
			}
		}
	})
	defer stop()
	once := FromSeq(func(yield func(int) bool) {
		for {
			v, ok := next()
			if !ok || !yield(v) {
				return
			}
		}
	})
	lazyInfo := DebugInfo[int, int]{Count: -1, Lazy: true}
	for range 2 {
		if got := once.DebugInfo(-1); !reflect.DeepEqual(got, lazyInfo) {
			t.Errorf("one-shot DebugInfo = %+v", got)
		}
	}
	equal(t, once.ToList(), items)

	// A filter that fails (PHP's CallbackFilterIterator throwing) is not run.
	failing := c.Filter(func(int, int) bool { panic("filter called") })
	if got := failing.DebugInfo(-1); !reflect.DeepEqual(got, lazyInfo) {
		t.Errorf("filter DebugInfo = %+v", got)
	}

	// Compiling a lazy collection makes it listable; the zero value is empty.
	if got := c.Filter(func(v, _ int) bool { return v > 1 }).Compile().DebugInfo(-1); !reflect.DeepEqual(got, DebugInfo[int, int]{Count: 2, Items: map[int]int{1: 2, 2: 3}}) {
		t.Errorf("compiled DebugInfo = %+v", got)
	}
	if got := (Collection[string, int]{}).DebugInfo(-1); !reflect.DeepEqual(got, DebugInfo[string, int]{Items: map[string]int{}}) {
		t.Errorf("zero DebugInfo = %+v", got)
	}
}
