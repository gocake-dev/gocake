package collection

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// documents is three documents keyed by name, in order.
func documents(texts ...string) Collection[string, string] {
	names := make([]string, len(texts))
	for i := range texts {
		names[i] = "document_" + string(rune('1'+i))
	}
	return ordered(names, texts)
}

// MapReduce builds an inverted index (which documents use each word):
// the mapper buckets documents by word, the reducer emits one result per
// bucket under the word.
//
// Ports: Collection/Iterator/MapReduceTest::testInvertedIndexCreation
func TestMapReduceInvertedIndex(t *testing.T) {
	docs := documents(
		"Dogs are the most amazing animal in history",
		"History is not only amazing but boring",
		"One thing that is not boring is dogs",
	)
	got, err := MapReduce(docs,
		func(text, doc string, e *Emitter[string, string, []string]) {
			for _, word := range strings.Fields(strings.ToLower(text)) {
				e.EmitIntermediate(doc, word)
			}
		},
		func(docs Collection[any, string], word string, e *Emitter[string, string, []string]) {
			e.EmitKey(docs.Unique(nil).ToList(), word)
		})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, got.Keys().ToList(), []any{
		"dogs", "are", "the", "most", "amazing", "animal", "in", "history",
		"is", "not", "only", "but", "boring", "one", "thing", "that",
	})
	index := got.ToMap()
	equal(t, index["dogs"], []string{"document_1", "document_3"})
	equal(t, index["is"], []string{"document_2", "document_3"})
	equal(t, index["are"], []string{"document_1"})
	equal(t, index["boring"], []string{"document_2", "document_3"})
}

// An intermediate value emitted under a key replaces the bucket's value
// under that key, so a bucket can hold each document once.
//
// Ports: Collection/Iterator/MapReduceTest::testSpecifyingKeyWhenEmittingIntermediate
func TestMapReduceIntermediateKey(t *testing.T) {
	docs := documents("one two three", "one three", "two four")
	got, err := MapReduce(docs,
		func(text, doc string, e *Emitter[string, string, map[any]string]) {
			for _, word := range strings.Fields(text) {
				e.EmitIntermediateKey(doc, word, doc)
			}
		},
		func(docs Collection[any, string], word string, e *Emitter[string, string, map[any]string]) {
			e.EmitKey(docs.ToMap(), word)
		})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, got.ToMap(), map[any]map[any]string{
		"one":   {"document_1": "document_1", "document_2": "document_2"},
		"two":   {"document_1": "document_1", "document_3": "document_3"},
		"three": {"document_1": "document_1", "document_2": "document_2"},
		"four":  {"document_3": "document_3"},
	})
}

// A mapper may emit results directly, with no reducer at all; emitting
// intermediate values with no reducer to read them is an error.
//
// Ports: Collection/Iterator/MapReduceTest::testEmitFinalInMapper, Collection/Iterator/MapReduceTest::testReducerRequired
func TestMapReduceWithoutReducer(t *testing.T) {
	data := ordered([]string{"a", "b"}, [][]string{{"one", "two"}, {"three", "four"}})
	got, err := MapReduce(data, func(words []string, _ string, e *Emitter[string, string, string]) {
		for _, w := range words {
			e.Emit(w)
		}
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, got.ToList(), []string{"one", "two", "three", "four"})
	equal(t, got.Keys().ToList(), []any{0, 1, 2, 3})

	_, err = MapReduce(data, func(words []string, _ string, e *Emitter[string, string, string]) {
		for _, w := range words {
			e.EmitIntermediate(w, "a")
		}
	}, nil)
	if !errors.Is(err, ErrNoReducer) {
		t.Fatalf("err = %v, want ErrNoReducer", err)
	}
}

// A key Go cannot hash is reported as an error instead of panicking, and
// unkeyed intermediate values follow the highest integer key, as PHP's
// $array[] does.
func TestMapReduceKeys(t *testing.T) {
	_, err := MapReduce(New([]int{1}), func(v, _ int, e *Emitter[int, int, int]) {
		e.EmitKey(v, []int{v})
	}, nil)
	if err == nil {
		t.Fatal("a slice key was accepted")
	}
	got, err := MapReduce(New([]int{1, 2, 3}), func(v, _ int, e *Emitter[string, int, []any]) {
		if v == 2 {
			e.EmitIntermediateKey(v, "all", 5)
			return
		}
		e.EmitIntermediate(v, "all")
	}, func(values Collection[any, int], _ string, e *Emitter[string, int, []any]) {
		e.Emit(values.Keys().ToList())
	})
	if err != nil {
		t.Fatal(err)
	}
	keys, _ := got.First()
	if !slices.Equal(keys, []any{0, 5, 6}) {
		t.Fatalf("keys = %v, want [0 5 6]", keys)
	}
}
