// Package authn holds tested samples for the authentication package documentation.
package authn

import (
	"context"
	"time"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/jobs"
	"github.com/gocake-dev/gocake/mailer"
	"github.com/gocake-dev/gocake/migrations"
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

// OAuth2Migrations registers the gocake_user_identities migration so
// SQLAccountLinker can store linked OAuth2 and OIDC accounts.
func OAuth2Migrations() *migrations.Source {
	return migrations.NewSource().Add(20260101000001, &authentication.CreateUserIdentities{})
}

// NewOAuth2ServiceProvider configures session persistence alongside OAuth2 + PKCE
// login using Google and GitHub providers and SQLAccountLinker.
func NewOAuth2ServiceProvider(users *orm.Table[User], clientID, clientSecret string) (authentication.ServiceProvider, *authentication.OAuth2Client, error) {
	linker, err := authentication.NewSQLAccountLinker(authentication.SQLAccountLinkerConfig[User]{
		UsersTable:              users,
		AutoLinkByVerifiedEmail: false,
		CreateUser: func(_ context.Context, profile *authentication.OAuth2Profile) (*User, error) {
			return &User{Email: profile.Email}, nil
		},
	})
	if err != nil {
		return nil, nil, err
	}
	client, err := authentication.NewOAuth2Client(authentication.OAuth2ClientConfig{
		Linker: linker,
		Providers: []authentication.OAuth2Provider{
			authentication.GoogleOAuth2Provider(clientID, clientSecret, "/auth/google/callback"),
			authentication.GitHubOAuth2Provider(clientID, clientSecret, "/auth/github/callback"),
		},
	})
	if err != nil {
		return nil, nil, err
	}
	provider := func(_ *cakehttp.ServerRequest) *authentication.Service {
		sessionID := authentication.NewTokenIdentifier(authentication.TokenIdentifierConfig{
			TokenField: "id",
			DataField:  "key",
			Resolver:   authentication.NewOrmResolver(users),
		})
		svc := authentication.NewService(authentication.ServiceConfig{})
		svc.AddAuthenticator(authentication.NewPrimaryKeySessionAuthenticator(sessionID, authentication.PrimaryKeySessionAuthenticatorConfig{}))
		svc.AddAuthenticator(authentication.NewOAuth2Authenticator(client, authentication.OAuth2AuthenticatorConfig{
			CallbackURL: []string{"/auth/google/callback", "/auth/github/callback"},
		}))
		return svc
	}
	return provider, client, nil
}

// AccountUser is an ORM-backed user entity supporting email verification and password reset.
type AccountUser struct {
	orm.Entity
	ID              int        `json:"id" orm:"id"`
	Email           string     `json:"email" orm:"email"`
	PasswordHash    string     `json:"-" orm:"password_hash"`
	EmailVerifiedAt *time.Time `json:"email_verified_at" orm:"email_verified_at"`
}

// SetupAccountFlows configures the hashed token store, cleanup job, and turnkey
// email verification and password reset FlowService backed by jobs and mailer.
func SetupAccountFlows(
	ctx context.Context,
	conn *database.Connection,
	users *orm.Table[AccountUser],
	transport mailer.Transport,
	reg *jobs.Registry,
	invalidate func(context.Context, string) error,
) (*authentication.TokenStore, *authentication.FlowService, error) {
	if err := authentication.EnsureTokenSchema(ctx, conn); err != nil {
		return nil, nil, err
	}
	store := authentication.NewTokenStore(conn)
	authentication.RegisterTokenCleanupJob(reg, store)

	flows := authentication.NewFlowService(authentication.FlowConfig{
		Tokens:             store,
		Users:              authentication.NewORMFlowUserAdapter(users, authentication.ORMFlowUserConfig{}),
		Transport:          transport,
		FromEmail:          "noreply@example.com",
		Queue:              jobs.NewQueue(conn),
		SessionInvalidator: authentication.SessionInvalidatorFunc(invalidate),
	})
	flows.RegisterEmailJob(reg)
	return store, flows, nil
}

// NewHeadlessJWTFlow configures HS256 access tokens, rotating hashed refresh
// tokens, instant token_version logout, and optional per-user API keys.
func NewHeadlessJWTFlow(users *orm.Table[User], secret []byte) *authentication.JWTFlow[User] {
	return authentication.NewJWTFlow(users, authentication.JWTFlowConfig{
		Secret:        secret,
		EnableAPIKeys: true,
	})
}

// NewMultiTokenBearerProvider authenticates multiple revocable hashed API tokens
// per user against TokenStore (gocake_auth_tokens) with Authorization: Bearer <token>.
func NewMultiTokenBearerProvider(users *orm.Table[User]) authentication.ServiceProvider {
	return authentication.NewBearerProvider(users, authentication.BearerAuthConfig{
		UseTokenStore: true,
		Finder:        "active",
	})
}
