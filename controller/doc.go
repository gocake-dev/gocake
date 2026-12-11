// Package controller is the port of CakePHP's Controller package: the base
// controller that application controllers embed, and the Factory that
// finds the controller for a request and calls its action.
//
// A controller is a struct that embeds [BaseController]. Its actions are
// its exported methods that take a context.Context, then the passed
// arguments of the URL, and return an error:
//
//	type ArticlesController struct{ controller.BaseController }
//
//	func (c *ArticlesController) View(ctx context.Context, id int) error { ... }
//
// The URL action "view" reaches the method View. Methods of BaseController
// are never actions.
package controller
