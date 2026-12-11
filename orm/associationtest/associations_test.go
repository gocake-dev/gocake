package associationtest

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// associationList collects a collection's associations in order, checking
// that All yields each under its own name.
func associationList(c *orm.AssociationCollection) []orm.Association {
	var out []orm.Association
	for name, a := range c.All() {
		if name != a.Name() {
			panic(fmt.Sprintf("All yields %s under %q", a.Name(), name))
		}
		out = append(out, a)
	}
	return out
}

// Ports: ORM/AssociationCollectionTest::testAssociationsCanBeIterated
// Associations lists a table's associations in the order they were added,
// with their kind, keys and target, so that code which knows no entity
// types (the scaffold) can link, list and select related records.
func TestAssociationsAreListed(t *testing.T) {
	shops, _, _, _ := ormtest.ShopTables(t, "sqlite", testdb.New(t, "sqlite"), false)
	type want struct {
		name, property string
		kind           orm.AssociationType
		fk, binding    string
		target         string
	}
	wants := []want{
		{"Owners", "owner", orm.ManyToOne, "owner_id", "id", "Owners"},
		{"Profiles", "profile", orm.OneToOne, "shop_id", "id", "Profiles"},
		{"Items", "items", orm.OneToMany, "shop_id", "id", "Items"},
		{"Labels", "labels", orm.ManyToMany, "shop_id", "id", "Labels"},
	}
	got := associationList(shops.Associations())
	if len(got) != len(wants) {
		t.Fatalf("%d associations, want %d", len(got), len(wants))
	}
	for i, w := range wants {
		a := got[i]
		if a.Name() != w.name || a.Property() != w.property || a.Type() != w.kind ||
			!slices.Equal(a.ForeignKey(), []string{w.fk}) || !slices.Equal(a.BindingKey(), []string{w.binding}) || a.TargetTable().Alias() != w.target {
			t.Errorf("association %d: %s %s %s %s %s %s, want %v", i, a.Name(), a.Property(), a.Type(),
				a.ForeignKey(), a.BindingKey(), a.TargetTable().Alias(), w)
		}
	}
}

// Associated reads the loaded entities out of a source's property as
// pointers, none when it is empty, so a page can show them without
// knowing their type.
func TestAssociatedEntities(t *testing.T) {
	shops, _, _, _ := ormtest.ShopTables(t, "sqlite", testdb.New(t, "sqlite"), false)
	list := associationList(shops.Associations())
	shop := &ormtest.Shop{Owner: &ormtest.Owner{Name: "o"}, Items: []ormtest.Item{{Name: "a"}, {Name: "b"}}}
	if got := list[0].Associated(shop); len(got) != 1 || got[0].(*ormtest.Owner).Name != "o" {
		t.Fatalf("belongsTo: %v", got)
	}
	if got := list[1].Associated(shop); got != nil {
		t.Fatalf("an empty hasOne has nothing: %v", got)
	}
	items := list[2].Associated(*shop)
	if len(items) != 2 || items[1].(*ormtest.Item).Name != "b" {
		t.Fatalf("hasMany: %v", items)
	}
	if got := list[3].Associated(shop); got != nil {
		t.Fatalf("an empty belongsToMany has nothing: %v", got)
	}
	if got := list[0].Associated((*ormtest.Shop)(nil)); got != nil {
		t.Fatalf("a nil source has nothing: %v", got)
	}
}

// displayTable makes a table with the given columns besides id and
// returns it on the database.
func displayTable(t *testing.T, columns string) *orm.Table[ormtest.Label] {
	t.Helper()
	name := ormtest.CreateTable(t, "sqlite", testdb.New(t, "sqlite"), columns, "things")
	return orm.NewTable[ormtest.Label](orm.TableConfig{Alias: "Things", Connection: name})
}

