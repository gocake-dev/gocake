package treetest

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormdb"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

type numberTree struct {
	orm.Entity
	ID                  int
	Name                string
	ParentID            *int
	Lft                 *int
	Rght                *int
	Depth               *int
	FriendlyTree        *numberTree         `orm:"friendly_tree"`
	NumberTreesArticles []numberTreeArticle `orm:"number_trees_articles"`
}

type menuLinkTree struct {
	orm.Entity
	ID       int
	Menu     string
	Lft      *int
	Rght     *int
	ParentID *int
	URL      string `orm:"url"`
	Title    string
}

type numberTreeArticle struct {
	orm.Entity
	ID           int
	NumberTreeID int
	Title        string
	Body         string
	Published    string
}

func intp(n int) *int { return &n }

func autoIncPK(kind string) string {
	switch kind {
	case "mysql":
		return "INTEGER PRIMARY KEY AUTO_INCREMENT"
	case "postgres":
		return "SERIAL PRIMARY KEY"
	default:
		return "INTEGER PRIMARY KEY AUTOINCREMENT"
	}
}

func seedNumberTrees(t *testing.T, kind, dsn string) (*orm.Table[numberTree], *orm.TreeBehavior, string) {
	t.Helper()
	stmts := []string{
		`CREATE TABLE number_trees (id ` + autoIncPK(kind) + `, name VARCHAR(255), parent_id INTEGER, lft INTEGER, rght INTEGER, depth INTEGER)`,
		`INSERT INTO number_trees (id, name, parent_id, lft, rght, depth) VALUES
			(1, 'electronics', NULL, 1, 20, 0),
			(2, 'televisions', 1, 2, 9, 1),
			(3, 'tube', 2, 3, 4, 2),
			(4, 'lcd', 2, 5, 6, 2),
			(5, 'plasma', 2, 7, 8, 2),
			(6, 'portable', 1, 10, 19, 1),
			(7, 'mp3', 6, 11, 14, 2),
			(8, 'flash', 7, 12, 13, 3),
			(9, 'cd', 6, 15, 16, 2),
			(10, 'radios', 6, 17, 18, 2),
			(11, 'alien hardware', NULL, 21, 22, 0)`,
		`CREATE TABLE number_trees_articles (id ` + autoIncPK(kind) + `, number_tree_id INTEGER, title VARCHAR(255), body TEXT, published VARCHAR(1))`,
	}
	if kind == "postgres" {
		stmts = append(stmts, `SELECT setval(pg_get_serial_sequence('number_trees', 'id'), 11)`)
	}
	_, name := ormdb.OpenDB(t, kind, dsn, stmts...)
	table := orm.NewTable[numberTree](orm.TableConfig{
		Alias:        "NumberTrees",
		Table:        "number_trees",
		Connection:   name,
		DisplayField: []string{"name"},
	})
	tree := &orm.TreeBehavior{}
	table.AddBehavior("Tree", tree)
	return table, tree, name
}

func seedMenuLinkTrees(t *testing.T, kind, dsn string, scope any) (*orm.Table[menuLinkTree], *orm.TreeBehavior, string) {
	t.Helper()
	stmts := []string{
		`CREATE TABLE menu_link_trees (id ` + autoIncPK(kind) + `, menu VARCHAR(255), lft INTEGER, rght INTEGER, parent_id INTEGER, url VARCHAR(255), title VARCHAR(255))`,
		`INSERT INTO menu_link_trees (id, menu, lft, rght, parent_id, url, title) VALUES
			(1, 'main-menu', 1, 10, NULL, '/link1.html', 'Link 1'),
			(2, 'main-menu', 2, 3, 1, 'http://example.com', 'Link 2'),
			(3, 'main-menu', 4, 9, 1, '/what/even-more-links.html', 'Link 3'),
			(4, 'main-menu', 5, 8, 3, '/lorem/ipsum.html', 'Link 4'),
			(5, 'main-menu', 6, 7, 4, '/what/the.html', 'Link 5'),
			(6, 'main-menu', 11, 14, NULL, '/yeah/another-link.html', 'Link 6'),
			(7, 'main-menu', 12, 13, 6, 'https://cakephp.org', 'Link 7'),
			(8, 'main-menu', 15, 16, NULL, '/page/who-we-are.html', 'Link 8'),
			(9, 'categories', 1, 10, NULL, '/cagetory/electronics.html', 'electronics'),
			(10, 'categories', 2, 9, 9, '/category/televisions.html', 'televisions'),
			(11, 'categories', 3, 4, 10, '/category/tube.html', 'tube'),
			(12, 'categories', 5, 8, 10, '/category/lcd.html', 'lcd'),
			(13, 'categories', 6, 7, 12, '/category/plasma.html', 'plasma'),
			(14, 'categories', 11, 20, NULL, '/category/portable.html', 'portable'),
			(15, 'categories', 12, 15, 14, '/category/mp3.html', 'mp3'),
			(16, 'categories', 13, 14, 15, '/category/flash.html', 'flash'),
			(17, 'categories', 16, 17, 14, '/category/cd.html', 'cd'),
			(18, 'categories', 18, 19, 14, '/category/radios.html', 'radios')`,
	}
	if kind == "postgres" {
		stmts = append(stmts, `SELECT setval(pg_get_serial_sequence('menu_link_trees', 'id'), 18)`)
	}
	_, name := ormdb.OpenDB(t, kind, dsn, stmts...)
	table := orm.NewTable[menuLinkTree](orm.TableConfig{
		Alias:        "MenuLinkTrees",
		Table:        "menu_link_trees",
		Connection:   name,
		DisplayField: []string{"title"},
	})
	tree := &orm.TreeBehavior{Scope: scope}
	table.AddBehavior("Tree", tree)
	return table, tree, name
}

