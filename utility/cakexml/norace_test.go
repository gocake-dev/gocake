//go:build !race

package cakexml

// slowdown scales the time limits of the linearity tests (see
// race_test.go).
const slowdown = 1
