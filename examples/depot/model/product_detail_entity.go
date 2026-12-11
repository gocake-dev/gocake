package model

import "github.com/gocake-dev/gocake/orm"

// ProductDetail is a row of the product_details table, the one detail a
// product has. Weight is in grams and may be unknown.
type ProductDetail struct {
	orm.Entity
	ID        int    `json:"id"`
	ProductID int    `json:"product_id"`
	Sku       string `json:"sku"`
	Weight    *int   `json:"weight"`
}

// Accessible opens the sku and the weight to request data; the product
// the detail belongs to is set when the product is saved.
func (ProductDetail) Accessible() map[string]bool {
	return map[string]bool{"sku": true, "weight": true}
}
