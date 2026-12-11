package collection

import (
	"math"
	"slices"
	"testing"
	"time"
)

// A chunk or window size can come from input (a page size, a batch
// size): Chunk, ChunkWithKeys and TakeLast must not reserve it up front,
// or a large size kills the process before a value is read.
func TestHugeSizesDoNotAllocate(t *testing.T) {
	equal(t, Chunk(New([]int{1}), math.MaxInt).ToList(), [][]int{{1}})
	equal(t, Chunk(New([]int{1, 2}), math.MaxInt).Count(), 1)
	equal(t, ChunkWithKeys(New([]int{1}), math.MaxInt).Count(), 1)
	equal(t, Chunk(FromSeq(slices.Values([]int{1, 2, 3})), math.MaxInt).ToList(), [][]int{{1, 2, 3}})
	equal(t, FromSeq(slices.Values([]int{1, 2, 3})).TakeLast(math.MaxInt).ToList(), []int{1, 2, 3})
	equal(t, chunks(math.MaxInt, math.MaxInt), 1)
	equal(t, chunks(math.MaxInt, 2), math.MaxInt/2+1)
	equal(t, chunks(4, 2), 2)
	equal(t, chunks(0, 3), 0)
}

// Nest is linear in the rows even when ids repeat: a repeated child is
// listed under its parent as often as it occurs but nested once, so
// duplicated rows (a join that repeats them) cannot make it exponential.
func TestNestRepeatedIdsIsLinear(t *testing.T) {
	rows := []row{{"id": 1, "parent_id": nil}}
	for level := 2; level <= 28; level++ {
		rows = append(rows, row{"id": level, "parent_id": level - 1}, row{"id": level, "parent_id": level - 1})
	}
	equal(t, len(rows), 55)
	start := time.Now()
	got := nestMaps(t, rows, "children")
	if d := time.Since(start); d > time.Second {
		t.Fatalf("Nest took %v", d)
	}
	equal(t, len(got), 1)
	depth, n := 0, got[0]
	for {
		kids := n["children"].([]row)
		if len(kids) == 0 {
			break
		}
		equal(t, len(kids), 2)
		depth++
		n = kids[0]
	}
	equal(t, depth, 27)
}

// A bucket Go cannot hash is the mapper's mistake, reported as an error
// by MapReduce, not a panic out of EmitIntermediate.
func TestEmitIntermediateUnhashableBucket(t *testing.T) {
	_, err := MapReduce(New([]int{1}), func(v int, _ int, e *Emitter[any, int, int]) {
		e.EmitIntermediate(v, []int{1})
	}, func(Collection[any, int], any, *Emitter[any, int, int]) {})
	if err == nil {
		t.Fatal("want an error for a slice bucket")
	}
}

// The size of a cartesian product can exceed MaxInt; it is then unknown
// rather than a wrapped (possibly negative or zero) number, and Count and
// IsEmpty agree with what iteration yields.
func TestCartesianProductSizeOverflow(t *testing.T) {
	row := make([]int, 1<<16)
	rows := [][]int{row, row, row, row, {1, 2}}
	c, err := CartesianProduct(New(rows))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, c.size, -1)
	equal(t, c.IsEmpty(), false)
	equal(t, c.Take(2).ToList(), [][]int{{0, 0, 0, 0, 1}, {0, 0, 0, 0, 2}})

	small, _ := CartesianProduct(New([][]int{{1, 2}, {3, 4, 5}}))
	equal(t, small.Count(), 6)
	equal(t, len(small.ToList()), 6)
	empty, _ := CartesianProduct(New([][]int{row, row, row, row, row, {}}))
	equal(t, empty.Count(), 0)
	equal(t, empty.IsEmpty(), true)
	equal(t, len(empty.ToList()), 0)
}
