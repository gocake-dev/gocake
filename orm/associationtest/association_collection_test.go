package associationtest

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// collectionShops returns a Shops table with no associations and the
// tables its associations can target; no database is needed.
func collectionShops() (*orm.Table[ormtest.Shop], *orm.Table[ormtest.Owner], *orm.Table[ormtest.Item], *orm.Table[ormtest.Label]) {
	return orm.NewTable[ormtest.Shop](orm.TableConfig{Alias: "Shops"}),
		orm.NewTable[ormtest.Owner](orm.TableConfig{Alias: "Owners"}),
		orm.NewTable[ormtest.Item](orm.TableConfig{Alias: "Items"}),
		orm.NewTable[ormtest.Label](orm.TableConfig{Alias: "Labels"})
}

// Ports: ORM/AssociationCollectionTest::testAddHasRemoveAndGet, ORM/AssociationCollectionTest::testKeys, ORM/AssociationCollectionTest::testRemoveAll
// Associations are found by their exact name ("owners" is not "Owners",
// as in CakePHP 5), listed in the order they were added, and can be
// removed one at a time or all at once; a removed association is gone
// for the table's lookups too.
func TestAssociationCollectionAddHasRemoveGet(t *testing.T) {
	shops, owners, items, labels := collectionShops()
	c := shops.Associations()
	if c.Has("Owners") || c.Get("Owners") != nil || len(c.Keys()) != 0 {
		t.Fatalf("an empty collection has Owners: %v %v %v", c.Has("Owners"), c.Get("Owners"), c.Keys())
	}
	owner := orm.AddBelongsTo(shops, "Owners", owners, orm.BelongsToConfig{})
	if c.Has("owners") || c.Get("owners") != nil || !c.Has("Owners") {
		t.Errorf("has owners %v, get owners %v, has Owners %v", c.Has("owners"), c.Get("owners"), c.Has("Owners"))
	}
	if got := c.Get("Owners"); got != orm.Association(owner) {
		t.Errorf("Get(Owners) = %v, want the added association", got)
	}
	orm.AddHasMany(shops, "Items", items, orm.HasManyConfig{ForeignKey: []string{"shop_id"}})
	if got := c.Keys(); !reflect.DeepEqual(got, []string{"Owners", "Items"}) {
		t.Errorf("Keys = %v, want [Owners Items]", got)
	}
	c.Remove("Items")
	if got := c.Keys(); !reflect.DeepEqual(got, []string{"Owners"}) {
		t.Errorf("Keys after Remove(Items) = %v, want [Owners]", got)
	}
	if shops.HasAssociation("Items") {
		t.Error("the table still has Items after Remove")
	}
	c.Remove("Owners")
	if c.Has("Owners") || c.Get("Owners") != nil {
		t.Error("Owners is still there after Remove")
	}

	orm.AddBelongsTo(shops, "Owners", owners, orm.BelongsToConfig{})
	orm.AddBelongsToMany(shops, "Labels", labels, orm.BelongsToManyConfig{ForeignKey: "shop_id", TargetForeignKey: "label_id"})
	c.RemoveAll()
	if got := c.Keys(); len(got) != 0 {
		t.Errorf("Keys after RemoveAll = %v, want none", got)
	}
}

// Ports: ORM/AssociationCollectionTest::testAddHasRemoveGetWithPlugin, ORM/TableTest::testHasOnePlugin
// A plugin-prefixed name ("Photos.Photos") registers the association
// under the name without the prefix, which is how every lookup finds it.
func TestAssociationCollectionPluginName(t *testing.T) {
	shops, owners, _, _ := collectionShops()
	c := shops.Associations()
	if c.Has("Shop.Owners") || c.Has("Owners") {
		t.Fatal("an empty collection has an association")
	}
	a := orm.AddBelongsTo(shops, "Shop.Owners", owners, orm.BelongsToConfig{Property: "owner"})
	if a.Name() != "Owners" || !c.Has("Owners") || c.Has("Shop.Owners") {
		t.Errorf("name %q, has Owners %v, has Shop.Owners %v", a.Name(), c.Has("Owners"), c.Has("Shop.Owners"))
	}
}

// Ports: ORM/AssociationCollectionTest::testGetByProperty
// An association is found by the entity property it fills ("owner" for
// the Owners belongsTo), which is not its name.
func TestAssociationCollectionGetByProperty(t *testing.T) {
	shops, owners, _, _ := collectionShops()
	a := orm.AddBelongsTo(shops, "Owners", owners, orm.BelongsToConfig{})
	c := shops.Associations()
	if a.Property() != "owner" || c.Get("owner") != nil {
		t.Errorf("property %q, Get(owner) = %v", a.Property(), c.Get("owner"))
	}
	if got := c.GetByProperty("owner"); got != orm.Association(a) {
		t.Errorf("GetByProperty(owner) = %v, want the Owners association", got)
	}
	if got := c.GetByProperty("owners"); got != nil {
		t.Errorf("GetByProperty(owners) = %v, want nil", got)
	}
}

