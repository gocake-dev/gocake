package model

import (
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// SuppliersTable is the gateway to the suppliers table.
type SuppliersTable struct {
	*orm.Table[Supplier]
}

// NewSuppliersTable returns the suppliers table on the default
// connection: suppliers are validated and keep their created and
// modified times.
func NewSuppliersTable() *SuppliersTable {
	t := &SuppliersTable{Table: orm.NewTable[Supplier](orm.TableConfig{Alias: "Suppliers"})}
	t.SetValidator(orm.DefaultValidator, t.validationDefault(validation.NewValidator()))
	t.AddBehavior("Timestamp", &orm.TimestampBehavior{})
	return t
}

// validationDefault wants a name of at most 255 characters, and an email
// address when one is given.
func (t *SuppliersTable) validationDefault(v *validation.Validator) *validation.Validator {
	v.RequirePresence("name", validation.On(validation.OnCreate)).
		NotEmptyString("name").
		MaxLength("name", 255)
	v.AllowEmptyString("email").
		Email("email").
		MaxLength("email", 255)
	return v
}