func assertMpttValues(t *testing.T, expected []string, table orm.AnyTable, tree *orm.TreeBehavior) {
	t.Helper()
	ctx := context.Background()
	pk := table.PrimaryKey()[0]
	display, err := table.DisplayField(ctx)
	if err != nil {
		t.Fatalf("DisplayField: %v", err)
	}
	df := display[0]
	entries, err := tree.TreeList(ctx, table.FindAny(""), orm.TreeListOptions{
		ValueFunc: func(row map[string]any) any {
			return fmt.Sprintf("%2v:%2v - %2v:%v", row["lft"], row["rght"], row[pk], row[df])
		},
	})
	if err != nil {
		t.Fatalf("TreeList: %v", err)
	}
	got := make([]string, len(entries))
	for i, e := range entries {
		got[i] = fmt.Sprint(e.Value)
	}
	if !reflect.DeepEqual(got, expected) {
		t.Errorf("MPTT mismatch:\ngot:  %#v\nwant: %#v", got, expected)
	}
}

func idsOf[E any](rows []E, id func(E) int) []int {
	out := make([]int, len(rows))
	for i, r := range rows {
		out[i] = id(r)
	}
	return out
}

// Ports: ORM/Behavior/TreeBehaviorTest::testAssertMpttValues
// Initial MPTT tree structure matches across unscoped and scoped trees.
func TestTreeAssertMpttValues(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		table, tree, _ := seedNumberTrees(t, kind, dsn)
		assertMpttValues(t, []string{
			" 1:20 -  1:electronics",
			"_ 2: 9 -  2:televisions",
			"__ 3: 4 -  3:tube",
			"__ 5: 6 -  4:lcd",
			"__ 7: 8 -  5:plasma",
			"_10:19 -  6:portable",
			"__11:14 -  7:mp3",
			"___12:13 -  8:flash",
			"__15:16 -  9:cd",
			"__17:18 - 10:radios",
			"21:22 - 11:alien hardware",
		}, table, tree)
	})

	t.Run("MenuLinkTrees", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			menu, tree, _ := seedMenuLinkTrees(t, kind, dsn, map[string]any{"menu": "main-menu"})
			assertMpttValues(t, []string{
				" 1:10 -  1:Link 1",
				"_ 2: 3 -  2:Link 2",
				"_ 4: 9 -  3:Link 3",
				"__ 5: 8 -  4:Link 4",
				"___ 6: 7 -  5:Link 5",
				"11:14 -  6:Link 6",
				"_12:13 -  7:Link 7",
				"15:16 -  8:Link 8",
			}, menu, tree)

			tree.SetScope(map[string]any{"menu": "categories"})
			assertMpttValues(t, []string{
				" 1:10 -  9:electronics",
				"_ 2: 9 - 10:televisions",
				"__ 3: 4 - 11:tube",
				"__ 5: 8 - 12:lcd",
				"___ 6: 7 - 13:plasma",
				"11:20 - 14:portable",
				"_12:15 - 15:mp3",
				"__13:14 - 16:flash",
				"_16:17 - 17:cd",
				"_18:19 - 18:radios",
			}, menu, tree)
		})
	})
}

