package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestReviewSQLRebinding(t *testing.T) {
	query := `SELECT E'it\'s ? :x', $$? :x$$, $body$? :x$body$, ?`
	if got := rebindNumbered(query); got != strings.TrimSuffix(query, "?")+"$1" {
		t.Fatalf("rebind: %s", got)
	}
	b := &ValueBinder{}
	b.Bind(":x", 7, "")
	d, _ := NewDriver("Postgres", nil)
	sql, args, err := b.Positional(`SELECT E'it\'s :x', $$:x$$, :x`, d)
	if err != nil || len(args) != 1 || !strings.HasSuffix(sql, "?") {
		t.Fatalf("positional: %s %#v %v", sql, args, err)
	}
	_, args, err = b.Positional("SELECT `:x`", d)
	if err != nil || len(args) != 1 {
		t.Fatalf("postgres backticks hid placeholder: %v %v", args, err)
	}
	d, _ = NewDriver("Sqlite", nil)
	_, args, err = b.Positional(`SELECT '\', :x`, d)
	if err != nil || len(args) != 1 {
		t.Fatalf("SQLite backslash hid placeholder: %v %v", args, err)
	}
	d, _ = NewDriver("Mysql", nil)
	_, args, err = b.Positional(`SELECT 'it\'s :x', :x`, d)
	if err != nil || len(args) != 1 {
		t.Fatalf("mysql escape: %v %v", args, err)
	}
}

func TestReviewConditionKeyDepth(t *testing.T) {
	if _, _, ok := splitKey("f(" + strings.Repeat("(", 1_000_000) + "x" + strings.Repeat(")", 1_000_001)); ok {
		t.Fatal("unbounded condition nesting accepted")
	}
	if _, _, ok := splitKey("f(((x))) >"); !ok {
		t.Fatal("ordinary nesting refused")
	}
}

func TestReviewConverterBuildsOnlyUsedTypes(t *testing.T) {
	const name = "review-unused-type"
	calls := 0
	MapType(name, func(name string) Type { calls++; return NewStringType(name) })
	defer func() { typesMu.Lock(); delete(typeBuilders, name); delete(builtTypes, name); typesMu.Unlock() }()
	_ = newFieldTypeConverter(map[string]string{"n": "integer"}, nil)
	if calls != 0 {
		t.Fatalf("constructed unused type %d times", calls)
	}
}

type reviewConnector struct{ readErr error }

func (c reviewConnector) Connect(context.Context) (driver.Conn, error) {
	return reviewConn(c), nil
}
func (c reviewConnector) Driver() driver.Driver          { return c }
func (reviewConnector) Open(string) (driver.Conn, error) { return nil, errors.New("use connector") }

type reviewConn struct{ readErr error }

func (reviewConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not supported") }
func (reviewConn) Close() error                        { return nil }
func (reviewConn) Begin() (driver.Tx, error)           { return nil, errors.New("not supported") }
func (c reviewConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	return &reviewRows{readErr: c.readErr}, nil
}

type reviewRows struct {
	readErr error
	seen    bool
}

func (*reviewRows) Columns() []string { return []string{"count"} }
func (*reviewRows) Close() error      { return nil }
func (r *reviewRows) Next(values []driver.Value) error {
	if r.readErr != nil {
		return r.readErr
	}
	if r.seen {
		return io.EOF
	}
	r.seen = true
	values[0] = "invalid count"
	return nil
}

func TestReviewRowAndCountErrorsKeepLoggedQuery(t *testing.T) {
	failed := errors.New("row read failed")
	for _, readErr := range []error{failed, nil} {
		c, err := Open("review", "sqlite:///:memory:")
		if err != nil {
			t.Fatal(err)
		}
		c.db = sql.OpenDB(reviewConnector{readErr: readErr})
		t.Cleanup(func() { _ = c.Close() })
		q := c.SelectQuery().Select("n")
		_, err = q.Count(t.Context())
		var qe *QueryError
		if !errors.As(err, &qe) || qe.Query == nil || !strings.Contains(qe.Query.Query, "COUNT") {
			t.Fatalf("count error: %T %v", err, err)
		}
		if readErr != nil {
			_, err = q.All(t.Context())
			if !errors.As(err, &qe) || !errors.Is(err, failed) || qe.Query == nil {
				t.Fatalf("All row error: %T %v", err, err)
			}
			stmt, err := c.Query(t.Context(), "SELECT n")
			if err != nil {
				t.Fatal(err)
			}
			if stmt.Next() {
				t.Fatal("unexpected row")
			}
			if !errors.As(stmt.Err(), &qe) {
				t.Fatalf("rows.Err: %v", stmt.Err())
			}
			if err := stmt.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestReviewBindValuesPreservesOperandError(t *testing.T) {
	failed := errors.New("operand compilation failed")
	comparison := NewComparisonExpression(reviewOperandError{err: failed}, []any{1}, "", "=")
	if _, err := comparison.bindValues(&ValueBinder{}); !errors.Is(err, failed) {
		t.Fatalf("operand error lost: %v", err)
	}
}

type reviewDriver struct {
	Driver
	connection *Connection
	builds     *int
	t          *testing.T
}

func (d reviewDriver) Connector() (driver.Connector, error) {
	*d.builds++
	if !d.connection.mu.TryLock() {
		d.t.Error("connector built while holding connection mutex")
	} else {
		d.connection.mu.Unlock()
	}
	return reviewConnector{}, nil
}
func TestReviewConnectorOutsideLockAndReused(t *testing.T) {
	c, err := Open("review", "sqlite:///:memory:")
	if err != nil {
		t.Fatal(err)
	}
	builds := 0
	d := reviewDriver{Driver: c.driver, connection: c, builds: &builds, t: t}
	c.driver = d
	c.readDriver = d
	defer func() { _ = c.Close() }()
	for range 2 {
		if err := c.Connect(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if builds != 1 {
		t.Fatalf("connector built %d times", builds)
	}
}

type reviewOperandError struct{ err error }

func (e reviewOperandError) SQL(*ValueBinder) (string, error) { return "", e.err }
func (reviewOperandError) Traverse(func(Expression))          {}
func (e reviewOperandError) Clone() Expression                { return e }
