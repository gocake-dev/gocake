package scaffold_test

import (
	"context"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/scaffold"
	"github.com/gocake-dev/gocake/view"
)

// opened configures sc as the tests of the scaffold's pages need it: every
// write served publicly, every visible column and belongsToMany property
// writable, every association readable, and every row of an association's
// target offered as a choice. Scaffolds are read-only and expose nothing
// by default; the tests of that policy build theirs without this helper.
// A test changes any of it afterwards.
func opened[E any](t testing.TB, table *orm.Table[E], sc *scaffold.Scaffold[E]) *scaffold.Scaffold[E] {
	t.Helper()
	sc.Writes = scaffold.AllowAllWrites
	sc.AllowPublicWrites = true
	columns, err := table.Columns(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	hidden := table.HiddenFields()
	for _, col := range columns {
		if !slices.Contains(hidden, col.Name) {
			sc.FormFields = append(sc.FormFields, col.Name)
		}
	}
	for _, a := range table.Associations().All() {
		sc.ReadAssociations = append(sc.ReadAssociations, a.Name())
		if a.Type() == orm.ManyToMany {
			sc.FormFields = append(sc.FormFields, a.Property())
		}
	}
	sc.AssociationOptions = allOptions(table)
	return sc
}

// allOptions offers every row of an association's target table.
func allOptions[E any](table *orm.Table[E]) func(context.Context, controller.Controller, string) ([]view.Option, error) {
	return func(ctx context.Context, _ controller.Controller, alias string) ([]view.Option, error) {
		a, err := table.GetAssociation(alias)
		if err != nil {
			return nil, err
		}
		rows, err := a.TargetTable().FindList(ctx)
		if err != nil {
			return nil, err
		}
		return scaffold.OptionsFromList(rows), nil
	}
}