// Ports: ORM/Behavior/TreeBehaviorTest::testFindPath, ORM/Behavior/TreeBehaviorTest::testFindPathWithAssociation
// Find("path", id) returns ancestors from root to node, including after
// reparenting, under a scope, and with self-referencing HasOne containment.
func TestTreeFindPath(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		table, _, name := seedNumberTrees(t, kind, dsn)

		checkPath := func(id int, want []int) {
			t.Helper()
			nodes, err := table.Find().Find("path", id).All(ctx)
			if err != nil {
				t.Fatalf("Find(path, %d): %v", id, err)
			}
			got := idsOf(nodes, func(n numberTree) int { return n.ID })
			if !reflect.DeepEqual(got, want) {
				t.Errorf("path(%d) = %v, want %v", id, got, want)
			}
		}
		checkPath(9, []int{1, 6, 9})
		checkPath(10, []int{1, 6, 10})
		checkPath(5, []int{1, 2, 5})
		checkPath(1, []int{1})

		// Insert a child under 1 and reparent node 2 under it.
		odd := &numberTree{Name: "odd one", ParentID: intp(1)}
		if ok, err := table.Save(ctx, odd); err != nil || !ok {
			t.Fatalf("Save(odd) = (%v, %v)", ok, err)
		}
		n2, err := table.Get(ctx, 2)
		if err != nil {
			t.Fatalf("Get(2): %v", err)
		}
		n2.ParentID = intp(odd.ID)
		n2.SetDirty("parent_id", true)
		if ok, err := table.Save(ctx, n2); err != nil || !ok {
			t.Fatalf("Save(n2) = (%v, %v)", ok, err)
		}
		checkPath(4, []int{1, odd.ID, 2, 4})

		// Association with tree columns does not cause ambiguous SQL errors.
		friendly := orm.NewTable[numberTree](orm.TableConfig{
			Alias:      "FriendlyTrees",
			Table:      "number_trees",
			Connection: name,
		})
		orm.AddHasOne(table, "FriendlyTrees", friendly, orm.HasOneConfig{
			ForeignKey: []string{"id"},
			Property:   "friendly_tree",
		})
		children, err := table.Find().Find("children", 1).Contain("FriendlyTrees").All(ctx)
		if err != nil {
			t.Fatalf("Find(children) with Contain: %v", err)
		}
		if len(children) != 10 {
			t.Errorf("len(children) = %d, want 10", len(children))
		}
	})

	t.Run("ScopedPath", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			menu, _, _ := seedMenuLinkTrees(t, kind, dsn, map[string]any{"menu": "main-menu"})
			nodes, err := menu.Find().Find("path", 5).All(ctx)
			if err != nil {
				t.Fatalf("Find(path, 5): %v", err)
			}
			got := idsOf(nodes, func(n menuLinkTree) int { return n.ID })
			if !reflect.DeepEqual(got, []int{1, 3, 4, 5}) {
				t.Errorf("scoped path(5) = %v, want [1 3 4 5]", got)
			}
		})
	})
}

// Ports: ORM/Behavior/TreeBehaviorTest::testChildCount, ORM/Behavior/TreeBehaviorTest::testChildCountNoTreeColumns, ORM/Behavior/TreeBehaviorTest::testScopeCallable
// ChildCount counts direct or all descendants, reloads missing lft/rght
// columns from the database, and respects map and callable scopes.
func TestTreeChildCountAndCallableScope(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		table, tree, _ := seedNumberTrees(t, kind, dsn)

		n1, _ := table.Get(ctx, 1)
		n2, _ := table.Get(ctx, 2)
		n6, _ := table.Get(ctx, 6)
		n10, _ := table.Get(ctx, 10)

		if got, err := tree.ChildCount(ctx, n1, true); err != nil || got != 2 {
			t.Errorf("ChildCount(1, direct) = (%d, %v), want 2", got, err)
		}
		if got, err := tree.ChildCount(ctx, n1, false); err != nil || got != 9 {
			t.Errorf("ChildCount(1, all) = (%d, %v), want 9", got, err)
		}
		if got, err := tree.ChildCount(ctx, n2, false); err != nil || got != 3 {
			t.Errorf("ChildCount(2, all) = (%d, %v), want 3", got, err)
		}
		if got, err := tree.ChildCount(ctx, n6, false); err != nil || got != 4 {
			t.Errorf("ChildCount(6, all) = (%d, %v), want 4", got, err)
		}
		if got, err := tree.ChildCount(ctx, n10, false); err != nil || got != 0 {
			t.Errorf("ChildCount(10, all) = (%d, %v), want 0", got, err)
		}

		// No lft/rght columns on entity -> reloads from DB.
		n6.Lft = nil
		n6.Rght = nil
		if got, err := tree.ChildCount(ctx, n6, false); err != nil || got != 4 {
			t.Errorf("ChildCount(6, no tree cols) = (%d, %v), want 4", got, err)
		}
	})

	t.Run("CallableScope", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			menu, tree, _ := seedMenuLinkTrees(t, kind, dsn, orm.TreeScopeFunc(func(where func(any, ...map[string]string)) {
				where(map[string]any{"menu": "main-menu"})
			}))
			n1, _ := menu.Get(ctx, 1)
			n3, _ := menu.Get(ctx, 3)
			if got, err := tree.ChildCount(ctx, n1, false); err != nil || got != 4 {
				t.Errorf("ChildCount(1, callable scope) = (%d, %v), want 4", got, err)
			}
			if got, err := tree.ChildCount(ctx, n1, true); err != nil || got != 2 {
				t.Errorf("ChildCount(1, direct callable scope) = (%d, %v), want 2", got, err)
			}
			if got, err := tree.ChildCount(ctx, n3, false); err != nil || got != 2 {
				t.Errorf("ChildCount(3, callable scope) = (%d, %v), want 2", got, err)
			}
		})
	})
}

