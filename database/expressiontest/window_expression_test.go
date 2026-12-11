package expressiontest

import (
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
)

func newWindow() *database.WindowExpression { return database.NewWindowExpression("") }

// An empty window writes nothing, so OVER () is the whole partition; empty
// partitions and orders add nothing rather than an empty clause.
//
// Ports: Database/Expression/WindowExpressionTest::testEmptyWindow
func TestWindowExpressionEmpty(t *testing.T) {
	w := newWindow()
	dbtest.CheckSQL(t, w, "")
	w.Partition("").OrderBy([]any{})
	dbtest.CheckSQL(t, w, "")
}

// Partitions split the rows a window function sees; they accumulate and
// may be names, expressions, or built by a func.
//
// Ports: Database/Expression/WindowExpressionTest::testPartitions
func TestWindowExpressionPartitions(t *testing.T) {
	w := newWindow().Partition("test")
	dbtest.CheckSQL(t, w, "PARTITION BY test")
	w.Partition(database.NewIdentifierExpression("identifier"))
	dbtest.CheckSQL(t, w, "PARTITION BY test, identifier")

	agg := func() *database.AggregateExpression {
		return database.NewAggregateExpression("MyAggregate", []any{"param"}, nil, "")
	}
	dbtest.CheckSQL(t, newWindow().Partition(agg()), "PARTITION BY MyAggregate(:param0)")
	w = newWindow().Partition(func(expr *database.QueryExpression) any {
		return expr.Add(agg(), nil)
	})
	dbtest.CheckSQL(t, w, "PARTITION BY MyAggregate(:param0)")
	dbtest.CheckSQL(t, newWindow().Partition([]string{"a", "b"}), "PARTITION BY a, b")
}

// A partition or order given as a string is written unquoted, so anything
// but a simple name must be refused, or a window could carry SQL.
//
// Ports: Database/Expression/WindowExpressionTest::testPartitionsInvalid, Database/Expression/WindowExpressionTest::testOrderbyInvalid
func TestWindowExpressionPartitionsAndOrderInvalid(t *testing.T) {
	for _, part := range []any{"invalid with spaces", "invalid\nnewline", "invalid\rreturn", []any{"invalid array"}, []any{"ok", "invalid value"}, 42} {
		dbtest.CheckInvalid(t, "partition", newWindow().Partition(part))
		dbtest.CheckInvalid(t, "order", newWindow().OrderBy(part))
	}
	if newWindow().Partition("a b").Err() == nil {
		t.Error("Err() is nil after an invalid partition")
	}
}

// The order of a window decides what ROW_NUMBER, LAG and running totals
// see; fields accumulate across calls and funcs.
//
// Ports: Database/Expression/WindowExpressionTest::testOrderBy, Database/Expression/WindowExpressionTest::testOrderDeprecated
func TestWindowExpressionOrderBy(t *testing.T) {
	w := newWindow().OrderBy("test")
	dbtest.CheckSQL(t, w, "ORDER BY test")
	w.OrderBy(map[string]any{"test2": "DESC"})
	dbtest.CheckSQL(t, w, "ORDER BY test, test2 DESC")
	w.Partition("test")
	dbtest.CheckSQL(t, w, "PARTITION BY test ORDER BY test, test2 DESC")

	w = newWindow().
		OrderBy(func(*database.QueryExpression) any { return "test" }).
		OrderBy(func(expr *database.QueryExpression) any {
			return []any{expr.Add("test2", nil), database.NewOrderClauseExpression(database.NewIdentifierExpression("test3"), "DESC")}
		})
	dbtest.CheckSQL(t, w, "ORDER BY test, test2, test3 DESC")
}

// Frames bound the rows around the current one; nil (or Unbounded) is
// UNBOUNDED, 0 the current row, an Expression an interval.
//
// Ports: Database/Expression/WindowExpressionTest::testRange
func TestWindowExpressionRange(t *testing.T) {
	cases := []struct {
		start, end any
		want       string
	}{
		{nil, 0, "RANGE BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW"},
		{0, 0, "RANGE BETWEEN CURRENT ROW AND CURRENT ROW"},
		{2, 0, "RANGE BETWEEN 2 PRECEDING AND CURRENT ROW"},
		{nil, nil, "RANGE BETWEEN UNBOUNDED PRECEDING AND UNBOUNDED FOLLOWING"},
		{database.Unbounded, database.Unbounded, "RANGE BETWEEN UNBOUNDED PRECEDING AND UNBOUNDED FOLLOWING"},
		{0, nil, "RANGE BETWEEN CURRENT ROW AND UNBOUNDED FOLLOWING"},
		{1, 2, "RANGE BETWEEN 1 PRECEDING AND 2 FOLLOWING"},
		{
			database.NewQueryExpression("'1 day'", nil, ""), database.NewQueryExpression("'10 days'", nil, ""),
			"RANGE BETWEEN '1 day' PRECEDING AND '10 days' FOLLOWING",
		},
	}
	for _, c := range cases {
		dbtest.CheckSQL(t, newWindow().Range(c.start, c.end), c.want)
	}
	dbtest.CheckSQL(t, newWindow().Frame(database.FrameRange, 2, database.Preceding, 1, database.Preceding),
		"RANGE BETWEEN 2 PRECEDING AND 1 PRECEDING")
}

