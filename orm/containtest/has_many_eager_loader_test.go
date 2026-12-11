package containtest

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// missingInOrder reports the parts missing from line, in order: each part
// must follow the previous one.
func missingInOrder(line string, parts ...string) []string {
	var missing []string
	rest := line
	for _, p := range parts {
		i := strings.Index(rest, p)
		if i < 0 {
			missing = append(missing, p)
			continue
		}
		rest = rest[i+len(p):]
	}
	return missing
}

// Ports: ORM/Association/HasManyTest::testEagerLoaderWithDefaults
// The association's own conditions and sort are part of the query that
// reads its targets, next to the condition on the sources' keys: a
// hasMany declared as "published articles, by id" never loads another.
func TestHasManyEagerLoaderWithDefaults(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, name := ormtest.SeedTales(t, kind, dsn)
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{
			Conditions: map[string]any{"Tales.title !=": "Second Article"},
			Sort:       map[string]string{"id": "DESC"},
		})
		lines := ormtest.LogQueries(t, name)
		got, err := penmen.Find().Contain("Tales").OrderByAsc("Authors.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		loader := lines("FROM tales")
		if len(loader) != 1 {
			t.Fatalf("queries reading tales: %q", loader)
		}
		if m := missingInOrder(loader[0], "WHERE (Tales.title != 'Second Article' AND Tales.author_id IN (1,2,3,4))", "ORDER BY id DESC"); m != nil {
			t.Errorf("loader query %q lacks %q", loader[0], m)
		}
		want := map[string][]int{"mariano": {3, 1}, "nate": {}, "larry": {}, "garrett": {}}
		for _, p := range got {
			ids := []int{}
			for _, tale := range p.Tales {
				ids = append(ids, tale.ID)
			}
			if !reflect.DeepEqual(ids, want[p.Name]) {
				t.Errorf("%s: tales %v, want %v", p.Name, ids, want[p.Name])
			}
		}
	})
}

// Ports: ORM/Association/HasManyTest::testEagerLoaderWithOverrides
// A contain's Conditions add to the association's, its Sort replaces the
// association's, its Fields are what is read, and a nested contain with
// fields of its own loads the targets' associations: each layer narrows
// the query, none loses what the association itself requires.
func TestHasManyEagerLoaderWithOverrides(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, name := ormtest.SeedTales(t, kind, dsn)
		notes := orm.NewTable[ormtest.Remark](orm.TableConfig{Alias: "Notes", Connection: name})
		orm.AddHasMany(tales, "Notes", notes, orm.HasManyConfig{ForeignKey: []string{"tale_id"}})
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{
			Conditions: map[string]any{"Tales.title !=": "Second Article"},
			Sort:       map[string]string{"id": "ASC"},
		})
		lines := ormtest.LogQueries(t, name)
		got, err := penmen.Find().
			ContainWithOptions("Tales", orm.ContainOptions{
				Conditions: map[string]any{"Tales.id !=": 3},
				Sort:       map[string]string{"title": "DESC"},
				Fields:     []string{"id", "title", "author_id"},
			}).
			ContainWithOptions("Tales.Notes", orm.ContainOptions{Fields: []string{"body", "tale_id"}}).
			OrderByAsc("Authors.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		loader := lines("FROM tales")
		if len(loader) != 1 {
			t.Fatalf("queries reading tales: %q", loader)
		}
		if m := missingInOrder(loader[0],
			"SELECT Tales.id AS Tales__id, Tales.title AS Tales__title, Tales.author_id AS Tales__author_id FROM tales Tales",
			"WHERE (Tales.title != 'Second Article' AND Tales.id != 3 AND Tales.author_id IN (1,2,3,4))",
			"ORDER BY title DESC"); m != nil {
			t.Errorf("loader query %q lacks %q", loader[0], m)
		}
		if strings.Contains(loader[0], "ORDER BY id") {
			t.Errorf("the association's sort was kept: %q", loader[0])
		}
		if n := len(lines("FROM notes")); n != 1 {
			t.Errorf("%d queries read notes, want 1", n)
		}
		mariano := got[0]
		if len(mariano.Tales) != 1 || mariano.Tales[0].ID != 1 {
			t.Fatalf("mariano's tales = %+v, want tale 1 only", mariano.Tales)
		}
		var bodies []string
		for _, n := range mariano.Tales[0].Notes {
			if n.ID != 0 {
				t.Errorf("note %+v has an id it did not select", n)
			}
			bodies = append(bodies, n.Body)
		}
		if !reflect.DeepEqual(bodies, []string{"one", "two"}) {
			t.Errorf("tale 1 notes = %v, want one, two", bodies)
		}
	})
}

// Ports: ORM/Association/HasManyTest::testEagerLoaderFieldsException
// Fields that leave out the foreign key still load the targets: the key
// is added to what is read, because without it no target could be given
// to its source.
func TestHasManyEagerLoaderAddsForeignKey(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, name := ormtest.SeedTales(t, kind, dsn)
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{})
		lines := ormtest.LogQueries(t, name)
		got, err := penmen.Find().
			ContainWithOptions("Tales", orm.ContainOptions{Fields: []string{"id", "title"}}).
			OrderByAsc("Authors.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		loader := lines("FROM tales")
		if len(loader) != 1 || missingInOrder(loader[0], "SELECT Tales.id AS Tales__id, Tales.title AS Tales__title, Tales.author_id AS Tales__author_id FROM tales") != nil {
			t.Errorf("loader queries %q, want author_id added after id and title", loader)
		}
		if ids := ormtest.TaleIDs(got[0].Tales); !reflect.DeepEqual(ids, []int{1, 3}) {
			t.Errorf("mariano's tales = %v, want 1 and 3", ids)
		}
	})
}

