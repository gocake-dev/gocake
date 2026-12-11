package command_test

import (
	"testing"

	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

type postEntity struct {
	orm.Entity
	ID int
}

// Ports: Console/CommandTest::testConstructorSetsLocator
func TestCommandConstructorSetsLocator(t *testing.T) {
	cmd := &command.Command{}
	locator := cmd.TableLocator()
	if locator == nil {
		t.Fatal("TableLocator() returned nil")
	}
}

// Ports: Console/CommandTest::testConstructorAutoLoadModel
func TestCommandConstructorAutoLoadModel(t *testing.T) {
	locator := orm.NewTableLocator()
	locator.Register("Posts", func(_ *orm.TableLocator, cfg orm.TableConfig) (datasource.Repository, error) {
		return orm.NewTable[postEntity](cfg), nil
	})

	cmd := &command.Command{}
	cmd.SetTableLocator(locator)
	cmd.SetDefaultTable("Posts")

	repo, err := cmd.FetchTable("")
	if err != nil {
		t.Fatalf("FetchTable: %v", err)
	}
	tbl, ok := repo.(*orm.Table[postEntity])
	if !ok {
		t.Fatalf("got %T, want *orm.Table[postEntity]", repo)
	}
	if tbl.Alias() != "Posts" {
		t.Fatalf("Alias = %q, want Posts", tbl.Alias())
	}
}
