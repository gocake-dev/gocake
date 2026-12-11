package connectiontest

import (
	"errors"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
)

// Ports: Database/Exception/QueryExceptionTest::testWithStringQuery, Database/Exception/QueryExceptionTest::testWithLoggedQueryWithoutDriver
//
// A query error that does not know its driver still shows the driver's
// message and the SQL, with no "[connection]" prefix, so an error log is
// readable for statements run outside a named connection.
func TestQueryErrorWithoutDriver(t *testing.T) {
	cause := errors.New("Table not found")
	e := &database.QueryError{Query: &database.LoggedQuery{Query: "SELECT * FROM missing_table"}, Err: cause}
	if e.ConnectionName() != "" {
		t.Errorf("ConnectionName() = %q, want empty", e.ConnectionName())
	}
	if e.QueryString() != "SELECT * FROM missing_table" {
		t.Errorf("QueryString() = %q", e.QueryString())
	}
	msg := e.Error()
	if !strings.Contains(msg, "Table not found") || !strings.Contains(msg, "SELECT * FROM missing_table") || strings.Contains(msg, "[") {
		t.Errorf("Error() = %q", msg)
	}

	empty := &database.QueryError{Err: errors.New("Connection refused")}
	if empty.ConnectionName() != "" || empty.QueryString() != "" || strings.Contains(empty.Error(), "[") {
		t.Errorf("a QueryError without a query: name %q, query %q, message %q", empty.ConnectionName(), empty.QueryString(), empty.Error())
	}
}

// Ports: Database/Exception/QueryExceptionTest::testWithLoggedQueryWithDriver
//
// With the driver known, the message starts with the connection's name, so
// an application with several connections can tell which one failed.
func TestQueryErrorWithDriver(t *testing.T) {
	for _, d := range loggedDrivers(t) {
		e := &database.QueryError{
			Query: &database.LoggedQuery{Driver: d, Query: "SELECT * FROM users"},
			Err:   errors.New("Table not found"),
		}
		if e.ConnectionName() != "test" {
			t.Errorf("%s: ConnectionName() = %q, want test", d.Name(), e.ConnectionName())
		}
		if e.QueryString() != "SELECT * FROM users" {
			t.Errorf("%s: QueryString() = %q", d.Name(), e.QueryString())
		}
		want := "[test] Table not found\nQuery: SELECT * FROM users"
		if e.Error() != want {
			t.Errorf("%s: Error() = %q, want %q", d.Name(), e.Error(), want)
		}
	}
}

// codedError is a driver error with a code, as a PDOException has one.
type codedError struct{ code int }

func (e *codedError) Error() string { return "Original error" }

// Ports: Database/Exception/QueryExceptionTest::testPreviousException
//
// The driver's error stays reachable through the query error, so a caller
// can still inspect its code (a SQLSTATE, a MySQL error number) with
// errors.As. Go errors have no code of their own: the code is the driver
// error's, not copied onto QueryError.
func TestQueryErrorKeepsTheDriverError(t *testing.T) {
	cause := &codedError{code: 42}
	var err error = &database.QueryError{Query: &database.LoggedQuery{Query: "SELECT 1"}, Err: cause}
	if !errors.Is(err, cause) {
		t.Fatalf("errors.Is(err, cause) = false; Unwrap() = %v", errors.Unwrap(err))
	}
	if got, ok := errors.AsType[*codedError](err); !ok || got.code != 42 {
		t.Errorf("errors.AsType found %v, %v; want the error with code 42", got, ok)
	}
}