// Ports: ORM/Behavior/TreeBehaviorTest::testFindChildren, ORM/Behavior/TreeBehaviorTest::testScopeNull, ORM/Behavior/TreeBehaviorTest::testFindChildrenException
// Find("children") returns all or direct descendants, works with nil scope,
// and returns ErrRecordNotFound when the parent node does not exist.
func TestTreeFindChildren(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		menu, tree, _ := seedMenuLinkTrees(t, kind, dsn, map[string]any{"menu": "main-menu"})

		all, err := menu.Find().Find("children", 1).All(ctx)
		if err != nil {
			t.Fatalf("Find(children, 1): %v", err)
		}
		if got := idsOf(all, func(n menuLinkTree) int { return n.ID }); !reflect.DeepEqual(got, []int{2, 3, 4, 5}) {
			t.Errorf("children(1) = %v, want [2 3 4 5]", got)
		}

		leaf, err := menu.Find().Find("children", 5).All(ctx)
		if err != nil || len(leaf) != 0 {
			t.Errorf("children(5) = (%v, %v), want empty", leaf, err)
		}

		direct, err := menu.Find().Find("children", 1, true).All(ctx)
		if err != nil {
			t.Fatalf("Find(children, 1, true): %v", err)
		}
		if got := idsOf(direct, func(n menuLinkTree) int { return n.ID }); !reflect.DeepEqual(got, []int{2, 3}) {
			t.Errorf("direct children(1) = %v, want [2 3]", got)
		}

		// Unknown node -> RecordNotFoundError.
		_, err = menu.Find().Find("children", 500).All(ctx)
		var notFound *datasource.RecordNotFoundError
		if !errors.As(err, &notFound) {
			t.Errorf("children(500) err = %v, want *datasource.RecordNotFoundError", err)
		}

		// Clearing scope to nil.
		tree.SetScope(nil)
		directNull, err := menu.Find().Find("children", 1, true).All(ctx)
		if err != nil {
			t.Fatalf("Find(children, 1, true) with nil scope: %v", err)
		}
		if got := idsOf(directNull, func(n menuLinkTree) int { return n.ID }); !reflect.DeepEqual(got, []int{2, 3}) {
			t.Errorf("direct children(1) nil scope = %v, want [2 3]", got)
		}
	})
}

// Ports: ORM/Behavior/TreeBehaviorTest::testFindTreeList, ORM/Behavior/TreeBehaviorTest::testFindTreeListAfterMove, ORM/Behavior/TreeBehaviorTest::testFindTreeListCustom, ORM/Behavior/TreeBehaviorTest::testFormatTreeListCustom
// TreeList and FormatTreeList render indented tree entries with default or
// custom key/value/spacer options and reflect MoveUp/MoveDown order changes.
func TestTreeFindAndFormatTreeList(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		menu, tree, _ := seedMenuLinkTrees(t, kind, dsn, map[string]any{"menu": "main-menu"})

		if !menu.HasFinder("treeList") {
			t.Fatal("HasFinder(treeList) = false")
		}
		entries, err := tree.TreeList(ctx, menu.Find().Find("treeList").Any())
		if err != nil {
			t.Fatalf("TreeList: %v", err)
		}
		want := []orm.ListEntry{
			{Key: int64(1), Value: "Link 1"},
			{Key: int64(2), Value: "_Link 2"},
			{Key: int64(3), Value: "_Link 3"},
			{Key: int64(4), Value: "__Link 4"},
			{Key: int64(5), Value: "___Link 5"},
			{Key: int64(6), Value: "Link 6"},
			{Key: int64(7), Value: "_Link 7"},
			{Key: int64(8), Value: "Link 8"},
		}
		if !reflect.DeepEqual(entries, want) {
			t.Errorf("TreeList = %#v\nwant       %#v", entries, want)
		}

		// Custom keyPath, valuePath, spacer.
		custom, err := tree.TreeList(ctx, nil, orm.TreeListOptions{
			KeyPath:   "url",
			ValuePath: "id",
			Spacer:    " ",
		})
		if err != nil {
			t.Fatalf("TreeList(custom): %v", err)
		}
		wantCustom := []orm.ListEntry{
			{Key: "/link1.html", Value: "1"},
			{Key: "http://example.com", Value: " 2"},
			{Key: "/what/even-more-links.html", Value: " 3"},
			{Key: "/lorem/ipsum.html", Value: "  4"},
			{Key: "/what/the.html", Value: "   5"},
			{Key: "/yeah/another-link.html", Value: "6"},
			{Key: "https://cakephp.org", Value: " 7"},
			{Key: "/page/who-we-are.html", Value: "8"},
		}
		if !reflect.DeepEqual(custom, wantCustom) {
			t.Errorf("custom = %#v\nwant     %#v", custom, wantCustom)
		}

		// FormatTreeList on an unscoped behavior with manual Where filter.
		tree.SetScope(nil)
		formatted, err := tree.FormatTreeList(ctx, menu.Find().Where(map[string]any{"menu": "main-menu"}).OrderByAsc("MenuLinkTrees.lft").Any(), orm.TreeListOptions{
			KeyPath:   "url",
			ValuePath: "id",
			Spacer:    " ",
		})
		if err != nil {
			t.Fatalf("FormatTreeList: %v", err)
		}
		if !reflect.DeepEqual(formatted, wantCustom) {
			t.Errorf("FormatTreeList = %#v\nwant             %#v", formatted, wantCustom)
		}

		// TreeList after MoveUp and MoveDown.
		tree.SetScope(map[string]any{"menu": "main-menu"})
		n3, _ := menu.Get(ctx, 3)
		if ok, err := tree.MoveUp(ctx, n3, 1); err != nil || !ok {
			t.Fatalf("MoveUp(3, 1) = (%v, %v)", ok, err)
		}
		assertMpttValues(t, []string{
			" 1:10 -  1:Link 1",
			"_ 2: 7 -  3:Link 3",
			"__ 3: 6 -  4:Link 4",
			"___ 4: 5 -  5:Link 5",
			"_ 8: 9 -  2:Link 2",
			"11:14 -  6:Link 6",
			"_12:13 -  7:Link 7",
			"15:16 -  8:Link 8",
		}, menu, tree)

		n6, _ := menu.Get(ctx, 6)
		if ok, err := tree.MoveDown(ctx, n6, 1); err != nil || !ok {
			t.Fatalf("MoveDown(6, 1) = (%v, %v)", ok, err)
		}
		assertMpttValues(t, []string{
			" 1:10 -  1:Link 1",
			"_ 2: 7 -  3:Link 3",
			"__ 3: 6 -  4:Link 4",
			"___ 4: 5 -  5:Link 5",
			"_ 8: 9 -  2:Link 2",
			"11:12 -  8:Link 8",
			"13:16 -  6:Link 6",
			"_14:15 -  7:Link 7",
		}, menu, tree)
	})
}

