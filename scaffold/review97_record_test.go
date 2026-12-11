package scaffold

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
)

type review97Record struct {
	ID       int
	ParentID *int
	Parent   *review97Parent
}
type review97Parent struct {
	ID   int
	Name string
}

func TestReview97RecordMissingColumnsReturnErrors(t *testing.T) {
	row := &review97Record{ID: 1, ParentID: new(2), Parent: &review97Parent{ID: 2, Name: "parent"}}
	source := orm.NewTable[review97Record](orm.TableConfig{Alias: "Children"})
	target := orm.NewTable[review97Parent](orm.TableConfig{Alias: "Parents"})
	assoc := orm.AddBelongsTo(source, "Parents", target, orm.BelongsToConfig{Property: "parent", ForeignKey: []string{"parent_id"}})
	for _, tc := range []struct{ name, key, column, displayField, assocKey string }{
		{"key", "absent", "id", "name", "id"},
		{"column", "id", "absent", "name", "id"},
		{"display", "id", "parent_id", "absent", "id"},
		{"association key", "id", "parent_id", "name", "absent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assocs := []association{{Association: assoc, info: AssociationInfo{ForeignKey: "parent_id", PrimaryKey: tc.assocKey, DisplayField: tc.displayField}}}
			_, err := record([]schema.Column{{Name: tc.column}}, tc.key, linker{}, row, assocs, nil)
			if err == nil || !strings.Contains(err.Error(), `column "absent"`) {
				t.Fatalf("%v", err)
			}
		})
	}
	rec, err := record([]schema.Column{{Name: "parent_id"}}, "id", linker{}, &review97Record{ID: 1}, nil, nil)
	if err != nil || rec.Fields[0].Value != "" {
		t.Fatalf("NULL column: %+v, %v", rec, err)
	}
}

func TestReview97RecordRoutingErrorsAreReturned(t *testing.T) {
	req := cakehttp.NewServerRequest(httptest.NewRequest("GET", "/", nil))
	// No routing context can reverse route any of the record's actions.
	broken := linker{req: req, u: routing.URLArray{Controller: "Missing"}}
	row := &review97Record{ID: 1, ParentID: new(2), Parent: &review97Parent{ID: 2, Name: "parent"}}
	if _, err := record(nil, "id", broken, row, nil, nil); err == nil {
		t.Fatal("record action routing error was discarded")
	}
	source := orm.NewTable[review97Record](orm.TableConfig{Alias: "Children"})
	target := orm.NewTable[review97Parent](orm.TableConfig{Alias: "Parents"})
	assoc := orm.AddBelongsTo(source, "Parents", target, orm.BelongsToConfig{Property: "parent", ForeignKey: []string{"parent_id"}})
	assocs := []association{{Association: assoc, link: broken, info: AssociationInfo{ForeignKey: "parent_id", PrimaryKey: "id", DisplayField: "name"}}}
	if _, err := record([]schema.Column{{Name: "parent_id"}}, "id", linker{}, row, assocs, nil); err == nil {
		t.Fatal("associated record routing error was discarded")
	}
}
