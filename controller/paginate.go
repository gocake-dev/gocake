package controller

import (
	"context"
	"errors"
	"fmt"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/datasource/paging"
)

// Finder is a datasource.Repository that produces a paginatable query.
type Finder[T any, Q paging.Query[T, Q]] interface {
	datasource.Repository
	Find() Q
}

// Paginate reads the page of q that the controller's request asks for
// (its page, limit, sort and direction query parameters) with the
// settings merged over BaseController.PaginateSettings(), Controller::paginate.
// A page after the last answers 404. Set the result as a view variable; the
// view's paginator helper finds it there:
//
//	articles, err := controller.Paginate(ctx, c, c.Articles.Find(), paging.Settings{
//		Order: []paging.Order{{Field: "Articles.created", Direction: paging.Desc}},
//	})
//	if err != nil {
//		return err
//	}
//	c.Set("articles", articles)
//
// Go methods cannot have type parameters, so this is a function taking
// the controller rather than a method of BaseController.
func Paginate[T any, Q paging.Query[T, Q]](ctx context.Context, c Controller, q Q, settings paging.Settings) (*paging.PaginatedResultSet[T], error) {
	b := c.baseController()
	if b.request == nil {
		return nil, errors.New("controller: Paginate needs the request")
	}
	merged := mergePaginateSettings(settings, b.paginateSettings)
	result, err := paging.Paginate(ctx, q, b.request.Query(), merged)
	if _, ok := errors.AsType[*paging.PageOutOfBoundsError](err); ok {
		return nil, cakehttp.NewNotFoundError("")
	}
	return result, err
}

// PaginateSimple paginates q using CakePHP's SimplePaginator (no total count
// or page count), Controller::paginate with className => 'Simple'.
func PaginateSimple[T any, Q paging.Query[T, Q]](ctx context.Context, c Controller, q Q, settings paging.Settings) (*paging.PaginatedResultSet[T], error) {
	b := c.baseController()
	if b.request == nil {
		return nil, errors.New("controller: PaginateSimple needs the request")
	}
	merged := mergePaginateSettings(settings, b.paginateSettings)
	result, err := paging.PaginateSimple(ctx, q, b.request.Query(), merged)
	if _, ok := errors.AsType[*paging.PageOutOfBoundsError](err); ok {
		return nil, cakehttp.NewNotFoundError("")
	}
	return result, err
}

// PaginateModel fetches the repository named alias (or the controller's
// default model class when alias is "") via BaseController.FetchModel, calls
// its Find() method, and paginates the resulting query, Controller::paginate
// with a model name or nil.
func PaginateModel[T any, Q paging.Query[T, Q]](ctx context.Context, c Controller, alias string, settings paging.Settings) (*paging.PaginatedResultSet[T], error) {
	b := c.baseController()
	repo, err := b.FetchModel(alias, "")
	if err != nil {
		return nil, err
	}
	finder, ok := repo.(Finder[T, Q])
	if !ok {
		return nil, fmt.Errorf("controller: repository %q (%T) does not implement Finder", repo.Alias(), repo)
	}
	return Paginate(ctx, c, finder.Find(), settings)
}

func mergePaginateSettings(s, defaults paging.Settings) paging.Settings {
	if s.Limit == 0 {
		s.Limit = defaults.Limit
	}
	if s.MaxLimit == 0 {
		s.MaxLimit = defaults.MaxLimit
	}
	if s.Page == 0 {
		s.Page = defaults.Page
	}
	if len(s.Order) == 0 {
		s.Order = defaults.Order
	}
	if s.SortableFields == nil {
		s.SortableFields = defaults.SortableFields
	}
	if len(s.AllowedParameters) == 0 {
		s.AllowedParameters = defaults.AllowedParameters
	}
	if s.Scope == "" {
		s.Scope = defaults.Scope
	}
	return s
}
