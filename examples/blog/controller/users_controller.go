package controller

import (
	"context"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"

	"github.com/gocake-dev/gocake/examples/blog/model"
)

// UsersController registers users and logs them in and out.
type UsersController struct {
	controller.BaseController
	Users  *model.UsersTable
	Hasher authentication.PasswordHasher
	// LoginAttempts counts the logins posted per account; a successful
	// login forgets them. Nil counts nothing.
	LoginAttempts interface {
		Reset(req *cakehttp.ServerRequest) error
	}
}

// Add shows the registration form and, on POST, creates the user with a
// hashed password and sends them to the login page. Invalid data, or an
// email that is already registered, shows the form again with the
// errors.
func (c *UsersController) Add(ctx context.Context) error {
	user := &model.User{}
	req := c.Request()
	if req.IsMethod("post") {
		if err := c.Users.PatchEntity(ctx, user, req.ParsedBody()); err != nil {
			return err
		}
		if !user.HasErrors() {
			hash, err := c.Hasher.Hash(user.Password)
			if err != nil {
				return err
			}
			user.Password = hash
		}
		saved, err := c.Users.Save(ctx, user)
		if err != nil {
			return err
		}
		if saved {
			c.Flash().Success("The user has been saved.")
			return c.Redirect("/users/login")
		}
		c.Flash().Error("The user could not be saved. Please, try again.")
	}
	c.Set("user", user)
	return nil
}

// Login shows the login form. The authentication middleware has already
// checked a posted form: a valid login forgets the failed attempts on the
// account and goes to the page the visitor came from (?redirect=) or the
// articles; a failed one shows the form again with an error.
func (c *UsersController) Login(_ context.Context) error {
	auth, err := authentication.NewComponent(c, authentication.ComponentConfig{})
	if err != nil {
		return err
	}
	if result := auth.Result(); result != nil && result.IsValid() {
		// Only a login by the form forgets the attempts: a visitor
		// already logged in through the session who posts another
		// address must not wipe that address's count.
		_, byForm := auth.Service().AuthenticationProvider().(*authentication.FormAuthenticator)
		if c.LoginAttempts != nil && byForm {
			if err := c.LoginAttempts.Reset(c.Request()); err != nil {
				return err
			}
		}
		return c.Redirect(auth.LoginRedirect("/articles"))
	}
	if c.Request().IsMethod("post") {
		c.Flash().Error("Invalid email or password")
	}
	return nil
}

// Logout ends the session and sends the visitor to the login page. It
// answers POST only: the layout offers it as a form with the CSRF token,
// so a link or an image on another site cannot log anybody out.
func (c *UsersController) Logout(_ context.Context) error {
	if err := c.Request().AllowMethod("post"); err != nil {
		return err
	}
	auth, err := authentication.NewComponent(c, authentication.ComponentConfig{LogoutRedirect: "/users/login"})
	if err != nil {
		return err
	}
	redirect, err := auth.Logout()
	if err != nil {
		return err
	}
	c.Flash().Success("You have been logged out.")
	return c.Redirect(redirect)
}
