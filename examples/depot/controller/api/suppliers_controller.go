// Package api holds the controllers of the depot's JSON API, the Api
// routing prefix (CakePHP's src/Controller/Api).
package api

import (
	"context"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/datasource/paging"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/view"

	"github.com/gocake-dev/gocake/examples/depot/model"
)

// SuppliersController is the suppliers resource of the API.
type SuppliersController struct {
	controller.BaseController
	Suppliers *model.SuppliersTable
}

// BeforeFilter renders every action as JSON, whatever the client
// accepts: the API has no HTML templates.
func (c *SuppliersController) BeforeFilter(_ context.Context) error {
	c.ViewBuilder().SetClass(view.JSONView)
	return nil
}

// Index lists the suppliers a page at a time, by name unless the sort and
// direction query parameters choose another order.
func (c *SuppliersController) Index(ctx context.Context) error {
	suppliers, err := controller.Paginate(ctx, c, c.Suppliers.Find(), paging.Settings{
		Order: []paging.Order{{Field: "Suppliers.name", Direction: paging.Asc}},
	})
	if err != nil {
		return err
	}
	c.Set("suppliers", suppliers)
	c.ViewBuilder().SetOption("serialize", []string{"suppliers"})
	return nil
}

// View shows one supplier with its products and their categories, or
// answers 404.
func (c *SuppliersController) View(ctx context.Context, id int) error {
	supplier, err := c.Suppliers.Find().Contain("Products.Categories").
		Where(map[string]any{c.Suppliers.AliasField("id"): id}).FirstOrFail(ctx)
	if err != nil {
		return err
	}
	return c.serialize(supplier)
}

// Add creates a supplier from the request body and answers 201 with it,
// or 422 with the validation errors.
func (c *SuppliersController) Add(ctx context.Context) error {
	supplier, err := c.Suppliers.NewEntity(ctx, c.Request().ParsedBody())
	if err != nil {
		return err
	}
	return c.save(ctx, supplier, 201)
}

// Edit changes the fields the request body names (PUT and PATCH alike)
// and answers with the supplier, or 422 with the validation errors.
func (c *SuppliersController) Edit(ctx context.Context, id int) error {
	supplier, err := c.Suppliers.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := c.Suppliers.PatchEntity(ctx, supplier, c.Request().ParsedBody()); err != nil {
		return err
	}
	return c.save(ctx, supplier, 200)
}

// Delete removes the supplier and answers 204 with no body.
func (c *SuppliersController) Delete(ctx context.Context, id int) error {
	supplier, err := c.Suppliers.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := c.Suppliers.DeleteOrFail(ctx, supplier); err != nil {
		return err
	}
	c.Response().SetStatus(204)
	c.DisableAutoRender()
	return nil
}

// save saves the supplier and answers with it and status, or with 422
// and the supplier's errors under "errors".
func (c *SuppliersController) save(ctx context.Context, supplier *model.Supplier, status int) error {
	saved, err := c.Suppliers.Save(ctx, supplier)
	if err != nil {
		return err
	}
	if !saved {
		c.Response().SetStatus(422)
		c.Set("errors", orm.ErrorsOf(supplier))
		c.ViewBuilder().SetOption("serialize", []string{"errors"})
		return nil
	}
	c.Response().SetStatus(status)
	return c.serialize(supplier)
}

// serialize answers with the supplier under "supplier".
func (c *SuppliersController) serialize(supplier *model.Supplier) error {
	c.Set("supplier", supplier)
	c.ViewBuilder().SetOption("serialize", []string{"supplier"})
	return nil
}
