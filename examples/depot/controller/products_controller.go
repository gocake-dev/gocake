package controller

import (
	"context"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/scaffold"
	"github.com/gocake-dev/gocake/view"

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
//
// The depot is a public demonstration without sign-in: every write is
// served to anyone (AllowPublicWrites), limited to the fields FormFields
// names. The pages show a product's associations (ReadAssociations), and
// its forms offer every supplier and category (AssociationOptions): the
// depot has one tenant, so the whole tables are the choices.
func NewProductsController(products *model.ProductsTable) *ProductsController {
	s := scaffold.New(products.Table)
	s.Prefixes = map[string]string{"Suppliers": "Admin"}
	s.Writes = scaffold.AllowAllWrites
	s.AllowPublicWrites = true
	s.FormFields = []string{"supplier_id", "name", "price", "categories"}
	s.ReadAssociations = []string{
		"Suppliers",
		"ProductDetails",
		"Categories",
		"StockMovements",
	}
	s.AssociationOptions = func(
		ctx context.Context,
		_ controller.Controller,
		alias string,
	) ([]view.Option, error) {
		switch alias {
		case "Suppliers", "Categories":
			a, err := products.GetAssociation(alias)
			if err != nil {
				return nil, err
			}
			rows, err := a.TargetTable().FindList(ctx)
			if err != nil {
				return nil, err
			}
			return scaffold.OptionsFromList(rows), nil
		default:
			return []view.Option{}, nil
		}
	}
	return &ProductsController{Scaffold: s}
}
