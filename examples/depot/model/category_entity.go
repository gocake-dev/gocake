package model

import "github.com/gocake-dev/gocake/orm"

// Category is a row of the categories table. Group and Order are columns
// named after SQL keywords.
type Category struct {
	orm.Entity
	ID    int     `json:"id"`
	Name  string  `json:"name"`
	Group *string `json:"group"`
	Order int     `json:"order"`
}

// Accessible opens the name, group and order to request data; the key
// belongs to the table.
func (Category) Accessible() map[string]bool {
	return map[string]bool{"name": true, "group": true, "order": true}
}