// Ports: ORM/Behavior/TreeBehaviorTest::testMoveUp, ORM/Behavior/TreeBehaviorTest::testMoveLeaf, ORM/Behavior/TreeBehaviorTest::testMoveTop, ORM/Behavior/TreeBehaviorTest::testMoveNoTreeColumns
// MoveUp and MoveTop reorder nodes among siblings, reject non-positive counts,
// leave first/only children unchanged, and reload missing lft/rght columns.
func TestTreeMoveUp(t *testing.T) {
	t.Run("MoveUpAndEdgeCases", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			menu, tree, _ := seedMenuLinkTrees(t, kind, dsn, map[string]any{"menu": "main-menu"})

			n1, _ := menu.Get(ctx, 1)
			if ok, err := tree.MoveUp(ctx, n1, 10); err != nil || !ok {
				t.Fatalf("MoveUp(1, 10) = (%v, %v)", ok, err)
			}
			if *n1.Lft != 1 || *n1.Rght != 10 {
				t.Errorf("n1 = (%d, %d), want (1, 10)", *n1.Lft, *n1.Rght)
			}
			if ok, err := tree.MoveUp(ctx, n1, 0); err != nil || ok {
				t.Errorf("MoveUp(1, 0) = (%v, %v), want (false, nil)", ok, err)
			}
			if ok, err := tree.MoveUp(ctx, n1, -10); err != nil || ok {
				t.Errorf("MoveUp(1, -10) = (%v, %v), want (false, nil)", ok, err)
			}

			// Leaf with no siblings stays unchanged.
			n5, _ := menu.Get(ctx, 5)
			if ok, err := tree.MoveUp(ctx, n5, 1); err != nil || !ok {
				t.Fatalf("MoveUp(5, 1) = (%v, %v)", ok, err)
			}
			if *n5.Lft != 6 || *n5.Rght != 7 {
				t.Errorf("n5 = (%d, %d), want (6, 7)", *n5.Lft, *n5.Rght)
			}

			// Move inner node up 1.
			n3, _ := menu.Get(ctx, 3)
			if ok, err := tree.MoveUp(ctx, n3, 1); err != nil || !ok {
				t.Fatalf("MoveUp(3, 1) = (%v, %v)", ok, err)
			}
			if *n3.Lft != 2 || *n3.Rght != 7 {
				t.Errorf("n3 = (%d, %d), want (2, 7)", *n3.Lft, *n3.Rght)
			}
			assertMpttValues(t, []string{
				" 1:10 -  1:Link 1",
				"_ 2: 7 -  3:Link 3",
				"__ 3: 6 -  4:Link 4",
				"___ 4: 5 -  5:Link 5",
				"_ 8: 9 -  2:Link 2",
				"11:14 -  6:Link 6",
				"_12:13 -  7:Link 7",
				"15:16 -  8:Link 8",
			}, menu, tree)
		})
	})

	t.Run("MoveTop", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			menu, tree, _ := seedMenuLinkTrees(t, kind, dsn, map[string]any{"menu": "main-menu"})
			n8, _ := menu.Get(ctx, 8)
			if ok, err := tree.MoveTop(ctx, n8); err != nil || !ok {
				t.Fatalf("MoveTop(8) = (%v, %v)", ok, err)
			}
			assertMpttValues(t, []string{
				" 1: 2 -  8:Link 8",
				" 3:12 -  1:Link 1",
				"_ 4: 5 -  2:Link 2",
				"_ 6:11 -  3:Link 3",
				"__ 7:10 -  4:Link 4",
				"___ 8: 9 -  5:Link 5",
				"13:16 -  6:Link 6",
				"_14:15 -  7:Link 7",
			}, menu, tree)
		})
	})

	t.Run("MoveNoTreeColumns", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			menu, tree, _ := seedMenuLinkTrees(t, kind, dsn, map[string]any{"menu": "main-menu"})
			n8, _ := menu.Get(ctx, 8)
			n8.Lft = nil
			n8.Rght = nil
			if ok, err := tree.MoveTop(ctx, n8); err != nil || !ok {
				t.Fatalf("MoveTop(8, nil cols) = (%v, %v)", ok, err)
			}
			if *n8.Lft != 1 || *n8.Rght != 2 {
				t.Errorf("n8 = (%d, %d), want (1, 2)", *n8.Lft, *n8.Rght)
			}
		})
	})
}