// ROWS and GROUPS count rows and peer groups; they take counts only.
//
// Ports: Database/Expression/WindowExpressionTest::testRows, Database/Expression/WindowExpressionTest::testGroups
func TestWindowExpressionRowsAndGroups(t *testing.T) {
	u := database.Unbounded
	cases := []struct {
		start, end int
		want       string
	}{
		{u, 0, "BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW"},
		{0, 0, "BETWEEN CURRENT ROW AND CURRENT ROW"},
		{2, 0, "BETWEEN 2 PRECEDING AND CURRENT ROW"},
		{u, u, "BETWEEN UNBOUNDED PRECEDING AND UNBOUNDED FOLLOWING"},
		{0, u, "BETWEEN CURRENT ROW AND UNBOUNDED FOLLOWING"},
		{1, 2, "BETWEEN 1 PRECEDING AND 2 FOLLOWING"},
	}
	for _, c := range cases {
		dbtest.CheckSQL(t, newWindow().Rows(c.start, c.end), "ROWS "+c.want)
		dbtest.CheckSQL(t, newWindow().Groups(c.start, c.end), "GROUPS "+c.want)
	}
	dbtest.CheckSQL(t, newWindow().Frame(database.FrameRows, 2, database.Preceding, 1, database.Preceding),
		"ROWS BETWEEN 2 PRECEDING AND 1 PRECEDING")
	dbtest.CheckSQL(t, newWindow().Frame(database.FrameGroups, 2, database.Preceding, 1, database.Preceding),
		"GROUPS BETWEEN 2 PRECEDING AND 1 PRECEDING")
	dbtest.CheckInvalid(t, "negative row count", newWindow().Rows(-2, 0))
}

// invalidFrameStrings are frame parts that are not simple names: written
// unquoted, each would let a caller's string into the SQL.
var invalidFrameStrings = [][2]string{
	{"no way", "ok"}, {"no-way", "ok"}, {"no-way", "no way"}, {"ok", "\n"},
	{"\r", "\n"}, {"\n", "\r"}, {" ", " "}, {"DROP TABLE users", ""}, {"", "DROP TABLE users"},
}

// The frame type, offsets and directions are written into the SQL as they
// are, so each is held to its known words or a simple name.
//
// Ports: Database/Expression/WindowExpressionTest::testFrameInvalidType, Database/Expression/WindowExpressionTest::testFrameInvalidStartEnd, Database/Expression/WindowExpressionTest::testFrameInvalidDirection, Database/Expression/WindowExpressionTest::testFrameInvalidPartitionOrderBy, Database/Expression/WindowExpressionTest::testFrameRange
func TestWindowExpressionFrameInvalid(t *testing.T) {
	for _, c := range invalidFrameStrings {
		start, end := c[0], c[1]
		dbtest.CheckInvalid(t, "type "+start, newWindow().Frame(start, 1, database.Preceding, 2, database.Preceding))
		dbtest.CheckInvalid(t, "offsets "+start+"/"+end, newWindow().Frame(database.FrameRows, start, database.Preceding, end, database.Preceding))
		dbtest.CheckInvalid(t, "directions "+start+"/"+end, newWindow().Frame(database.FrameRows, 1, start, 2, end))
		dbtest.CheckInvalid(t, "partition/order "+start+"/"+end, newWindow().Partition(start).OrderBy(end))
		dbtest.CheckInvalid(t, "range "+start+"/"+end, newWindow().Range(start, end))
	}
	dbtest.CheckInvalid(t, "offset type", newWindow().Range(1.5, 0))
}

// An exclusion narrows a frame; without a frame there is nothing to narrow
// and nothing is written.
//
// Ports: Database/Expression/WindowExpressionTest::testExclusion
func TestWindowExpressionExclusion(t *testing.T) {
	dbtest.CheckSQL(t, newWindow().ExcludeCurrent(), "")
	base := "RANGE BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW EXCLUDE "
	dbtest.CheckSQL(t, newWindow().Range(nil, 0).ExcludeCurrent(), base+"CURRENT ROW")
	dbtest.CheckSQL(t, newWindow().Range(nil, 0).ExcludeGroup(), base+"GROUP")
	dbtest.CheckSQL(t, newWindow().Range(nil, 0).ExcludeTies(), base+"TIES")
}

// The clauses come out in the order SQL requires, whatever order they were
// set in.
//
// Ports: Database/Expression/WindowExpressionTest::testCombined
func TestWindowExpressionCombined(t *testing.T) {
	frame := "RANGE BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW"
	dbtest.CheckSQL(t, newWindow().Partition("test").Range(nil, 0), "PARTITION BY test "+frame)
	dbtest.CheckSQL(t, newWindow().OrderBy("test").Range(nil, 0), "ORDER BY test "+frame)
	dbtest.CheckSQL(t, newWindow().Range(nil, 0).OrderBy("test").Partition("test"), "PARTITION BY test ORDER BY test "+frame)
	dbtest.CheckSQL(t, newWindow().Partition("test").OrderBy("test").Range(nil, 0).ExcludeCurrent(),
		"PARTITION BY test ORDER BY test "+frame+" EXCLUDE CURRENT ROW")
}