// Ports: ORM/AssociationCollectionTest::testGetByType, ORM/AssociationCollectionTest::testHasTypeReturnsEmptyArray
// Associations are selected by kind, named as CakePHP's classes in any
// case, in the order they were added; a kind nobody has, or that does not
// exist, selects an empty list.
func TestAssociationCollectionGetByType(t *testing.T) {
	empty, _, _, _ := collectionShops()
	for _, kind := range []string{"HasMany", "hasMany", "FooBar", "DoesNotExist"} {
		if got := empty.Associations().GetByType(kind); got == nil || len(got) != 0 {
			t.Errorf("GetByType(%s) = %#v, want an empty list", kind, got)
		}
	}
	for _, kinds := range [][2]string{{"BelongsTo", "BelongsToMany"}, {"belongsTo", "belongsToMany"}, {"belongsto", "belongstomany"}} {
		shops, owners, _, labels := collectionShops()
		belongsTo := orm.Association(orm.AddBelongsTo(shops, "Owners", owners, orm.BelongsToConfig{}))
		belongsToMany := orm.Association(orm.AddBelongsToMany(shops, "Labels", labels, orm.BelongsToManyConfig{ForeignKey: "shop_id", TargetForeignKey: "label_id"}))
		c := shops.Associations()
		if got := c.GetByType(kinds[0]); !reflect.DeepEqual(got, []orm.Association{belongsTo}) {
			t.Errorf("GetByType(%s) = %v", kinds[0], got)
		}
		if got := c.GetByType(kinds[1]); !reflect.DeepEqual(got, []orm.Association{belongsToMany}) {
			t.Errorf("GetByType(%s) = %v", kinds[1], got)
		}
		if got := c.GetByType(kinds[0], kinds[1]); !reflect.DeepEqual(got, []orm.Association{belongsTo, belongsToMany}) {
			t.Errorf("GetByType(%s, %s) = %v", kinds[0], kinds[1], got)
		}
	}
}

// Ports: ORM/AssociationCollectionTest::testExceptionOnDuplicateAlias
// Two associations of one name would shadow each other in every lookup:
// adding the second is a set-up mistake.
func TestAssociationCollectionDuplicateName(t *testing.T) {
	shops, owners, _, _ := collectionShops()
	orm.AddBelongsTo(shops, "Owners", owners, orm.BelongsToConfig{})
	defer func() {
		r := recover()
		if msg, _ := r.(string); !strings.Contains(msg, "Association alias `Owners` is already set.") {
			t.Errorf("panic %v, want the duplicate alias message", r)
		}
	}()
	orm.AddBelongsTo(shops, "Owners", owners, orm.BelongsToConfig{})
}

// Ports: ORM/TableTest::testGetAssociationWithIncorrectCasing
// GetAssociation compares names exactly and names the valid ones when it
// finds none, so that a miscased name is reported, not silently matched.
func TestGetAssociationIncorrectCasing(t *testing.T) {
	shops, owners, items, _ := collectionShops()
	orm.AddBelongsTo(shops, "Owners", owners, orm.BelongsToConfig{})
	orm.AddHasMany(shops, "Items", items, orm.HasManyConfig{ForeignKey: []string{"shop_id"}})
	_, err := shops.GetAssociation("owners")
	want := "The `owners` association is not defined on `Shops`.\nValid associations are: Owners, Items"
	if !errors.Is(err, orm.ErrUnknownAssociation) || !strings.HasSuffix(err.Error(), want) {
		t.Errorf("err = %v, want ErrUnknownAssociation ending %q", err, want)
	}
}

// Section, Fellow and SectionFellow are the tables of a many-to-many
// association that is also reachable through its junction table.
type Section struct {
	orm.Entity
	ID             int
	Title          string
	Members        []Fellow `orm:"members"`
	SectionFellows []SectionFellow
}

type Fellow struct {
	orm.Entity
	ID       int
	Name     string
	Sections []Section
}

type SectionFellow struct {
	orm.Entity
	ID        int
	SectionID int
	FellowID  int
	Fellow    *Fellow
}

