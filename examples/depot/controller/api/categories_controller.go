package api

import (
	"context"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/datasource/paging"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/view"

	"github.com/gocake-dev/gocake/examples/depot/model"
)

// CategoriesController is the categories resource of the API.
type CategoriesController struct {
	controller.BaseController
	Categories *model.CategoriesTable
}

// BeforeFilter renders every action as JSON, whatever the client
// accepts: the API has no HTML templates.
func (c *CategoriesController) BeforeFilter(_ context.Context) error {
	c.ViewBuilder().SetClass(view.JSONView)
	return nil
}

// Index lists the categories a page at a time, by name unless the sort and
// direction query parameters choose another order. ?group=<name> keeps
// the categories of one group.
func (c *CategoriesController) Index(ctx context.Context) error {
	query := c.Categories.Find()
	if group := c.Request().Query().Get("group"); group != "" {
		query = query.Where(map[string]any{c.Categories.AliasField("group"): group})
	}
	categories, err := controller.Paginate(ctx, c, query, paging.Settings{
		Order: []paging.Order{{Field: "Categories.name", Direction: paging.Asc}},
	})
	if err != nil {
		return err
	}
	c.Set("categories", categories)
	c.ViewBuilder().SetOption("serialize", []string{"categories"})
	return nil
}

// View shows one category, or answers 404.
func (c *CategoriesController) View(ctx context.Context, id int) error {
	category, err := c.Categories.Get(ctx, id)
	if err != nil {
		return err
	}
	return c.serialize(category)
}

// Add creates a category from the request body and answers 201 with it,
// or 422 with the validation errors.
func (c *CategoriesController) Add(ctx context.Context) error {
	category, err := c.Categories.NewEntity(ctx, c.Request().ParsedBody())
	if err != nil {
		return err
	}
	return c.save(ctx, category, 201)
}

// Edit changes the fields the request body names (PUT and PATCH alike)
// and answers with the category, or 422 with the validation errors.
func (c *CategoriesController) Edit(ctx context.Context, id int) error {
	category, err := c.Categories.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := c.Categories.PatchEntity(ctx, category, c.Request().ParsedBody()); err != nil {
		return err
	}
	return c.save(ctx, category, 200)
}

// Delete removes the category and answers 204 with no body.
func (c *CategoriesController) Delete(ctx context.Context, id int) error {
	category, err := c.Categories.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := c.Categories.DeleteOrFail(ctx, category); err != nil {
		return err
	}
	c.Response().SetStatus(204)
	c.DisableAutoRender()
	return nil
}

// save saves the category and answers with it and status, or with 422
// and the category's errors under "errors".
func (c *CategoriesController) save(ctx context.Context, category *model.Category, status int) error {
	saved, err := c.Categories.Save(ctx, category)
	if err != nil {
		return err
	}
	if !saved {
		c.Response().SetStatus(422)
		c.Set("errors", orm.ErrorsOf(category))
		c.ViewBuilder().SetOption("serialize", []string{"errors"})
		return nil
	}
	c.Response().SetStatus(status)
	return c.serialize(category)
}

// serialize answers with the category under "category".
func (c *CategoriesController) serialize(category *model.Category) error {
	c.Set("category", category)
	c.ViewBuilder().SetOption("serialize", []string{"category"})
	return nil
}
