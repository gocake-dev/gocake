package orm_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/gocake-dev/gocake/orm"
)

// A query that finds nothing answers [] in a JSON API, not null.
func TestAllReturnsEmptySliceForNoRows(t *testing.T) {
	type nothing struct {
		ID int `orm:"id"`
	}
	q := orm.NewTable[nothing](orm.TableConfig{Alias: "Nothings", Table: "nothings"}).Find().SetResult(nil)
	rows, err := q.All(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rows == nil {
		t.Fatal("All returned a nil slice for an empty result")
	}
	if raw, _ := json.Marshal(rows); string(raw) != "[]" {
		t.Fatalf("an empty result encodes as %s, want []", raw)
	}
}
