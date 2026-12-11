package scaffolding_test

import (
	"testing"

	"github.com/gocake-dev/gocake/docs/samples/scaffolding"
	"github.com/gocake-dev/gocake/orm"
)

func TestNewTicketsAPI(t *testing.T) {
	tickets := orm.NewTable[scaffolding.Ticket](orm.TableConfig{
		Alias: "Tickets",
		Table: "tickets",
	})
	ctrl := scaffolding.NewTicketsAPI(tickets, nil)
	if ctrl == nil || ctrl.Scaffold == nil || !ctrl.Scaffold.JSON {
		t.Fatalf("expected JSON API scaffold controller")
	}
}
