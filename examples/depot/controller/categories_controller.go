// Package controller holds the depot's HTML controllers; the JSON API's
// are in controller/api.
package controller

import (
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/scaffold"

	"github.com/gocake-dev/gocake/examples/depot/model"
)

// CategoriesController is scaffolded: /categories lists, shows, adds,
// edits and deletes categories with no action methods and no templates
// of its own, as a CakePHP 2 controller with `public $scaffold;` did.
type CategoriesController struct {
	controller.BaseController
	*scaffold.Scaffold[model.Category]
}

// NewCategoriesController returns the scaffolded controller of the
// categories table. A scaffold is read-only until its writes are enabled;
// the depot is a public demonstration without sign-in, so it serves every
// write to anyone (AllowPublicWrites) and names the fields a form may set.
func NewCategoriesController(categories *model.CategoriesTable) *CategoriesController {
	s := scaffold.New(categories.Table)
	s.Writes = scaffold.AllowAllWrites
	s.AllowPublicWrites = true
	s.FormFields = []string{"name", "group", "order"}
	return &CategoriesController{Scaffold: s}
}
