// Package scaffolding holds tested samples for multi-tenant and JSON REST scaffolding.
package scaffolding

import (
	"context"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/scaffold"
	"github.com/gocake-dev/gocake/view"
)

// Ticket is a tenant-scoped support ticket.
type Ticket struct {
	orm.Entity
	ID             int    `json:"id" orm:"id"`
	OrganizationID int    `json:"organization_id" orm:"organization_id"`
	RequesterID    int    `json:"requester_id" orm:"requester_id"`
	Subject        string `json:"subject" orm:"subject"`
	Status         string `json:"status" orm:"status"`
	Priority       string `json:"priority" orm:"priority"`
}

// TicketsController serves tenant-scoped tickets via HTML and JSON REST API.
type TicketsController struct {
	controller.BaseController
	*scaffold.Scaffold[Ticket]
	OrgID  int
	UserID int
}

// NewTicketsAPI returns a tenant-scoped JSON REST scaffold controller.
func NewTicketsAPI(tickets *orm.Table[Ticket], onCreate func(*Ticket)) *TicketsController {
	s := scaffold.NewAPI(tickets)
	s.Writes = scaffold.AllowAllWrites
	s.AddFields = []string{"subject", "priority"}
	s.EditFields = []string{"subject", "status", "priority"}
	s.ScopeQuery = func(_ context.Context, ctrl controller.Controller, q *orm.Query[Ticket]) (*orm.Query[Ticket], error) {
		tc := ctrl.(*TicketsController)
		return q.Where(map[string]any{"Tickets.organization_id": tc.OrgID}), nil
	}
	s.Authorize = func(_ context.Context, ctrl controller.Controller, _ string, t *Ticket) error {
		tc := ctrl.(*TicketsController)
		if t != nil && t.OrganizationID != 0 && t.OrganizationID != tc.OrgID {
			return cakehttp.NewForbiddenError("cross-tenant access denied")
		}
		return nil
	}
	s.BeforeMarshal = func(_ context.Context, ctrl controller.Controller, action string, data map[string]any) error {
		if action == "add" {
			tc := ctrl.(*TicketsController)
			data["organization_id"] = tc.OrgID
			data["requester_id"] = tc.UserID
			data["status"] = "open"
		}
		return nil
	}
	s.AfterSave = func(_ context.Context, _ controller.Controller, action string, entity *Ticket) error {
		if action == "add" && onCreate != nil {
			onCreate(entity)
		}
		return nil
	}
	s.Filters = []scaffold.Filter{
		{Field: "status", Options: []view.Option{{Value: "open", Text: "Open"}, {Value: "closed", Text: "Closed"}}},
		{Field: "subject", Mode: scaffold.FilterSearch, Param: "q"},
	}
	return &TicketsController{Scaffold: s}
}
