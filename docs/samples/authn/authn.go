// Package authn holds tested samples for the authentication package documentation.
package authn

import (
	"context"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/orm"
)

// User is an ORM-backed user entity with a password hash and bearer API token.
type User struct {
	orm.Entity
	ID           int    `json:"id" orm:"id"`
	Email        string `json:"email" orm:"email"`
	PasswordHash string `json:"-" orm:"password_hash"`
	APIToken     string `json:"-" orm:"api_token"`
}

// NewAppAuthProvider splits /api/ bearer authentication from browser session +
// login-form authentication with fresh per-request services.
func NewAppAuthProvider(users *orm.Table[User]) authentication.ServiceProvider {
	return authentication.NewPrefixRouterProvider(map[string]authentication.ServiceProvider{
		"/api/": authentication.NewBearerProvider(users, authentication.BearerAuthConfig{
			TokenField: "api_token",
		}),
		"/": authentication.NewWebProvider(users, authentication.WebAuthConfig{
			LoginURL:      "/login",
			UsernameField: "email",
			PasswordField: "password_hash",
			Redirect:      "/login",
		}),
	})
}

// NewTokenService constructs an AuthenticationService backed by a Token authenticator
// and a Callback identifier.
func NewTokenService(users map[string]map[string]any) *authentication.Service {
	id := authentication.NewCallbackIdentifier(func(_ context.Context, creds map[string]string) (any, error) {
		if user, ok := users[creds["token"]]; ok {
			return user, nil
		}
		return nil, nil
	})
	svc := authentication.NewService(authentication.ServiceConfig{})
	svc.AddAuthenticator(authentication.NewTokenAuthenticator(id, authentication.TokenAuthenticatorConfig{
		Header:      "Authorization",
		TokenPrefix: "Bearer",
	}))
	return svc
}
