package collection

import "slices"

// Number is the type of the values Sum, Avg and Median read: Go's
// integer and floating-point types and types based on them.
type Number interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr |
		~float32 | ~float64
}

// Sum returns the sum of the values, 0 for an empty collection. To sum a
// property of the elements, Map them first.
func Sum[K comparable, N Number](c Collection[K, N]) N {
	var sum N
	for _, v := range c.All() {
		sum += v
	}
	return sum
}

// Avg returns the arithmetic mean of the values; ok is false for an
// empty collection.
func Avg[K comparable, N Number](c Collection[K, N]) (avg float64, ok bool) {
	var sum float64
	n := 0
	for _, v := range c.All() {
		sum += float64(v)
		n++
	}
	if n == 0 {
		return 0, false
	}
	return sum / float64(n), true
}

// Median returns the middle value in sorted order, or the mean of the two
// middle values when there is an even number of them; ok is false for an
// empty collection.
func Median[K comparable, N Number](c Collection[K, N]) (median float64, ok bool) {
	values := c.ToList()
	if len(values) == 0 {
		return 0, false
	}
	slices.Sort(values)
	middle := len(values) / 2
	if len(values)%2 == 1 {
		return float64(values[middle]), true
	}
	return (float64(values[middle-1]) + float64(values[middle])) / 2, true
}
