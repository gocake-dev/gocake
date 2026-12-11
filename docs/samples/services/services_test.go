package services

import (
	"context"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
)

func TestServices(t *testing.T) {
	ctx := context.Background()
	config := core.NewConfigure()
	if err := config.WriteAll(map[string]any{"Mail.apiKey": "k-123", "Mail.sender": "shop@example.com"}); err != nil {
		t.Fatal(err)
	}
	c, err := NewContainer(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	n, err := core.Service[*Newsletter](ctx, c, "newsletter")
	if err != nil {
		t.Fatal(err)
	}
	if n.Mailer.APIKey != "k-123" || n.Mailer.Sender != "shop@example.com" {
		t.Errorf("mailer = %+v", n.Mailer)
	}
	other, err := core.Service[*Newsletter](ctx, c, "newsletter")
	if err != nil {
		t.Fatal(err)
	}
	if other == n || other.Mailer != n.Mailer {
		t.Error("each newsletter is new, the mailer is shared")
	}

	// Without the API key the mailer cannot be built.
	c, err = NewContainer(ctx, core.NewConfigure())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(ctx, "mailer"); !errors.Is(err, core.ErrContainer) {
		t.Errorf("err = %v", err)
	}
}

func TestPluginServicesAndEvents(t *testing.T) {
	ctx := context.Background()
	plugins := core.NewPluginCollection(core.NewConfigure())
	if err := plugins.Add(&AuditPlugin{BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "Audit"})}); err != nil {
		t.Fatal(err)
	}
	c := core.NewContainer(nil)
	em := event.NewManager()
	if err := StartPlugins(ctx, plugins, c, em); err != nil {
		t.Fatal(err)
	}
	if err := em.Dispatch(ctx, event.New("Order.placed", nil, map[string]any{"id": "ord-1"})); err != nil {
		t.Fatal(err)
	}
	l, err := core.Service[*AuditListener](ctx, c, "audit.listener")
	if err != nil || len(l.Recorded) != 1 || l.Recorded[0] != "ord-1" {
		t.Fatalf("recorded = %v, err = %v", l, err)
	}
}
