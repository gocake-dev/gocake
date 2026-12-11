package model

import (
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// CategoriesTable is the gateway to the categories table.
type CategoriesTable struct {
	*orm.Table[Category]
}

// NewCategoriesTable returns the categories table on the default
// connection; categories are validated.
func NewCategoriesTable() *CategoriesTable {
	t := &CategoriesTable{Table: orm.NewTable[Category](orm.TableConfig{Alias: "Categories"})}
	t.SetValidator(orm.DefaultValidator, t.validationDefault(validation.NewValidator()))
	return t
}

// validationDefault wants a name of at most 255 characters, a group of at
// most 100 when one is given, and an integer order.
func (t *CategoriesTable) validationDefault(v *validation.Validator) *validation.Validator {
	v.RequirePresence("name", validation.On(validation.OnCreate)).
		NotEmptyString("name").
		MaxLength("name", 255)
	v.AllowEmptyString("group").
		MaxLength("group", 100)
	v.AllowEmptyString("order").
		Integer("order")
	return v
}
