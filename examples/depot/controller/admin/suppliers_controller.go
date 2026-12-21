// Package admin holds the depot's controllers under the Admin routing
// prefix (/admin).
package admin

import (
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/datasource/paging"
	"github.com/gocake-dev/gocake/scaffold"

	"github.com/gocake-dev/gocake/examples/depot/model"
)

// SuppliersController is scaffolded under the Admin prefix:
// /admin/suppliers lists, shows, adds, edits and deletes suppliers, and
// its links and redirects stay under /admin. The list shows the newest
// suppliers first.
type SuppliersController struct {
	controller.BaseController
	*scaffold.Scaffold[model.Supplier]
}

// NewSuppliersController returns the scaffolded controller of the
// suppliers table. The Admin prefix is routing only: it does not sign
// anyone in. The depot is a public demonstration, so the writes are served
// to anyone (AllowPublicWrites); an application with real administrators
// sets Authorize instead. A supplier's page lists its products.
func NewSuppliersController(suppliers *model.SuppliersTable) *SuppliersController {
	s := scaffold.New(suppliers.Table)
	s.Paginate = paging.Settings{Order: []paging.Order{{Field: "id", Direction: "desc"}}}
	s.Writes = scaffold.AllowAllWrites
	s.AllowPublicWrites = true
	s.FormFields = []string{"name", "email"}
	s.ReadAssociations = []string{"Products"}
	return &SuppliersController{Scaffold: s}
}