// Ports: ORM/TableTest::testDisplayFieldTitle, ORM/TableTest::testDisplayFieldName, ORM/TableTest::testDisplayFieldLabel
// The display field names a row in a select or a link: title, name and
// label win, in that order, over any other column.
func TestDisplayFieldGuessesTitleNameLabel(t *testing.T) {
	ctx := context.Background()
	for columns, want := range map[string]string{
		"foo VARCHAR(10), title VARCHAR(10)":                    "title",
		"foo VARCHAR(10), name VARCHAR(10)":                     "name",
		"foo VARCHAR(10), label VARCHAR(10)":                    "label",
		"label VARCHAR(10), name VARCHAR(10), title VARCHAR(5)": "title",
	} {
		t.Run(want+"_"+columns[:4], func(t *testing.T) {
			got, err := displayTable(t, columns).DisplayField(ctx)
			if err != nil || len(got) != 1 || got[0] != want {
				t.Errorf("%s: display field %q, %v; want %q", columns, got, err, want)
			}
		})
	}
}

// Without title, name or label, the first required string column that
// does not hold a secret names the row; failing that, the primary key.
// A configured display field is used as given.
func TestDisplayFieldFallbacks(t *testing.T) {
	ctx := context.Background()
	for columns, want := range map[string]string{
		"code VARCHAR(10), sku VARCHAR(10) NOT NULL":                         "sku",
		"password VARCHAR(10) NOT NULL, api_token VARCHAR(10) NOT NULL":      "id",
		"amount INTEGER NOT NULL, client_secret VARCHAR(9) NOT NULL, e TEXT": "id",
	} {
		t.Run(want+"_"+columns[:4], func(t *testing.T) {
			got, err := displayTable(t, columns).DisplayField(ctx)
			if err != nil || len(got) != 1 || got[0] != want {
				t.Errorf("%s: display field %q, %v; want %q", columns, got, err, want)
			}
		})
	}
	configured := orm.NewTable[ormtest.Label](orm.TableConfig{Alias: "Nowhere", Connection: "no_such_connection", DisplayField: []string{"code"}})
	if got, err := configured.DisplayField(ctx); err != nil || !slices.Equal(got, []string{"code"}) {
		t.Fatalf("configured display field: %q, %v", got, err)
	}
	missing := orm.NewTable[ormtest.Label](orm.TableConfig{Alias: "Missing", Table: "missing", Connection: "no_such_connection"})
	if _, err := missing.DisplayField(ctx); err == nil {
		t.Fatal("a table without a schema cannot guess its display field: want an error")
	}
}

// FindList gives each row's key and display value, what a select of
// related records offers.
func TestFindList(t *testing.T) {
	ctx := context.Background()
	name := ormtest.CreateTable(t, "sqlite", testdb.New(t, "sqlite"), "name VARCHAR(50)", "labels")
	c, _ := datasource.Get(name)
	for i, n := range []string{"red", "green"} {
		if _, err := c.(*database.Connection).Execute(ctx, fmt.Sprintf("INSERT INTO labels (id, name) VALUES (%d, '%s')", i+1, n)); err != nil {
			t.Fatal(err)
		}
	}
	labels := orm.NewTable[ormtest.Label](orm.TableConfig{Alias: "Labels", Connection: name})
	list, err := labels.FindList(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || fmt.Sprint(list[0].Key) != "1" || list[0].Value != "red" || list[1].Value != "green" {
		t.Fatalf("list %v", list)
	}
}

// Recipient has a hidden title and a hidden e-mail address.
type Recipient struct {
	orm.Entity
	ID    int
	Title string `json:"-"`
	Email string `json:"-"`
	Nick  string
}

// The guessed display field skips the entity's hidden (json:"-")
// columns, a hidden title included: the display field is shown on every
// index, view and select, so a guess must never publish a field the
// entity keeps out of JSON. A gocake addition; CakePHP's guess knows no
// hidden fields.
func TestDisplayFieldSkipsHiddenColumns(t *testing.T) {
	name := ormtest.CreateTable(t, "sqlite", testdb.New(t, "sqlite"), "title VARCHAR(10) NOT NULL, email VARCHAR(50) NOT NULL, nick VARCHAR(10) NOT NULL", "recipients")
	table := orm.NewTable[Recipient](orm.TableConfig{Alias: "Recipients", Connection: name})
	if got, err := table.DisplayField(context.Background()); err != nil || !slices.Equal(got, []string{"nick"}) {
		t.Errorf("display field %q, %v; want nick", got, err)
	}
}
