package model

import (
	"time"

	"github.com/gocake-dev/gocake/orm"
)

// Product is a row of the products table. Price is a decimal column,
// kept as text as CakePHP's DecimalType keeps it, so no cent is lost to
// a float.
type Product struct {
	orm.Entity
	ID         int       `json:"id"`
	SupplierID int       `json:"supplier_id"`
	Name       string    `json:"name"`
	Price      string    `json:"price"`
	Created    time.Time `json:"created"`
	Modified   time.Time `json:"modified"`
	// Supplier is the supplier the product belongs to, when a query
	// contains it.
	Supplier *Supplier `json:"supplier,omitempty"`
	// ProductDetail is the product's one detail, when a query contains
	// it or a request sent it.
	ProductDetail *ProductDetail `json:"product_detail,omitempty"`
	// Categories are the categories the product is in, when a query
	// contains them or a request sent their ids ({"_ids": [...]}).
	Categories []Category `json:"categories,omitzero"`
	// StockMovements are what came into and went out of the stock, when
	// a query contains them.
	StockMovements []StockMovement `json:"stock_movements,omitzero"`
	// Stock is the sum of the movements' quantities, a virtual field
	// that ProductsTable.FindWithStock fills.
	Stock int `json:"stock" orm:"stock,virtual"`
}

// Accessible opens the name, price, supplier, detail and categories to
// request data; the key and the timestamps belong to the table.
func (Product) Accessible() map[string]bool {
	return map[string]bool{"name": true, "price": true, "supplier_id": true, "product_detail": true, "categories": true}
}
