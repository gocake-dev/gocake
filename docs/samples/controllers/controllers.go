// Package controllers holds tested samples for the controller package documentation.
package controllers

import (
	"context"

	"github.com/gocake-dev/gocake/controller"
)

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
