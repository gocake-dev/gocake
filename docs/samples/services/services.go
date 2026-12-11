// Package services is the sample of the services section of the
// configuration page: a service container with a provider and injected
// settings.
package services

import (
	"context"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
)

// Mailer sends the shop's mail through an API.
type Mailer struct {
	APIKey string `configure:"Mail.apiKey"`
	Sender string `configure:"Mail.sender"`
}

// Newsletter needs a Mailer, which the container hands it.
type Newsletter struct {
	Mailer *Mailer `service:"mailer"`
}

// MailProvider defines the mail services. The container calls Services
// the first time one of the ids in Provides is asked for.
type MailProvider struct{}

// Provides names the services MailProvider defines.
func (MailProvider) Provides() []string { return []string{"mailer", "newsletter"} }

// Services defines one shared Mailer, its settings read from the
// configuration, and a Newsletter built with it.
func (MailProvider) Services(_ context.Context, c *core.Container) error {
	c.AddShared("mailer", func(ctx context.Context, c *core.Container) (any, error) {
		return core.Autowire[Mailer](ctx, c)
	})
	c.Add("newsletter", func(ctx context.Context, c *core.Container) (any, error) {
		return core.Autowire[Newsletter](ctx, c)
	})
	return nil
}

// NewContainer makes the application's container.
func NewContainer(ctx context.Context, config *core.Configure) (*core.Container, error) {
	c := core.NewContainer(config)
	if err := c.AddServiceProvider(ctx, MailProvider{}); err != nil {
		return nil, err
	}
	return c, nil
}

// AuditListener records dispatched order events.
type AuditListener struct {
	Recorded []string
}

// ImplementedEvents attaches AuditListener to Order.placed.
func (a *AuditListener) ImplementedEvents() []event.Binding {
	return []event.Binding{
		event.Bind("Order.placed", event.Func(func(_ context.Context, e *event.Event) error {
			if id, ok := e.Data("id").(string); ok {
				a.Recorded = append(a.Recorded, id)
			}
			return nil
		})),
	}
}

// AuditPlugin registers its listener in the container and subscribes it
// through EventListeners during application start-up.
type AuditPlugin struct{ *core.BasePlugin }

// Services registers the shared audit listener.
func (*AuditPlugin) Services(_ context.Context, c *core.Container) error {
	c.AddShared("audit.listener", &AuditListener{})
	return nil
}

// EventListeners names the container service to subscribe on startup.
func (*AuditPlugin) EventListeners() []string { return []string{"audit.listener"} }

// StartPlugins runs plugin services, bootstrap, and event hooks together.
func StartPlugins(ctx context.Context, plugins *core.PluginCollection, c *core.Container, em *event.Manager) error {
	if err := plugins.Services(ctx, c); err != nil {
		return err
	}
	if err := plugins.Bootstrap(ctx); err != nil {
		return err
	}
	event.PluginEvents(plugins, em)
	return event.RegisterPluginEventListeners(ctx, plugins, em, c)
}
