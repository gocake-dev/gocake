package ormtest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

// Shop has one of each association, so that one failing save rolls back
// entities saved before it through every kind.
type Shop struct {
	orm.Entity
	ID      int
	OwnerID int
	Name    string
	Owner   *Owner
	Profile *Profile
	Items   []Item
	Labels  []Label
}

type Owner struct {
	orm.Entity
	ID   int
	Name string
}

type Profile struct {
	orm.Entity
	ID     int
	ShopID int
	Body   string
}

type Item struct {
	orm.Entity
	ID     int
	ShopID int
	Name   string
}

type Label struct {
	orm.Entity
	ID   int
	Name string
}

// ShopTables makes the tables of Shop and its associations on a fresh
// database. Items refuse the name "broken"; with failLinks the junction
// has a NOT NULL column without default, so linking a label fails.
func ShopTables(t *testing.T, kind, dsn string, failLinks bool) (*orm.Table[Shop], *orm.Table[Item], *orm.Table[Label], *database.Connection) {
	t.Helper()
	name := CreateTable(t, kind, dsn, "name VARCHAR(50)", "owners")
	c, _ := datasource.Get(name)
	conn := c.(*database.Connection)
	pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
	junction := "CREATE TABLE labels_shops (shop_id INTEGER NOT NULL, label_id INTEGER NOT NULL)"
	if failLinks {
		junction = "CREATE TABLE labels_shops (shop_id INTEGER NOT NULL, label_id INTEGER NOT NULL, note VARCHAR(50) NOT NULL)"
	}
	for _, stmt := range []string{
		"CREATE TABLE shops (id " + pk + ", owner_id INTEGER NOT NULL, name VARCHAR(50))",
		"CREATE TABLE profiles (id " + pk + ", shop_id INTEGER NOT NULL, body VARCHAR(50))",
		"CREATE TABLE items (id " + pk + ", shop_id INTEGER NOT NULL, name VARCHAR(50))",
		"CREATE TABLE labels (id " + pk + ", name VARCHAR(50))",
		junction,
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	shops := orm.NewTable[Shop](orm.TableConfig{Alias: "Shops", Connection: name})
	owners := orm.NewTable[Owner](orm.TableConfig{Alias: "Owners", Connection: name})
	profiles := orm.NewTable[Profile](orm.TableConfig{Alias: "Profiles", Connection: name})
	items := orm.NewTable[Item](orm.TableConfig{Alias: "Items", Connection: name})
	labels := orm.NewTable[Label](orm.TableConfig{Alias: "Labels", Connection: name})
	orm.AddBelongsTo(shops, "Owners", owners, orm.BelongsToConfig{})
	orm.AddHasOne(shops, "Profiles", profiles, orm.HasOneConfig{ForeignKey: []string{"shop_id"}})
	orm.AddHasMany(shops, "Items", items, orm.HasManyConfig{ForeignKey: []string{"shop_id"}})
	orm.AddBelongsToMany(shops, "Labels", labels, orm.BelongsToManyConfig{ForeignKey: "shop_id", TargetForeignKey: "label_id"})
	items.Rules().Add(orm.RuleInvoker[Item]{Name: "notBroken", ErrorField: "name", Rule: func(_ context.Context, i *Item) (bool, error) {
		return i.Name != "broken", nil
	}})
	return shops, items, labels, conn
}
