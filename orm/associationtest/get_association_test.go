package associationtest

import (
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/orm"
)

// Code that holds only the source table (a baked controller) reaches an
// association's target through GetAssociation; asking for one the table
// has not got is a mistake whose message lists the ones it has, so the
// typo is easy to see.
//
// Ports: ORM/TableTest::testGetAssociationNonExistent
func TestGetAssociation(t *testing.T) {
	stories := orm.NewTable[ormtest.Story](orm.TableConfig{Alias: "Stories"})
	authors := orm.NewTable[ormtest.Author](orm.TableConfig{Alias: "Authors"})
	if _, err := stories.GetAssociation("FooBar"); !errors.Is(err, orm.ErrUnknownAssociation) ||
		err.Error() != "orm: unknown association: The `FooBar` association is not defined on `Stories`." {
		t.Fatalf("no associations: %v", err)
	}
	orm.AddBelongsTo(stories, "Authors", authors, orm.BelongsToConfig{})
	a, err := stories.GetAssociation("Authors")
	if err != nil || a.Name() != "Authors" || a.TargetTable().Alias() != "Authors" || a.Type() != orm.ManyToOne {
		t.Fatalf("Authors: %v, %v", a, err)
	}
	if _, err := stories.GetAssociation("FooBar"); err == nil ||
		err.Error() != "orm: unknown association: The `FooBar` association is not defined on `Stories`.\nValid associations are: Authors" {
		t.Fatalf("FooBar: %v", err)
	}
}
