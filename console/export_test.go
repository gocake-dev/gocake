package console

// SetVersionForTest makes the help header show v and returns a function that
// restores the version.
func SetVersionForTest(v string) (restore func()) {
	old := version
	version = func() string { return v }
	return func() { version = old }
}
