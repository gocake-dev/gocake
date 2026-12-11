package containtest

import (
	"context"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// The tables of EagerLoaderTest: foo belongsTo clients; clients hasOne
// orders and belongsTo companies (organizations); orders belongsTo
// orderTypes and hasOne stuff (things); stuff belongsTo stuffTypes;
// companies belongsTo categories. Aliases are lower case as in the PHP
// test, so the SQL reads the same.
type elFoo struct {
	orm.Entity
	ID       int
	ClientID int
	Client   *elClient
}

type elClient struct {
	orm.Entity
	ID             int
	Name           string
	Phone          string
	CompanyID      int
	Telephone      string
	OrganizationID int
	Order          *elOrder
	Company        *elCompany
}

type elOrder struct {
	orm.Entity
	ID          int
	ClientID    int
	Total       string
	Placed      string
	OrderTypeID int
	OrderType   *elKind
	Stuff       *elStuff
}

type elStuff struct {
	orm.Entity
	ID          int
	OrderID     int
	StuffTypeID int
	StuffType   *elKind
}

type elCompany struct {
	orm.Entity
	ID         int
	CategoryID int
	Category   *elKind
}

// elKind is an order type, stuff type or category: an id alone.
type elKind struct {
	orm.Entity
	ID int
}

type elTables struct {
	foo        *orm.Table[elFoo]
	clients    *orm.Table[elClient]
	orders     *orm.Table[elOrder]
	stuff      *orm.Table[elStuff]
	companies  *orm.Table[elCompany]
	orderTypes *orm.Table[elKind]
	stuffTypes *orm.Table[elKind]
	categories *orm.Table[elKind]
}

// seedEagerLoader makes the tables with one row each, linked to one
// another, and the associations of EagerLoaderTest::setUp. companies is
// linked by clients.organization_id (the PHP test gives that foreign key
// as a contain option; gocake's contain has no foreign key option, so
// the association has it).
func seedEagerLoader(t *testing.T, kind, dsn string) elTables {
	t.Helper()
	name := ormtest.Connect(t, kind, dsn)
	c, _ := datasource.Get(name)
	conn := c.(*database.Connection)
	for _, stmt := range []string{
		"CREATE TABLE foo (id INTEGER PRIMARY KEY, client_id INTEGER)",
		"CREATE TABLE clients (id INTEGER PRIMARY KEY, name VARCHAR(50), phone VARCHAR(50), company_id INTEGER, telephone VARCHAR(50), organization_id INTEGER)",
		"CREATE TABLE orders (id INTEGER PRIMARY KEY, client_id INTEGER, total VARCHAR(50), placed VARCHAR(50), order_type_id INTEGER)",
		"CREATE TABLE order_types (id INTEGER PRIMARY KEY)",
		"CREATE TABLE things (id INTEGER PRIMARY KEY, order_id INTEGER, stuff_type_id INTEGER)",
		"CREATE TABLE stuff_types (id INTEGER PRIMARY KEY)",
		"CREATE TABLE organizations (id INTEGER PRIMARY KEY, category_id INTEGER)",
		"CREATE TABLE categories (id INTEGER PRIMARY KEY)",
		"INSERT INTO foo VALUES (1, 10)",
		"INSERT INTO clients VALUES (10, 'mark', '555', 30, '556', 30)",
		"INSERT INTO orders VALUES (20, 10, '9.99', '2026-01-02', 40)",
		"INSERT INTO order_types VALUES (40)",
		"INSERT INTO things VALUES (50, 20, 60)",
		"INSERT INTO stuff_types VALUES (60)",
		"INSERT INTO organizations VALUES (30, 70)",
		"INSERT INTO categories VALUES (70)",
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	tb := elTables{
		foo:        orm.NewTable[elFoo](orm.TableConfig{Alias: "foo", Table: "foo", Connection: name}),
		clients:    orm.NewTable[elClient](orm.TableConfig{Alias: "clients", Table: "clients", Connection: name}),
		orders:     orm.NewTable[elOrder](orm.TableConfig{Alias: "orders", Table: "orders", Connection: name}),
		stuff:      orm.NewTable[elStuff](orm.TableConfig{Alias: "stuff", Table: "things", Connection: name}),
		companies:  orm.NewTable[elCompany](orm.TableConfig{Alias: "companies", Table: "organizations", Connection: name}),
		orderTypes: orm.NewTable[elKind](orm.TableConfig{Alias: "orderTypes", Table: "order_types", Connection: name}),
		stuffTypes: orm.NewTable[elKind](orm.TableConfig{Alias: "stuffTypes", Table: "stuff_types", Connection: name}),
		categories: orm.NewTable[elKind](orm.TableConfig{Alias: "categories", Table: "categories", Connection: name}),
	}
	orm.AddBelongsTo(tb.foo, "clients", tb.clients, orm.BelongsToConfig{})
	orm.AddHasOne(tb.clients, "orders", tb.orders, orm.HasOneConfig{})
	orm.AddBelongsTo(tb.clients, "companies", tb.companies, orm.BelongsToConfig{ForeignKey: []string{"organization_id"}})
	orm.AddBelongsTo(tb.orders, "orderTypes", tb.orderTypes, orm.BelongsToConfig{})
	orm.AddHasOne(tb.orders, "stuff", tb.stuff, orm.HasOneConfig{})
	orm.AddBelongsTo(tb.stuff, "stuffTypes", tb.stuffTypes, orm.BelongsToConfig{})
	orm.AddBelongsTo(tb.companies, "categories", tb.categories, orm.BelongsToConfig{})
	return tb
}

// unquote drops the identifier quotes of every dialect from sql, so that
// one expectation reads the same on the three databases.
func unquote(sql string) string {
	return strings.NewReplacer(`"`, "", "`", "").Replace(sql)
}

// elSQL is q's SQL without identifier quotes.
func elSQL(t *testing.T, q interface {
	SQL(context.Context) (string, error)
}) string {
	t.Helper()
	sql, err := q.SQL(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return unquote(sql)
}

// selected is the list of "<expression> AS <alias>" of sql's SELECT.
func selected(sql string) []string {
	m := regexp.MustCompile(`^SELECT (.*?) FROM `).FindStringSubmatch(sql)
	if m == nil {
		return nil
	}
	return strings.Split(m[1], ", ")
}

// elContainAll contains the whole tree of EagerLoaderTest's contain.
func elContainAll(q *orm.Query[elFoo]) *orm.Query[elFoo] {
	return q.Contain("clients.orders.orderTypes", "clients.orders.stuff.stuffTypes", "clients.companies.categories")
}

// Ports: ORM/EagerLoaderTest::testContainToJoinsOneLevel, ORM/EagerLoaderTest::testNormalizedPath
// A tree of belongsTo and hasOne associations is read with one query:
// each table is LEFT JOINed on its key condition after the table it hangs
// from, and its row lands in the property path the contain names
// (client.order.order_type, client.order.stuff.stuff_type, ...), so a
// page can walk an entity's associations without further queries.
// gocake joins the levels breadth first (specs/orm-contain.md), CakePHP
// depth first; either order joins every table after its parent.
func TestEagerLoaderContainToJoinsOneLevel(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tb := seedEagerLoader(t, kind, dsn)
		q := elContainAll(tb.foo.Find())
		sql := elSQL(t, q)
		joins := []string{
			"LEFT JOIN clients clients ON clients.id = foo.client_id",
			"LEFT JOIN orders orders ON clients.id = orders.client_id",
			"LEFT JOIN order_types orderTypes ON orderTypes.id = orders.order_type_id",
			"LEFT JOIN things stuff ON orders.id = stuff.order_id",
			"LEFT JOIN stuff_types stuffTypes ON stuffTypes.id = stuff.stuff_type_id",
			"LEFT JOIN organizations companies ON companies.id = clients.organization_id",
			"LEFT JOIN categories categories ON categories.id = companies.category_id",
		}
		at := map[string]int{}
		for _, j := range joins {
			i := strings.Index(sql, j)
			if i < 0 {
				t.Fatalf("SQL lacks %q:\n%s", j, sql)
			}
			at[strings.Fields(j)[3]] = i
		}
		if strings.Count(sql, "JOIN") != len(joins) {
			t.Errorf("SQL has other joins:\n%s", sql)
		}
		for child, parent := range map[string]string{"orders": "clients", "orderTypes": "orders", "stuff": "orders", "stuffTypes": "stuff", "companies": "clients", "categories": "companies"} {
			if at[child] < at[parent] {
				t.Errorf("%s is joined before %s:\n%s", child, parent, sql)
			}
		}
		if strings.Count(sql, "SELECT") != 1 {
			t.Errorf("the tree should be read by one query:\n%s", sql)
		}
		found, err := q.All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(found) != 1 {
			t.Fatalf("found %d rows", len(found))
		}
		cl := found[0].Client
		if cl == nil || cl.Order == nil || cl.Order.OrderType == nil || cl.Order.Stuff == nil || cl.Order.Stuff.StuffType == nil ||
			cl.Company == nil || cl.Company.Category == nil {
			t.Fatalf("the tree is not hydrated: %+v", cl)
		}
		got := []int{cl.ID, cl.Order.ID, cl.Order.OrderType.ID, cl.Order.Stuff.ID, cl.Order.Stuff.StuffType.ID, cl.Company.ID, cl.Company.Category.ID}
		if want := []int{10, 20, 40, 50, 60, 30, 70}; !reflect.DeepEqual(got, want) {
			t.Errorf("ids along the paths = %v, want %v", got, want)
		}
	})
}

// Ports: ORM/EagerLoaderTest::testContainDotNotation
// Options given to a path stay with it when the same associations are
// contained again by other paths or with other options: the conditions
// of clients.companies.categories survive a later contain of clients.orders
// with fields, and the clients' sort does not replace anything below.
func TestEagerLoaderContainDotNotation(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tb := seedEagerLoader(t, kind, dsn)
		q := tb.foo.Find().
			Contain("clients.orders.stuff").
			ContainWithOptions("clients.companies.categories", orm.ContainOptions{Conditions: map[string]any{"categories.id >": 1}}).
			ContainWithOptions("clients.orders", orm.ContainOptions{Fields: []string{"total", "client_id"}}).
			ContainWithOptions("clients", orm.ContainOptions{Sort: map[string]any{"clients.name": "desc"}})
		if got := q.Contained(); !reflect.DeepEqual(got, []string{"clients"}) {
			t.Errorf("Contained() = %v, want [clients]", got)
		}
		sql := elSQL(t, q)
		for _, want := range []string{
			"LEFT JOIN things stuff ON orders.id = stuff.order_id",
			"LEFT JOIN categories categories ON (categories.id > ",
			" AND categories.id = companies.category_id)",
			"orders.total AS orders__total",
			"orders.client_id AS orders__client_id",
			"orders.id AS orders__id",
		} {
			if !strings.Contains(sql, want) {
				t.Errorf("SQL lacks %q:\n%s", want, sql)
			}
		}
		if strings.Contains(sql, "orders.placed") {
			t.Errorf("the orders' fields should be total and client_id (with the key):\n%s", sql)
		}
		found, err := q.All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		cl := found[0].Client
		if cl == nil || cl.Order == nil || cl.Order.Total != "9.99" || cl.Order.Placed != "" || cl.Order.Stuff == nil || cl.Company.Category == nil {
			t.Errorf("client = %+v, order = %+v", cl, cl.Order)
		}
	})
}

