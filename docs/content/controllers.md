---
title: "Controllers & Components"
linkTitle: "Controllers"
group: "The Basics"
weight: 15
description: "Writing typed Go controllers with BaseController, registering them in controller.Factory, and attaching components."
---

The package `github.com/gocake-dev/gocake/controller` ports CakePHP 5's
`Cake\Controller` (`BaseController`, `Factory`, `ComponentRegistry`,
`FlashComponent`, `FormProtectionComponent`, `CheckHttpCacheComponent`,
`ErrorController`, and `Paginate`).

| CakePHP | gocake |
|---|---|
| `class ArticlesController extends AppController` | `type ArticlesController struct { controller.BaseController }` |
| `ControllerFactory` | `controller.NewFactory()` |
| `$this->set('greeting', ...)` | `c.Set("greeting", ...)` |
| `$this->Flash->success(...)` | `c.Flash().Success(...)` |
| `$this->paginate($query)` | `controller.Paginate(ctx, c, query, settings)` |
| `$this->loadComponent(...)` | `c.Components().Load(...)` |

## Defining a controller and wiring the factory

Embed `controller.BaseController` in a struct and export action methods taking
`context.Context` plus optional typed URL path arguments. Register constructors
with `controller.NewFactory()`:

```go
// GreeterController is a minimal BaseController action setting view variables and flash messages.
type GreeterController struct {
	controller.BaseController
}

// Hello greets the visitor by name and records a flash notification.
func (c *GreeterController) Hello(_ context.Context, name string) error {
	c.Flash().Success("Welcome, " + name + "!")
	c.Set("greeting", "Hello, "+name)
	return nil
}

// NewFactory wires GreeterController into a controller.Factory.
func NewFactory() *controller.Factory {
	f := controller.NewFactory()
	f.Register("Greeter", func() controller.Controller {
		return &GreeterController{}
	})
	return f
}
```

Use `controller.NewFormProtectionComponent`, `controller.NewCheckHttpCacheComponent`,
and `controller.NewErrorController` for form tampering protection, HTTP cache
validators, and custom error rendering.
