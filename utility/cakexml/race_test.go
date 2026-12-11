//go:build race

package cakexml

// slowdown scales the time limits of the linearity tests: the race
// detector makes the parser about ten times slower.
const slowdown = 10