// Ports: ORM/EagerLoaderTest::testContainClosure, ORM/EagerLoaderTest::testContainSecondSignature, ORM/EagerLoaderTest::testContainMergeBuilders
// A builder can be given with the path (ContainWith, contain($name,
// $builder)) or as the QueryBuilder option, and either way the options
// of the deeper paths are kept; builders given in several calls for one
// association stack in call order, as each may add to the select.
func TestEagerLoaderContainBuilders(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tb := seedEagerLoader(t, kind, dsn)
		calls := 0
		builder := func(q orm.AnyQuery) orm.AnyQuery {
			calls++
			return q.Where(map[string]any{"clients.name": "mark"})
		}
		for _, q := range []*orm.Query[elFoo]{
			tb.foo.Find().Select("foo.id", "foo.client_id").
				ContainWithOptions("clients.orders.stuff", orm.ContainOptions{Fields: []string{"order_id"}}).
				ContainWith("clients", builder),
			tb.foo.Find().Select("foo.id", "foo.client_id").
				ContainWithOptions("clients.orders.stuff", orm.ContainOptions{Fields: []string{"order_id"}}).
				ContainWithOptions("clients", orm.ContainOptions{QueryBuilder: builder}),
		} {
			sql := elSQL(t, q)
			for _, want := range []string{"LEFT JOIN clients clients ON (clients.name = ", "stuff.order_id AS stuff__order_id", "stuff.id AS stuff__id"} {
				if !strings.Contains(sql, want) {
					t.Errorf("SQL lacks %q:\n%s", want, sql)
				}
			}
			if strings.Contains(sql, "stuff.stuff_type_id") {
				t.Errorf("stuff's fields were lost:\n%s", sql)
			}
		}
		if calls != 2 {
			t.Errorf("the builder ran %d times, want once per query", calls)
		}

		q := tb.foo.Find().Select("foo.id", "foo.client_id").
			ContainWith("clients", func(q orm.AnyQuery) orm.AnyQuery { return q.Select("name") }).
			ContainWith("clients", func(q orm.AnyQuery) orm.AnyQuery { return q.Select("phone") })
		want := []string{"foo.id AS foo__id", "foo.client_id AS foo__client_id", "clients.name AS clients__name", "clients.phone AS clients__phone", "clients.id AS clients__id"}
		if got := selected(elSQL(t, q)); !reflect.DeepEqual(got, want) {
			t.Errorf("selected %v\nwant %v", got, want)
		}
	})
}