// Ports: ORM/Association/HasManyTest::testEagerLoaderWithQueryBuilder
// A contain's query builder may replace the selected fields, join another
// table and add conditions; the key filter is kept beside its
// conditions, so the builder narrows the targets and never widens them
// to other sources' rows.
func TestHasManyEagerLoaderWithQueryBuilder(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, name := ormtest.SeedTales(t, kind, dsn)
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{})
		lines := ormtest.LogQueries(t, name)
		got, err := penmen.Find().ContainWith("Tales", func(q orm.AnyQuery) orm.AnyQuery {
			typed, ok := orm.QueryOf[ormtest.Tale](q)
			if !ok {
				t.Fatalf("contain builder got %T", q)
			}
			return typed.Select("author_id").Join(database.JoinInner, "notes", "", nil).Where(map[string]any{"notes.id": 1}).Any()
		}).OrderByAsc("Authors.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		loader := lines("FROM tales")
		if len(loader) != 1 {
			t.Fatalf("queries reading tales: %q", loader)
		}
		if m := missingInOrder(loader[0],
			"SELECT Tales.author_id AS Tales__author_id FROM tales Tales INNER JOIN notes",
			"WHERE (Tales.author_id IN (1,2,3,4) AND notes.id = 1)"); m != nil {
			t.Errorf("loader query %q lacks %q", loader[0], m)
		}
		counts := map[string]int{}
		for _, p := range got {
			counts[p.Name] = len(p.Tales)
			for _, tale := range p.Tales {
				if tale.ID != 0 || tale.Title != "" || tale.AuthorID == nil || *tale.AuthorID != p.ID {
					t.Errorf("%s holds %+v, want only its author_id", p.Name, tale)
				}
			}
		}
		if want := map[string]int{"mariano": 2, "nate": 0, "larry": 1, "garrett": 0}; !reflect.DeepEqual(counts, want) {
			t.Errorf("tales per author = %v, want %v", counts, want)
		}
	})
}

// UniqueItem is CakePHP's UniqueItems fixture, a row of an article.
type UniqueItem struct {
	orm.Entity
	ID        int
	ArticleID int
}

// Paper is an article with its items.
type Paper struct {
	orm.Entity
	ID          int
	UniqueItems []UniqueItem
}

// Ports: ORM/Association/HasManyTest::testEagerLoaderConnectionRole
// A query sent to the read role (a replica) loads its associations from
// the read role too: reading the sources from the replica and their
// targets from the primary would mix two states of the data.
func TestHasManyEagerLoaderConnectionRole(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		readDSN := testdb.New(t, kind)
		config, err := datasource.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		readConfig, err := datasource.ParseDSN(readDSN)
		if err != nil {
			t.Fatal(err)
		}
		config["read"] = map[string]any{"database": readConfig["database"]}
		name := "orm_role_" + kind
		if err := datasource.SetConfig(name, config); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop(name) })
		c, err := datasource.Get(name)
		if err != nil {
			t.Fatal(err)
		}
		conn := c.(*database.Connection)
		replica, err := database.Open("orm_replica_"+kind, readDSN)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = replica.Close() })
		for _, db := range []*database.Connection{conn, replica} {
			for _, stmt := range []string{
				"CREATE TABLE unique_items (id INTEGER PRIMARY KEY, article_id INTEGER)",
				"CREATE TABLE papers (id INTEGER PRIMARY KEY)",
			} {
				if _, err := db.Execute(ctx, stmt); err != nil {
					t.Fatal(err)
				}
			}
		}
		for _, stmt := range []string{"INSERT INTO unique_items (id, article_id) VALUES (1, 1)", "INSERT INTO papers (id) VALUES (1)"} {
			if _, err := replica.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		papers := orm.NewTable[Paper](orm.TableConfig{Alias: "Articles", Table: "papers", Connection: name})
		items := orm.NewTable[UniqueItem](orm.TableConfig{Alias: "UniqueItems", Connection: name})
		orm.AddHasMany(papers, "UniqueItems", items, orm.HasManyConfig{ForeignKey: []string{"article_id"}, Strategy: orm.StrategySelect})

		q := papers.Find()
		if role := q.ConnectionRole(); role != database.RoleWrite {
			t.Fatalf("a find's role is %q; the test assumes write", role)
		}
		lines := ormtest.LogQueries(t, name)
		got, err := q.Contain("UniqueItems").UseReadRole().All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || len(got[0].UniqueItems) != 1 || got[0].UniqueItems[0].ID != 1 {
			t.Fatalf("papers = %+v, want paper 1 with item 1 from the replica", got)
		}
		for _, from := range []string{"FROM papers", "FROM unique_items"} {
			logged := lines(from)
			if len(logged) == 0 {
				t.Errorf("no query %s was logged", from)
			}
			for _, l := range logged {
				if !strings.Contains(l, "role=read") {
					t.Errorf("%s ran on another role: %q", from, l)
				}
			}
		}
	})
}
