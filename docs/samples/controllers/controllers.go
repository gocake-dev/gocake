// Package controllers holds tested samples for the controller package documentation.
package controllers

import (
	"context"
	"net/http"

	"github.com/gocake-dev/gocake/cakehttp"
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

// EchoPayload is a typed JSON request payload decoded with cakehttp.BindJSON.
type EchoPayload struct {
	Message string `json:"message"`
}

// Echo negotiates JSON via WantsJSON, decodes a typed JSON body with
// cakehttp.BindJSON, and responds with RespondJSON / RespondJSONError.
func (c *GreeterController) Echo(_ context.Context) error {
	if !c.WantsJSON() {
		c.Set("greeting", "Echo requires JSON")
		return nil
	}
	in, err := cakehttp.BindJSON[EchoPayload](c.Request(), cakehttp.WithDisallowUnknownFields())
	if err != nil {
		return err
	}
	if in.Message == "" {
		return c.RespondJSONError(http.StatusUnprocessableEntity, "message is required")
	}
	return c.RespondJSON(http.StatusOK, map[string]string{"echo": in.Message})
}
