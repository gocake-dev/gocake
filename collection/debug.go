package collection

// DebugInfo is a summary of a collection for debugging and logging
// (CakePHP's __debugInfo). For a collection held in memory (made by
// [New], [FromMap], [Collection.Compile] or a grouping function) Count
// is its number of distinct keys and Items its elements, as ToMap
// returns them. A lazy collection (a step, [FromSeq], [FromSeq2], a
// buffer) is not read, because reading it could consume a one-shot
// source or run its callbacks: Lazy is true, Count is -1 and Items is
// nil.
type DebugInfo[K comparable, V any] struct {
	Count int
	Items map[K]V
	Lazy  bool
}

// DebugInfo returns the collection's debugging summary. Items holds at
// most limit elements, the first ones (a query result's
// App.ResultSetDebugLimit in CakePHP, 10 by default); a negative limit
// lists them all. Count counts every element whatever the limit.
func (c Collection[K, V]) DebugInfo(limit int) DebugInfo[K, V] {
	if c.seq != nil && !c.stored {
		return DebugInfo[K, V]{Count: -1, Lazy: true}
	}
	items := map[K]V{}
	for k, v := range c.All() {
		if limit >= 0 && len(items) >= limit {
			if _, ok := items[k]; !ok {
				continue
			}
		}
		items[k] = v
	}
	return DebugInfo[K, V]{Count: c.CountKeys(), Items: items}
}