// Ports: ORM/TableTest::testAssociationDotSyntax
// A dotted name walks from association to target to association, so code
// holding one table reaches an association several steps away.
func TestGetAssociationDotSyntax(t *testing.T) {
	sections := orm.NewTable[Section](orm.TableConfig{Alias: "Sections"})
	members := orm.NewTable[Fellow](orm.TableConfig{Alias: "Members"})
	sectionsMembers := orm.NewTable[SectionFellow](orm.TableConfig{Alias: "SectionsMembers"})
	orm.AddBelongsToMany(sections, "Members", members, orm.BelongsToManyConfig{ForeignKey: "section_id", TargetForeignKey: "fellow_id"})
	orm.AddHasMany(sections, "SectionsMembers", sectionsMembers, orm.HasManyConfig{Property: "section_fellows", ForeignKey: []string{"section_id"}})
	orm.AddBelongsTo(sectionsMembers, "Members", members, orm.BelongsToConfig{Property: "fellow", ForeignKey: []string{"fellow_id"}})
	back := orm.AddBelongsToMany(members, "Sections", sections, orm.BelongsToManyConfig{ForeignKey: "fellow_id", TargetForeignKey: "section_id"})

	got, err := sections.GetAssociation("SectionsMembers.Members.Sections")
	if err != nil || got != orm.Association(back) || got.Type() != orm.ManyToMany {
		t.Fatalf("GetAssociation = %v, %v; want the Members' Sections", got, err)
	}
	first, _ := sections.GetAssociation("SectionsMembers")
	second, _ := first.TargetTable().GetAssociation("Members")
	if third, _ := second.TargetTable().GetAssociation("Sections"); third != got {
		t.Errorf("step by step: %v, want %v", third, got)
	}
	if !sections.HasAssociation("SectionsMembers.Members") || sections.HasAssociation("SectionsMembers.Sections") {
		t.Error("HasAssociation does not follow the dotted path")
	}
	if _, err := sections.GetAssociation("SectionsMembers.Sections"); !errors.Is(err, orm.ErrUnknownAssociation) ||
		!strings.Contains(err.Error(), "The `Sections` association is not defined on `SectionsMembers`.") {
		t.Errorf("unknown last step: %v", err)
	}
}

// Ports: ORM/AssociationCollectionTest::testCascadeDelete
// Deleting a row runs the cascade of every association: the dependent
// hasOne and hasMany rows go with it, the belongsTo target stays.
func TestAssociationCollectionCascadeDelete(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.CreateTable(t, kind, dsn, "name VARCHAR(50)", "owners")
		c, _ := datasource.Get(name)
		conn := c.(*database.Connection)
		pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
		for _, stmt := range []string{
			"CREATE TABLE shops (id " + pk + ", owner_id INTEGER NOT NULL, name VARCHAR(50))",
			"CREATE TABLE profiles (id " + pk + ", shop_id INTEGER NOT NULL, body VARCHAR(50))",
			"CREATE TABLE items (id " + pk + ", shop_id INTEGER NOT NULL, name VARCHAR(50))",
			"INSERT INTO owners (name) VALUES ('ann')",
			"INSERT INTO shops (owner_id, name) VALUES (1, 'corner'), (1, 'other')",
			"INSERT INTO profiles (shop_id, body) VALUES (1, 'a'), (2, 'b')",
			"INSERT INTO items (shop_id, name) VALUES (1, 'x'), (1, 'y'), (2, 'z')",
		} {
			if _, err := conn.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		shops := orm.NewTable[ormtest.Shop](orm.TableConfig{Alias: "Shops", Connection: name})
		owners := orm.NewTable[ormtest.Owner](orm.TableConfig{Alias: "Owners", Connection: name})
		profiles := orm.NewTable[ormtest.Profile](orm.TableConfig{Alias: "Profiles", Connection: name})
		items := orm.NewTable[ormtest.Item](orm.TableConfig{Alias: "Items", Connection: name})
		orm.AddBelongsTo(shops, "Owners", owners, orm.BelongsToConfig{})
		orm.AddHasOne(shops, "Profiles", profiles, orm.HasOneConfig{ForeignKey: []string{"shop_id"}, Dependent: true})
		orm.AddHasMany(shops, "Items", items, orm.HasManyConfig{ForeignKey: []string{"shop_id"}, Dependent: true, CascadeCallbacks: true})

		shop, err := shops.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := shops.Delete(ctx, shop); err != nil || !ok {
			t.Fatalf("Delete = %v, %v", ok, err)
		}
		counts := map[string]func() (int, error){
			"owners":   func() (int, error) { return owners.Find().Count(ctx) },
			"shops":    func() (int, error) { return shops.Find().Count(ctx) },
			"profiles": func() (int, error) { return profiles.Find().Count(ctx) },
			"items":    func() (int, error) { return items.Find().Count(ctx) },
		}
		for table, count := range counts {
			if n, err := count(); err != nil || n != 1 {
				t.Errorf("%s: %d rows (%v), want 1", table, n, err)
			}
		}
	})
}