// A window that only names a window defined on the query is written
// without parentheses (OVER name); one that refines it is not named-only.
// The name is unquoted, so it must be a plain word.
//
// Ports: Database/Expression/WindowExpressionTest::testNamedWindow
func TestWindowExpressionNamed(t *testing.T) {
	w := newWindow()
	if w.IsNamedOnly() {
		t.Error("anonymous window is named-only")
	}
	w.Name("name")
	if !w.IsNamedOnly() {
		t.Error("named window is not named-only")
	}
	dbtest.CheckSQL(t, w, "name")
	w.Name("new_name")
	dbtest.CheckSQL(t, w, "new_name")
	w.OrderBy("test")
	if w.IsNamedOnly() {
		t.Error("ordered window is named-only")
	}
	dbtest.CheckSQL(t, w, "new_name ORDER BY test")
	dbtest.CheckInvalid(t, "name", database.NewWindowExpression("w) OR (1"))
}

// The ORM and the drivers rewrite a tree through Traverse, so every part of
// a window (its name, partitions, order and frame offsets) must be reached.
//
// Ports: Database/Expression/WindowExpressionTest::testTraverse
func TestWindowExpressionTraverse(t *testing.T) {
	day := database.NewQueryExpression("'1 day'", nil, "")
	w := database.NewWindowExpression("test1").Partition("test2").OrderBy("test3").Range(day, 0)
	visited := dbtest.VisitAll(w)
	if len(visited) != 4 {
		t.Fatalf("visited %d: %#v", len(visited), visited)
	}
	if id, ok := visited[0].(*database.IdentifierExpression); !ok || id.Identifier() != "test1" {
		t.Errorf("[0] = %#v", visited[0])
	}
	if id, ok := visited[1].(*database.IdentifierExpression); !ok || id.Identifier() != "test2" {
		t.Errorf("[1] = %#v", visited[1])
	}
	if o, ok := visited[2].(*database.OrderByExpression); !ok || dbtest.MustSQL(t, o) != "ORDER BY test3" {
		t.Errorf("[2] = %#v", visited[2])
	}
	if visited[3] != day {
		t.Errorf("[3] = %#v", visited[3])
	}
	days := database.NewQueryExpression("'10 days'", nil, "")
	w.Range(day, days)
	visited = dbtest.VisitAll(w)
	if len(visited) != 5 || visited[3] != day || visited[4] != days {
		t.Errorf("visited %#v", visited)
	}
}

// A query clones its windows when it is copied; changing the copy must not
// change the original.
//
// Ports: Database/Expression/WindowExpressionTest::testCloning
func TestWindowExpressionCloning(t *testing.T) {
	pairs := []struct {
		original *database.WindowExpression
		change   func(*database.WindowExpression)
	}{
		{newWindow().Name("test"), func(w *database.WindowExpression) { w.Name("test2") }},
		{newWindow().Partition("test"), func(w *database.WindowExpression) { w.Partition("new") }},
		{newWindow().OrderBy("test"), func(w *database.WindowExpression) { w.OrderBy("new") }},
		{newWindow().Rows(0, database.Unbounded), func(w *database.WindowExpression) { w.Rows(0, 0) }},
	}
	for _, p := range pairs {
		before := dbtest.MustSQL(t, p.original)
		c := p.original.Clone().(*database.WindowExpression)
		p.change(c)
		if after := dbtest.MustSQL(t, p.original); after != before || after == dbtest.MustSQL(t, c) {
			t.Errorf("original %q became %q, copy %q", before, after, dbtest.MustSQL(t, c))
		}
	}
	day := database.NewQueryExpression("'1 day'", nil, "")
	w := newWindow().Range(day, 0)
	c := w.Clone().(*database.WindowExpression)
	day.Add("'2 days'", nil)
	if got := dbtest.MustSQL(t, c); got != "RANGE BETWEEN '1 day' PRECEDING AND CURRENT ROW" {
		t.Errorf("copy shares its frame offset: %q", got)
	}
}

// An ORDER BY field with a direction: anything but "asc" (in any case) is
// DESC, so a direction cannot carry SQL.
func TestOrderClauseExpression(t *testing.T) {
	dbtest.CheckSQL(t, database.NewOrderClauseExpression("title", "asc"), "title ASC")
	dbtest.CheckSQL(t, database.NewOrderClauseExpression(database.NewIdentifierExpression("id"), "desc; DROP"), "id DESC")
	o := database.NewOrderClauseExpression(database.NewIdentifierExpression("id"), "ASC")
	if v := dbtest.VisitAll(o); len(v) != 1 {
		t.Errorf("visited %#v", v)
	}
}