// Ports: ORM/EagerLoaderTest::testContainToFieldsPredefined
// The fields a contain names are read under "<alias>__<column>" (a
// qualified name keeps its table), and the primary key of each joined
// table is added: without it an entity could not be told apart from a
// missing one, nor matched to what is loaded below it.
func TestEagerLoaderContainToFieldsPredefined(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tb := seedEagerLoader(t, kind, dsn)
		q := tb.foo.Find().Select("foo.id").
			ContainWithOptions("clients", orm.ContainOptions{Fields: []string{"name", "company_id", "clients.telephone"}}).
			ContainWithOptions("clients.orders", orm.ContainOptions{Fields: []string{"total", "placed"}})
		want := []string{
			"foo.id AS foo__id",
			"clients.name AS clients__name", "clients.company_id AS clients__company_id", "clients.telephone AS clients__telephone",
			"clients.id AS clients__id",
			"orders.total AS orders__total", "orders.placed AS orders__placed", "orders.id AS orders__id",
		}
		if got := selected(elSQL(t, q)); !reflect.DeepEqual(got, want) {
			t.Errorf("selected %v\nwant %v", got, want)
		}
	})
}

// Ports: ORM/EagerLoaderTest::testContainToFieldsDefault
// A query that selects nothing of its own reads every column of the
// contained joins; one that selects its own columns reads only the fields
// a contain names (with the key); NoFields (CakePHP's 'fields' => false)
// joins a table without reading it, while empty Fields read every column.
func TestEagerLoaderContainToFieldsDefault(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tb := seedEagerLoader(t, kind, dsn)
		clients := []string{"clients.id AS clients__id", "clients.name AS clients__name", "clients.phone AS clients__phone",
			"clients.company_id AS clients__company_id", "clients.telephone AS clients__telephone", "clients.organization_id AS clients__organization_id"}
		orders := []string{"orders.id AS orders__id", "orders.client_id AS orders__client_id", "orders.total AS orders__total",
			"orders.placed AS orders__placed", "orders.order_type_id AS orders__order_type_id"}
		foo := []string{"foo.id AS foo__id", "foo.client_id AS foo__client_id"}

		got := selected(elSQL(t, tb.foo.Find().Contain("clients.orders")))
		if want := append(append(append([]string{}, foo...), clients...), orders...); !reflect.DeepEqual(got, want) {
			t.Errorf("no selection: %v\nwant %v", got, want)
		}

		got = selected(elSQL(t, tb.foo.Find().Select("foo.id", "foo.client_id").
			Contain("clients.orders").ContainWithOptions("clients", orm.ContainOptions{Fields: []string{"name"}})))
		if want := append(append([]string{}, foo...), "clients.name AS clients__name", "clients.id AS clients__id"); !reflect.DeepEqual(got, want) {
			t.Errorf("own selection: %v\nwant %v", got, want)
		}

		q := tb.foo.Find().
			ContainWithOptions("clients", orm.ContainOptions{Fields: []string{}}).
			ContainWithOptions("clients.orders", orm.ContainOptions{NoFields: true})
		sql := elSQL(t, q)
		if want := append(append([]string{}, foo...), clients...); !reflect.DeepEqual(selected(sql), want) {
			t.Errorf("orders without fields: %v\nwant %v", selected(sql), want)
		}
		if !strings.Contains(sql, "LEFT JOIN orders orders ON") {
			t.Errorf("orders should still be joined:\n%s", sql)
		}
		found, err := q.All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if cl := found[0].Client; cl == nil || cl.Name != "mark" || cl.Order != nil {
			t.Errorf("client = %+v: read, with its order left out", cl)
		}
	})
}

