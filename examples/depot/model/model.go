// Package model holds the depot's tables and entities: <name>_table.go
// and <name>_entity.go, as CakePHP keeps them in Model/Table and
// Model/Entity.
package model

import "github.com/gocake-dev/gocake/orm"

// Tables are the depot's tables, with their associations.
type Tables struct {
	Suppliers      *SuppliersTable
	Products       *ProductsTable
	ProductDetails *ProductDetailsTable
	Categories     *CategoriesTable
	StockMovements *StockMovementsTable
}

// NewTables returns the depot's tables on the default connection. Each
// table adds its own associations in its constructor; the one that would
// need a table not made yet (suppliers have many products, and products
// belong to suppliers) is added here: deleting a supplier deletes its
// products one by one, so that each product's detail, movements and
// category links go with it.
func NewTables() *Tables {
	t := &Tables{
		Suppliers:      NewSuppliersTable(),
		ProductDetails: NewProductDetailsTable(),
		Categories:     NewCategoriesTable(),
		StockMovements: NewStockMovementsTable(),
	}
	t.Products = NewProductsTable(t.Suppliers, t.ProductDetails, t.Categories, t.StockMovements)
	orm.AddHasMany(t.Suppliers.Table, "Products", t.Products.Table, orm.HasManyConfig{Dependent: true, CascadeCallbacks: true})
	return t
}