// Ports: ORM/Behavior/TreeBehaviorTest::testMoveDown, ORM/Behavior/TreeBehaviorTest::testMoveLeafDown, ORM/Behavior/TreeBehaviorTest::testMoveToBottom, ORM/Behavior/TreeBehaviorTest::testMoveDownNoTreeColumns, ORM/Behavior/TreeBehaviorTest::testMoveDownMultiplePositions
// MoveDown and MoveBottom reorder nodes downward by single, multiple, or all
// sibling positions and handle missing tree columns and edge cases.
func TestTreeMoveDown(t *testing.T) {
	t.Run("MoveDownAndLeaf", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			menu, tree, _ := seedMenuLinkTrees(t, kind, dsn, map[string]any{"menu": "main-menu"})

			n8, _ := menu.Get(ctx, 8)
			if ok, err := tree.MoveDown(ctx, n8, 10); err != nil || !ok {
				t.Fatalf("MoveDown(8, 10) = (%v, %v)", ok, err)
			}
			if *n8.Lft != 15 || *n8.Rght != 16 {
				t.Errorf("n8 = (%d, %d), want (15, 16)", *n8.Lft, *n8.Rght)
			}
			if ok, err := tree.MoveDown(ctx, n8, 0); err != nil || ok {
				t.Errorf("MoveDown(8, 0) = (%v, %v), want false", ok, err)
			}
			if ok, err := tree.MoveDown(ctx, n8, -10); err != nil || ok {
				t.Errorf("MoveDown(8, -10) = (%v, %v), want false", ok, err)
			}

			n5, _ := menu.Get(ctx, 5)
			if ok, err := tree.MoveDown(ctx, n5, 1); err != nil || !ok {
				t.Fatalf("MoveDown(5, 1) = (%v, %v)", ok, err)
			}
			if *n5.Lft != 6 || *n5.Rght != 7 {
				t.Errorf("n5 = (%d, %d), want (6, 7)", *n5.Lft, *n5.Rght)
			}

			n2, _ := menu.Get(ctx, 2)
			if ok, err := tree.MoveDown(ctx, n2, 1); err != nil || !ok {
				t.Fatalf("MoveDown(2, 1) = (%v, %v)", ok, err)
			}
			if *n2.Lft != 8 || *n2.Rght != 9 {
				t.Errorf("n2 = (%d, %d), want (8, 9)", *n2.Lft, *n2.Rght)
			}
		})
	})

	t.Run("MoveToBottom", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			menu, tree, _ := seedMenuLinkTrees(t, kind, dsn, map[string]any{"menu": "main-menu"})
			n1, _ := menu.Get(ctx, 1)
			if ok, err := tree.MoveBottom(ctx, n1); err != nil || !ok {
				t.Fatalf("MoveBottom(1) = (%v, %v)", ok, err)
			}
			if *n1.Lft != 7 || *n1.Rght != 16 {
				t.Errorf("n1 = (%d, %d), want (7, 16)", *n1.Lft, *n1.Rght)
			}
			assertMpttValues(t, []string{
				" 1: 4 -  6:Link 6",
				"_ 2: 3 -  7:Link 7",
				" 5: 6 -  8:Link 8",
				" 7:16 -  1:Link 1",
				"_ 8: 9 -  2:Link 2",
				"_10:15 -  3:Link 3",
				"__11:14 -  4:Link 4",
				"___12:13 -  5:Link 5",
			}, menu, tree)
		})
	})

	t.Run("MoveDownNoTreeColumns", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			menu, tree, _ := seedMenuLinkTrees(t, kind, dsn, map[string]any{"menu": "main-menu"})
			n1, _ := menu.Get(ctx, 1)
			n1.Lft = nil
			n1.Rght = nil
			if ok, err := tree.MoveBottom(ctx, n1); err != nil || !ok {
				t.Fatalf("MoveBottom(1, nil cols) = (%v, %v)", ok, err)
			}
			if *n1.Lft != 7 || *n1.Rght != 16 {
				t.Errorf("n1 = (%d, %d), want (7, 16)", *n1.Lft, *n1.Rght)
			}
		})
	})

	t.Run("MoveDownMultiplePositions", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			table, tree, _ := seedNumberTrees(t, kind, dsn)
			n3, _ := table.Get(ctx, 3)
			if ok, err := tree.MoveDown(ctx, n3, 2); err != nil || !ok {
				t.Fatalf("MoveDown(3, 2) = (%v, %v)", ok, err)
			}
			if *n3.Lft != 7 || *n3.Rght != 8 {
				t.Errorf("n3 = (%d, %d), want (7, 8)", *n3.Lft, *n3.Rght)
			}
			assertMpttValues(t, []string{
				" 1:20 -  1:electronics",
				"_ 2: 9 -  2:televisions",
				"__ 3: 4 -  4:lcd",
				"__ 5: 6 -  5:plasma",
				"__ 7: 8 -  3:tube",
				"_10:19 -  6:portable",
				"__11:14 -  7:mp3",
				"___12:13 -  8:flash",
				"__15:16 -  9:cd",
				"__17:18 - 10:radios",
				"21:22 - 11:alien hardware",
			}, table, tree)
		})
	})
}

