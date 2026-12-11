package testsuite

import "errors"

// Sentinel errors returned by testsuite helpers.
var (
	// ErrTestSuite is the base sentinel error for the testsuite package.
	ErrTestSuite = errors.New("testsuite error")

	// ErrFixtureNotFound is returned when a requested fixture name is not registered.
	ErrFixtureNotFound = errors.New("fixture not found")

	// ErrDuplicateFixture is returned when the same fixture is requested more than once.
	ErrDuplicateFixture = errors.New("duplicate fixture")

	// ErrInvalidFixture is returned when a fixture definition or record is invalid.
	ErrInvalidFixture = errors.New("invalid fixture")

	// ErrMissingFile is returned when a SQL or comparison file cannot be found.
	ErrMissingFile = errors.New("missing file")

	// ErrInvalidSchema is returned when a table schema cannot be loaded or described.
	ErrInvalidSchema = errors.New("invalid schema")

	// ErrNoResponse is returned when asserting on an HTTP response before a request was sent.
	ErrNoResponse = errors.New("no response set")

	// ErrNoMockResponse is returned by MockClient when no stub matches an outgoing request.
	ErrNoMockResponse = errors.New("no mock response registered")
)
