package connectiontest

import (
	"context"
	"log/slog"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cakelog"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

type stringableMsg struct{ s string }

func (m stringableMsg) String() string { return m.s }

// Ports: Database/Log/QueryLoggerTest::testLogFunction, Database/Log/QueryLoggerTest::testLogFunctionStringable, Database/Log/QueryLoggerTest::testLogConnection
//
// NewQueryLogger routes logged queries and stringable messages through
// cakelog under the queriesLog and cake.database.queries scopes with the
// configured connection name prefix.
func TestQueryLoggerWithCakeLog(t *testing.T) {
	ctx := context.Background()
	reg := &cakelog.Log{}
	e1 := &cakelog.ArrayLog{}
	e2 := &cakelog.ArrayLog{}
	eOther := &cakelog.ArrayLog{}

	if err := reg.SetConfig("queryLoggerTest", cakelog.Config{Engine: e1, Scopes: []string{"queriesLog"}}); err != nil {
		t.Fatal(err)
	}
	if err := reg.SetConfig("newScope", cakelog.Config{Engine: e2, Scopes: []string{"cake.database.queries"}}); err != nil {
		t.Fatal(err)
	}
	if err := reg.SetConfig("queryLoggerTest2", cakelog.Config{Engine: eOther, Scopes: []string{"foo"}}); err != nil {
		t.Fatal(err)
	}

	// testLogFunction: query routes to both query scopes, not unrelated scope.
	logger := database.NewQueryLogger(reg.SlogHandler(), "")
	q := &database.LoggedQuery{
		Query: "SELECT a FROM b where a = ? AND b = ? AND c = ?",
		Params: []database.LoggedParam{
			{Value: "string"},
			{Value: "3"},
			{Value: nil},
		},
	}
	logger.LogAttrs(ctx, slog.LevelDebug, q.String(), slog.Any("query", q))
	if got := len(e1.Read()); got != 1 {
		t.Errorf("queriesLog count = %d, want 1", got)
	}
	if got := len(e2.Read()); got != 1 {
		t.Errorf("cake.database.queries count = %d, want 1", got)
	}
	if got := len(eOther.Read()); got != 0 {
		t.Errorf("foo scope count = %d, want 0", got)
	}

	// testLogFunctionStringable: a fmt.Stringer message is logged under queriesLog.
	e1.Clear()
	msg := stringableMsg{s: "FooBar"}
	logger.LogAttrs(ctx, slog.LevelDebug, msg.String(), slog.Any("query", nil))
	lines := e1.Read()
	if len(lines) != 1 || !strings.Contains(lines[0], "FooBar") {
		t.Errorf("stringable log = %v, want FooBar", lines)
	}

	// testLogConnection: connection name is included in the formatted line.
	e1.Clear()
	connLogger := database.NewQueryLogger(reg.SlogHandler(), "test")
	connLogger.LogAttrs(ctx, slog.LevelDebug, "", slog.Any("query", &database.LoggedQuery{Query: "SELECT a"}))
	lines = e1.Read()
	if len(lines) != 1 || !strings.Contains(lines[0], "connection=test role= duration=") {
		t.Errorf("connection log = %v, want connection=test role= duration=", lines)
	}
}

// Ports: Database/DriverTest::testExecuteNoParams, Database/DriverTest::testExecuteWithBinding
//
// Executing statements with and without bound parameters logs formatted
// query lines (connection, role, duration, rows, interpolated SQL) to
// cakelog's query-scoped engine across SQLite, MySQL and PostgreSQL.
func TestDriverExecuteLogsToCakeLog(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		reg := &cakelog.Log{}
		arr := &cakelog.ArrayLog{}
		if err := reg.SetConfig("queries", cakelog.Config{Engine: arr, Scopes: []string{"queriesLog"}}); err != nil {
			t.Fatal(err)
		}

		c := dbtest.Open(t, dsn)
		c.SetLogger(database.NewQueryLogger(reg.SlogHandler(), "test"))

		if _, err := c.Execute(ctx, "CREATE TABLE ql_items (id INTEGER PRIMARY KEY, a INTEGER, b VARCHAR(32))"); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Execute(ctx, "INSERT INTO ql_items (id, a, b) VALUES (1, 1, '2013-01-01'), (2, 1, '2013-01-01'), (3, 1, '2013-01-01')"); err != nil {
			t.Fatal(err)
		}

		// testExecuteNoParams
		arr.Clear()
		if _, err := c.Execute(ctx, "UPDATE ql_items SET a = 2"); err != nil {
			t.Fatal(err)
		}
		msgs := arr.Read()
		if len(msgs) != 1 {
			t.Fatalf("no-params messages = %v, want 1", msgs)
		}
		reNoParams := regexp.MustCompile(`^debug: connection=\S+ role=\S* duration=[\d.]+ rows=3 UPDATE ql_items SET a = 2$`)
		if !reNoParams.MatchString(msgs[0]) {
			t.Errorf("logged line = %q, want match %s", msgs[0], reNoParams)
		}

		// testExecuteWithBinding
		arr.Clear()
		day := time.Date(2013, 1, 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
		if _, err := c.Execute(ctx, "UPDATE ql_items SET a = ? WHERE b = ?", 5, day); err != nil {
			t.Fatal(err)
		}
		msgs = arr.Read()
		if len(msgs) != 1 {
			t.Fatalf("bound-params messages = %v, want 1", msgs)
		}
		if !strings.Contains(msgs[0], "rows=3") || !strings.Contains(msgs[0], "SET a = 5") || !strings.Contains(msgs[0], "'2013-01-01'") {
			t.Errorf("bound logged line = %q", msgs[0])
		}
	})
}