// Ports: ORM/Behavior/TreeBehaviorTest::testRecover, ORM/Behavior/TreeBehaviorTest::testRecoverScoped, ORM/Behavior/TreeBehaviorTest::testRecoverWithCustomOrder
// Recover rebuilds lft, rght, and optional level columns from parent_id across
// unscoped, scoped, and custom-ordered trees.
func TestTreeRecover(t *testing.T) {
	t.Run("UnscopedWithLevel", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			table, tree, _ := seedNumberTrees(t, kind, dsn)
			wantLevels, err := table.Find().OrderByAsc("lft").List(ctx, orm.ListOptions{ValueField: []string{"depth"}})
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if _, err := table.UpdateAll(ctx, map[string]any{"lft": nil, "rght": nil, "depth": nil}, nil); err != nil {
				t.Fatalf("UpdateAll: %v", err)
			}
			tree.SetLevel("depth")
			if err := tree.Recover(ctx); err != nil {
				t.Fatalf("Recover: %v", err)
			}
			assertMpttValues(t, []string{
				" 1:20 -  1:electronics",
				"_ 2: 9 -  2:televisions",
				"__ 3: 4 -  3:tube",
				"__ 5: 6 -  4:lcd",
				"__ 7: 8 -  5:plasma",
				"_10:19 -  6:portable",
				"__11:14 -  7:mp3",
				"___12:13 -  8:flash",
				"__15:16 -  9:cd",
				"__17:18 - 10:radios",
				"21:22 - 11:alien hardware",
			}, table, tree)
			gotLevels, err := table.Find().OrderByAsc("lft").List(ctx, orm.ListOptions{ValueField: []string{"depth"}})
			if err != nil {
				t.Fatalf("List after recover: %v", err)
			}
			if !reflect.DeepEqual(gotLevels, wantLevels) {
				t.Errorf("levels = %#v, want %#v", gotLevels, wantLevels)
			}
		})
	})

	t.Run("Scoped", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			menu, tree, _ := seedMenuLinkTrees(t, kind, dsn, map[string]any{"menu": "main-menu"})
			if _, err := menu.UpdateAll(ctx, map[string]any{"lft": nil, "rght": nil}, map[string]any{"menu": "main-menu"}); err != nil {
				t.Fatalf("UpdateAll: %v", err)
			}
			if err := tree.Recover(ctx); err != nil {
				t.Fatalf("Recover: %v", err)
			}
			assertMpttValues(t, []string{
				" 1:10 -  1:Link 1",
				"_ 2: 3 -  2:Link 2",
				"_ 4: 9 -  3:Link 3",
				"__ 5: 8 -  4:Link 4",
				"___ 6: 7 -  5:Link 5",
				"11:14 -  6:Link 6",
				"_12:13 -  7:Link 7",
				"15:16 -  8:Link 8",
			}, menu, tree)
			tree.SetScope(map[string]any{"menu": "categories"})
			assertMpttValues(t, []string{
				" 1:10 -  9:electronics",
				"_ 2: 9 - 10:televisions",
				"__ 3: 4 - 11:tube",
				"__ 5: 8 - 12:lcd",
				"___ 6: 7 - 13:plasma",
				"11:20 - 14:portable",
				"_12:15 - 15:mp3",
				"__13:14 - 16:flash",
				"_16:17 - 17:cd",
				"_18:19 - 18:radios",
			}, menu, tree)
		})
	})

	t.Run("CustomOrder", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			menu, tree, _ := seedMenuLinkTrees(t, kind, dsn, map[string]any{"menu": "main-menu"})
			tree.RecoverOrder = map[string]string{"MenuLinkTrees.title": "desc"}
			if _, err := menu.UpdateAll(ctx, map[string]any{"lft": nil, "rght": nil}, map[string]any{"menu": "main-menu"}); err != nil {
				t.Fatalf("UpdateAll: %v", err)
			}
			if err := tree.Recover(ctx); err != nil {
				t.Fatalf("Recover: %v", err)
			}
			assertMpttValues(t, []string{
				" 1: 2 -  8:Link 8",
				" 3: 6 -  6:Link 6",
				"_ 4: 5 -  7:Link 7",
				" 7:16 -  1:Link 1",
				"_ 8:13 -  3:Link 3",
				"__ 9:12 -  4:Link 4",
				"___10:11 -  5:Link 5",
				"_14:15 -  2:Link 2",
			}, menu, tree)
		})
	})
}

