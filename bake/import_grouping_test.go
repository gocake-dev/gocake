package bake_test

import (
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/bake"
)

func TestBakeModelEntityImportGrouping(t *testing.T) {
	// With stdlib imports (encoding/json and time), stdlib must be separated from
	// external imports by a blank line (goimports grouping).
	mWithStd := &bake.Model{
		Table:        "events",
		Alias:        "Events",
		Entity:       "Event",
		PrimaryKey:   "id",
		DisplayField: "name",
		Columns: []bake.Column{
			{Field: "ID", GoType: "int"},
			{Field: "Payload", GoType: "json.RawMessage"},
			{Field: "Created", GoType: "time.Time"},
		},
	}
	mWithStd.Columns[0].Name = "id"
	mWithStd.Columns[1].Name = "payload"
	mWithStd.Columns[2].Name = "created"

	src, err := mWithStd.EntitySource(bake.Target{Package: "model"})
	if err != nil {
		t.Fatal(err)
	}
	wantBlock := "import (\n\t\"encoding/json\"\n\t\"time\"\n\n\t\"github.com/gocake-dev/gocake/orm\"\n)"
	if !strings.Contains(string(src), wantBlock) {
		t.Errorf("stdlib and external imports are not cleanly grouped:\n%s", string(src))
	}

	// Without stdlib imports, only the single orm import is emitted cleanly.
	mNoStd := &bake.Model{
		Table:        "tags",
		Alias:        "Tags",
		Entity:       "Tag",
		PrimaryKey:   "id",
		DisplayField: "name",
		Columns: []bake.Column{
			{Field: "ID", GoType: "int"},
			{Field: "Name", GoType: "string"},
		},
	}
	mNoStd.Columns[0].Name = "id"
	mNoStd.Columns[1].Name = "name"

	src2, err := mNoStd.EntitySource(bake.Target{Package: "model"})
	if err != nil {
		t.Fatal(err)
	}
	wantSingle := "import (\n\t\"github.com/gocake-dev/gocake/orm\"\n)"
	if !strings.Contains(string(src2), wantSingle) {
		t.Errorf("single import block unexpected:\n%s", string(src2))
	}
}
