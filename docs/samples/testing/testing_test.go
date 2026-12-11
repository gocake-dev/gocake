package testingsamples

import "testing"

func TestTestingSamples(t *testing.T) {
	AssertHealthEndpoint(t, NewHealthHandler())
}
