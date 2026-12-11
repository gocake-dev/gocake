package api

import (
	"context"
	"strconv"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/datasource/paging"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/view"

	"github.com/gocake-dev/gocake/examples/depot/model"
)

// ProductsController is the products resource of the API.
type ProductsController struct {
	controller.BaseController
	Products *model.ProductsTable
}

// BeforeFilter renders every action as JSON, whatever the client
// accepts: the API has no HTML templates.
func (c *ProductsController) BeforeFilter(_ context.Context) error {
	c.ViewBuilder().SetClass(view.JSONView)
	return nil
}

// Index lists the products a page at a time, by name unless the sort and
// direction query parameters choose another order. ?category_id=<id>
// keeps the products linked to one category, through an inner join on the
// Categories association; Distinct folds a product the join finds twice.
func (c *ProductsController) Index(ctx context.Context) error {
	query := c.Products.Find()
	if raw := c.Request().Query().Get("category_id"); raw != "" {
		categoryID, err := strconv.Atoi(raw)
		if err != nil {
			return cakehttp.NewBadRequestError("category_id must be an integer")
		}
		query = query.InnerJoinWith("Categories").
			Where(map[string]any{"Categories.id": categoryID}).Distinct()
	}
	products, err := controller.Paginate(ctx, c, query, paging.Settings{
		Order: []paging.Order{{Field: "Products.name", Direction: paging.Asc}},
	})
	if err != nil {
		return err
	}
	c.Set("products", products)
	c.ViewBuilder().SetOption("serialize", []string{"products"})
	return nil
}

// View shows one product with its supplier, detail, categories, stock
// movements and stock, or answers 404.
func (c *ProductsController) View(ctx context.Context, id int) error {
	product, err := c.Products.FindWithStock().Contain("Suppliers", "ProductDetails", "Categories").
		Where(map[string]any{c.Products.AliasField("id"): id}).FirstOrFail(ctx)
	if err != nil {
		return err
	}
	return c.serialize(product)
}

// Add creates a product from the request body and answers 201 with it,
// or 422 with the validation errors.
func (c *ProductsController) Add(ctx context.Context) error {
	product, err := c.Products.NewEntity(ctx, c.Request().ParsedBody(), productAssociations()...)
	if err != nil {
		return err
	}
	return c.save(ctx, product, 201)
}

// Edit changes the fields the request body names (PUT and PATCH alike)
// and answers with the product, or 422 with the validation errors. The
// detail is loaded first, so that one sent in the body changes it rather
// than adding a second.
func (c *ProductsController) Edit(ctx context.Context, id int) error {
	product, err := c.Products.Find().Contain("ProductDetails").
		Where(map[string]any{c.Products.AliasField("id"): id}).FirstOrFail(ctx)
	if err != nil {
		return err
	}
	if err := c.Products.PatchEntity(ctx, product, c.Request().ParsedBody(), productAssociations()...); err != nil {
		return err
	}
	return c.save(ctx, product, 200)
}

// productAssociations are the associations a request body may reach: the
// product's detail, and its categories by "_ids" only. Category opens its
// name to request data, so without OnlyIDs a keyed row in "categories"
// ({"id": 3, "name": "x"}) would rename the stored category when the
// product is saved; the API links categories, it does not edit them.
func productAssociations() []orm.MarshalOption {
	return []orm.MarshalOption{orm.Associated("ProductDetails"), orm.AssociatedWith("Categories", orm.OnlyIDs())}
}

// Delete removes the product and answers 204 with no body.
func (c *ProductsController) Delete(ctx context.Context, id int) error {
	product, err := c.Products.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := c.Products.DeleteOrFail(ctx, product); err != nil {
		return err
	}
	c.Response().SetStatus(204)
	c.DisableAutoRender()
	return nil
}

// save saves the product and answers with it and status, or with 422
// and the errors of the product and its detail under "errors".
func (c *ProductsController) save(ctx context.Context, product *model.Product, status int) error {
	saved, err := c.Products.Save(ctx, product)
	if err != nil {
		return err
	}
	if !saved {
		c.Response().SetStatus(422)
		c.Set("errors", orm.ErrorsOf(product))
		c.ViewBuilder().SetOption("serialize", []string{"errors"})
		return nil
	}
	c.Response().SetStatus(status)
	return c.serialize(product)
}

// serialize answers with the product under "product".
func (c *ProductsController) serialize(product *model.Product) error {
	c.Set("product", product)
	c.ViewBuilder().SetOption("serialize", []string{"product"})
	return nil
}
