package api

import (
	"context"
	"strconv"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/view"

	"github.com/gocake-dev/gocake/examples/depot/model"
)

// StockMovementsController is the movements resource nested under a
// product: /api/products/{product_id}/movements.
type StockMovementsController struct {
	controller.BaseController
	Products       *model.ProductsTable
	StockMovements *model.StockMovementsTable
}

// BeforeFilter renders every action as JSON, whatever the client
// accepts: the API has no HTML templates.
func (c *StockMovementsController) BeforeFilter(_ context.Context) error {
	c.ViewBuilder().SetClass(view.JSONView)
	return nil
}

// Index lists the product's movements, oldest first, or answers 404 when
// there is no such product.
func (c *StockMovementsController) Index(ctx context.Context) error {
	product, err := c.product(ctx)
	if err != nil {
		return err
	}
	movements, err := c.StockMovements.Find().
		Where(map[string]any{c.StockMovements.AliasField("product_id"): product.ID}).
		OrderByAsc(c.StockMovements.AliasField("id")).All(ctx)
	if err != nil {
		return err
	}
	c.Set("movements", movements)
	c.ViewBuilder().SetOption("serialize", []string{"movements"})
	return nil
}

// Add records a movement of the product from the request body and
// answers 201 with it, 422 with the validation errors, or 404 when there
// is no such product.
func (c *StockMovementsController) Add(ctx context.Context) error {
	product, err := c.product(ctx)
	if err != nil {
		return err
	}
	movement, err := c.StockMovements.NewEntity(ctx, c.Request().ParsedBody())
	if err != nil {
		return err
	}
	movement.ProductID = product.ID
	movement.SetDirty("product_id", true)
	saved, err := c.StockMovements.Save(ctx, movement)
	if err != nil {
		return err
	}
	if !saved {
		c.Response().SetStatus(422)
		c.Set("errors", orm.ErrorsOf(movement))
		c.ViewBuilder().SetOption("serialize", []string{"errors"})
		return nil
	}
	c.Response().SetStatus(201)
	c.Set("movement", movement)
	c.ViewBuilder().SetOption("serialize", []string{"movement"})
	return nil
}

// product returns the product the URL's product_id names, or a 404
// error when it names none.
func (c *StockMovementsController) product(ctx context.Context) (*model.Product, error) {
	params, _ := routing.RequestParams(c.Request())
	raw, _ := params.Get("product_id")
	id, err := strconv.Atoi(raw)
	if err != nil || id <= 0 {
		return nil, cakehttp.NewNotFoundError("Not Found")
	}
	return c.Products.Get(ctx, id)
}
