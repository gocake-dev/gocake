package controller

import (
	"context"
	"testing"
)

type inspectOneController struct{ BaseController }

func (c *inspectOneController) Index(context.Context) error { return nil }

func TestFactoryInspectOne(t *testing.T) {
	f := NewFactory().
		Register("Billing.Admin/Invoices", func() Controller { return &inspectOneController{} }).
		Register("Broken", func() Controller { panic("an unrelated controller must not be constructed") })

	info, ok := f.InspectOne("Billing.Admin/Invoices")
	if !ok || info.Name != "Billing.Admin/Invoices" || info.Plugin != "Billing" || info.Prefix != "Admin" ||
		info.Type != "*controller.inspectOneController" || len(info.Actions) != 1 || info.Actions[0] != "index" || info.Scaffold != nil {
		t.Fatalf("InspectOne = %+v, %v", info, ok)
	}
	for _, name := range []string{"Invoices", "billing.admin/invoices", ""} {
		if _, ok := f.InspectOne(name); ok {
			t.Errorf("InspectOne(%q) matched: only the exact registered name does", name)
		}
	}
	var none *Factory
	if _, ok := none.InspectOne("Broken"); ok {
		t.Error("nil factory inspected a controller")
	}

	// Inspect reports what InspectOne does, for every name.
	all := NewFactory().
		Register("Pages", func() Controller { return &inspectOneController{} }).
		Register("Admin/Pages", func() Controller { return &inspectOneController{} }).
		Inspect()
	if len(all) != 2 || all[0].Name != "Admin/Pages" || all[0].Prefix != "Admin" || all[1].Name != "Pages" {
		t.Fatalf("Inspect = %+v", all)
	}
}
