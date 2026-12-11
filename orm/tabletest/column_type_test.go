package tabletest

import (
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/orm"
)

// columnTyped has a bool, a nullable bool and a renamed column.
type columnTyped struct {
	ID     int
	Active bool
	Shown  *bool
	Label  string `orm:"caption"`
}

// A form decides on a checkbox from the column's type, so the type must be
// known even for a nil entity or a nil *bool, which have no value to look at.
func TestColumnType(t *testing.T) {
	cases := []struct {
		entity any
		column string
		want   reflect.Kind
		ok     bool
	}{
		{columnTyped{}, "active", reflect.Bool, true},
		{&columnTyped{}, "shown", reflect.Bool, true},
		{(*columnTyped)(nil), "shown", reflect.Bool, true},
		{&columnTyped{}, "caption", reflect.String, true},
		{&columnTyped{}, "id", reflect.Int, true},
		{&columnTyped{}, "label", reflect.Invalid, false},
		{42, "id", reflect.Invalid, false},
		{nil, "id", reflect.Invalid, false},
	}
	for _, c := range cases {
		got, ok := orm.ColumnType(c.entity, c.column)
		if ok != c.ok || ok && got.Kind() != c.want {
			t.Errorf("ColumnType(%T, %q) = %v, %v; want %v, %v", c.entity, c.column, got, ok, c.want, c.ok)
		}
	}
}
