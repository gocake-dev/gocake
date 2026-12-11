package controller

import (
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/scaffold"

	"github.com/gocake-dev/gocake/examples/depot/model"
)

// ProductsController is scaffolded: /products lists, shows, adds, edits
// and deletes products with the framework's scaffold pages.
type ProductsController struct {
	controller.BaseController
	*scaffold.Scaffold[model.Product]
}

// NewProductsController returns the scaffolded controller of the
// products table. Suppliers have pages only under the Admin prefix, so
// the links to a product's supplier go there.
func NewProductsController(products *model.ProductsTable) *ProductsController {
	s := scaffold.New(products.Table)
	s.Prefixes = map[string]string{"Suppliers": "Admin"}
	return &ProductsController{Scaffold: s}
}