// Ports: ORM/Behavior/TreeBehaviorTest::testGetLevel, ORM/Behavior/TreeBehaviorTest::testSetLevelNewNode, ORM/Behavior/TreeBehaviorTest::testSetLevelExistingNode
// GetLevel computes depth from ancestors, and configuring Level updates depth
// on newly inserted nodes and on moved nodes plus all their descendants.
func TestTreeLevel(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		table, tree, _ := seedNumberTrees(t, kind, dsn)

		n8, _ := table.Get(ctx, 8)
		if lvl, ok, err := tree.GetLevel(ctx, n8); err != nil || !ok || lvl != 3 {
			t.Errorf("GetLevel(entity 8) = (%d, %v, %v), want (3, true, nil)", lvl, ok, err)
		}
		if lvl, ok, err := tree.GetLevel(ctx, 8); err != nil || !ok || lvl != 3 {
			t.Errorf("GetLevel(8) = (%d, %v, %v), want (3, true, nil)", lvl, ok, err)
		}
		if lvl, ok, err := tree.GetLevel(ctx, 5); err != nil || !ok || lvl != 2 {
			t.Errorf("GetLevel(5) = (%d, %v, %v), want (2, true, nil)", lvl, ok, err)
		}
		if _, ok, err := tree.GetLevel(ctx, 99999); err != nil || ok {
			t.Errorf("GetLevel(99999) = (%v, %v), want found=false", ok, err)
		}

		// SetLevel on new nodes.
		tree.SetLevel("depth")
		for _, tc := range []struct {
			parent *int
			name   string
			want   int
		}{
			{nil, "Depth 0", 0},
			{intp(1), "Depth 1", 1},
			{intp(8), "Depth 4", 4},
		} {
			e := &numberTree{ParentID: tc.parent, Name: tc.name}
			if ok, err := table.Save(ctx, e); err != nil || !ok {
				t.Fatalf("Save(%s) = (%v, %v)", tc.name, ok, err)
			}
			got, err := table.Get(ctx, e.ID)
			if err != nil {
				t.Fatalf("Get(%d): %v", e.ID, err)
			}
			if got.Depth == nil || *got.Depth != tc.want {
				t.Errorf("%s depth = %v, want %d", tc.name, got.Depth, tc.want)
			}
		}

		// SetLevel on existing nodes (leaf unchanged, subtree moved to root and back).
		n4, _ := table.Get(ctx, 4)
		if *n4.Depth != 2 {
			t.Fatalf("n4.Depth = %d, want 2", *n4.Depth)
		}
		if ok, err := table.Save(ctx, n4); err != nil || !ok {
			t.Fatalf("Save(n4) = (%v, %v)", ok, err)
		}
		n4, _ = table.Get(ctx, 4)
		if *n4.Depth != 2 {
			t.Errorf("n4.Depth after save = %d, want 2", *n4.Depth)
		}

		n6, _ := table.Get(ctx, 6)
		n6.ParentID = nil
		n6.SetDirty("parent_id", true)
		if ok, err := table.Save(ctx, n6); err != nil || !ok {
			t.Fatalf("Save(n6->root) = (%v, %v)", ok, err)
		}
		for _, tc := range []struct{ id, want int }{{6, 0}, {7, 1}, {8, 2}} {
			row, _ := table.Get(ctx, tc.id)
			if *row.Depth != tc.want {
				t.Errorf("node %d depth = %d, want %d", tc.id, *row.Depth, tc.want)
			}
		}

		n8, _ = table.Get(ctx, 8)
		n8.ParentID = intp(6)
		n8.SetDirty("parent_id", true)
		if ok, err := table.Save(ctx, n8); err != nil || !ok {
			t.Fatalf("Save(n8->6) = (%v, %v)", ok, err)
		}
		n8, _ = table.Get(ctx, 8)
		if *n8.Depth != 1 {
			t.Errorf("node 8 depth after reparent = %d, want 1", *n8.Depth)
		}
	})
}