// Ports: ORM/EagerLoaderTest::testNormalizedMatchingPath, ORM/EagerLoaderTest::testNormalizedDeepMatchingPath
// Matching reads each table of its path into _matchingData under the
// table's alias, side by side rather than nested: a deep path's last
// table is found under its own alias, as a template reads it.
func TestEagerLoaderMatchingPaths(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tb := seedEagerLoader(t, kind, dsn)
		rows, err := tb.foo.Find().Matching("clients").AllRows(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		md, _ := rows[0]["_matchingData"].(map[string]any)
		if c, _ := md["clients"].(map[string]any); c == nil || c["id"] != int64(10) {
			t.Errorf("_matchingData = %v, want clients", md)
		}
		rows, err = tb.foo.Find().Matching("clients.orders").AllRows(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		md, _ = rows[0]["_matchingData"].(map[string]any)
		c, _ := md["clients"].(map[string]any)
		o, _ := md["orders"].(map[string]any)
		if c == nil || o == nil || c["id"] != int64(10) || o["id"] != int64(20) || len(md) != 2 {
			t.Errorf("_matchingData = %v, want clients and orders side by side", md)
		}
		if _, nested := c["orders"]; nested {
			t.Errorf("orders nested under clients: %v", c)
		}
	})
}

// Ports: ORM/EagerLoaderTest::testClearContain, ORM/EagerLoaderTest::testSetMatchingReturnType
// ClearContain drops the contained associations and nothing else: a
// Matching filter set on the same query stays, so a controller can reset
// what is loaded without changing which rows are found. Matching returns
// the query it was called on, so calls chain.
func TestEagerLoaderClearContain(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tb := seedEagerLoader(t, kind, dsn)
		q := elContainAll(tb.foo.Find())
		if m := q.Matching("clients.orders"); m != q {
			t.Error("Matching should return the query it was called on")
		}
		q.ClearContain()
		if got := q.Contained(); len(got) != 0 {
			t.Errorf("Contained() = %v after ClearContain", got)
		}
		info := q.DebugInfo(context.Background())
		if len(info.Matching) != 1 || info.Matching[0].Path != "clients.orders" {
			t.Errorf("Matching = %+v, want clients.orders kept", info.Matching)
		}
		sql := elSQL(t, q)
		if !strings.Contains(sql, "INNER JOIN clients clients") || !strings.Contains(sql, "INNER JOIN orders orders") || strings.Contains(sql, "LEFT JOIN") {
			t.Errorf("SQL should keep the matching joins alone:\n%s", sql)
		}
	})
}

// Ports: ORM/EagerLoaderTest::testSetMatchingPreservesExistingQueryBuilder
// Matching an association again without a builder keeps the builder an
// earlier call gave it, so a later, plain Matching (from a finder, say)
// cannot silently drop a filter.
func TestEagerLoaderMatchingKeepsBuilder(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tb := seedEagerLoader(t, kind, dsn)
		called := false
		q := tb.foo.Find().Matching("clients", func(q orm.AnyQuery) orm.AnyQuery {
			called = true
			return q.Where(map[string]any{"clients.name": "nobody"})
		}).Matching("clients")
		found, err := q.All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if !called || len(found) != 0 {
			t.Errorf("builder called = %v, found %d: the first builder's filter should hold", called, len(found))
		}
	})
}
