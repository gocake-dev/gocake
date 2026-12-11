package model

import (
	"time"

	"github.com/gocake-dev/gocake/orm"
)

// Supplier is a row of the suppliers table. JSON keys are the column
// names, as CakePHP serializes an entity.
type Supplier struct {
	orm.Entity
	ID       int       `json:"id"`
	Name     string    `json:"name"`
	Email    *string   `json:"email"`
	Created  time.Time `json:"created"`
	Modified time.Time `json:"modified"`
	// Products are the supplier's products, when a query contains them.
	Products []Product `json:"products,omitzero"`
}

// Accessible opens the name and email to request data; the key and the
// timestamps belong to the table.
func (Supplier) Accessible() map[string]bool {
	return map[string]bool{"name": true, "email": true}
}
