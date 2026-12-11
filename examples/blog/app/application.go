// Package app is the blog application: its configuration, its middleware
// and controllers, and the commands of its `cake` binary. It plays the part
// of CakePHP's src/Application.php.
package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakeerror"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/migrations"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/view"

	"github.com/gocake-dev/gocake/examples/blog/config"
	blogmigrations "github.com/gocake-dev/gocake/examples/blog/config/migrations"
	blogcontroller "github.com/gocake-dev/gocake/examples/blog/controller"
	"github.com/gocake-dev/gocake/examples/blog/model"

	// The database drivers register the "Database" connection class.
	_ "github.com/gocake-dev/gocake/database"
)

// Application is the blog.
type Application struct {
	routes      *routing.RouteCollection
	controllers *controller.Factory
	templates   *view.Templates
	debug       bool
	webroot     *os.Root
	users       *authentication.OrmResolver[model.User]
	// loginLimit counts the login attempts per account; Bootstrap makes
	// it with LOGIN_MAX_ATTEMPTS.
	loginLimit *cakehttp.RateLimitMiddleware
}

// DefaultLoginMaxAttempts is the number of failed logins allowed per
// email address in LoginAttemptWindow when LOGIN_MAX_ATTEMPTS is unset.
const DefaultLoginMaxAttempts = 5

// LoginAttemptWindow is the period over which failed logins are counted.
const LoginAttemptWindow = 15 * time.Minute

// New returns the blog application with its routes, controllers and
// templates. Templates can call {{(identity)...}}, the logged-in user.
// Templates are read from templates/ under the working
// directory; with DEBUG=true they are re-read on every request.
func New() *Application {
	routes := routing.NewRouteCollection()
	config.Routes(routing.NewRouteBuilder(routes, "/", nil))
	debug := os.Getenv("DEBUG") == "true"
	articles := model.NewArticlesTable(model.NewTagsTable())
	users := model.NewUsersTable()
	hasher := authentication.DefaultPasswordHasher{}
	a := &Application{
		routes: routes,
		debug:  debug,
		users:  authentication.NewOrmResolver(users.Table),
		templates: view.NewTemplates(os.DirFS("templates"), debug).
			UseTemplateSet(view.TemplateSetBootstrap).
			AddHelper("identity", func(v *view.View) any {
				return authentication.NewIdentityHelper(v, authentication.IdentityHelperConfig{})
			}),
	}
	a.controllers = controller.NewFactory().
		SetTemplates(a.templates).
		Register("Articles", func() controller.Controller {
			return &blogcontroller.ArticlesController{Articles: articles}
		}).
		Register("Users", func() controller.Controller {
			return &blogcontroller.UsersController{Users: users, Hasher: hasher, LoginAttempts: a.loginLimit}
		})
	return a
}

// AuthenticationService builds the authentication of one request: the
// user kept in the session, or the email and password posted to
// /users/login. Visitors of protected pages are sent to the login page
// with the page they wanted in ?redirect=.
func (a *Application) AuthenticationService(_ *cakehttp.ServerRequest) *authentication.Service {
	identifier := authentication.NewPasswordIdentifier(authentication.PasswordIdentifierConfig{
		UsernameFields: []string{"email"},
		Resolver:       a.users,
	})
	return authentication.NewService(authentication.ServiceConfig{
		UnauthenticatedRedirect: "/users/login",
		QueryParam:              "redirect",
	}).
		AddAuthenticator(authentication.NewSessionAuthenticator(identifier, authentication.SessionAuthenticatorConfig{})).
		AddAuthenticator(authentication.NewFormAuthenticator(identifier, authentication.FormAuthenticatorConfig{
			LoginURL:      []string{"/users/login"},
			UsernameField: "email",
		}))
}

// Bootstrap opens webroot/ under the working directory, whose files the
// server serves; sets the security salt from SECURITY_SALT and the public
// base URL from APP_BASE_URL; and configures the default database
// connection from DATABASE_URL. Without DATABASE_URL, the blog uses
// tmp/blog.sqlite under the working directory. Without SECURITY_SALT, a
// random salt is made for the process, so tokens do not survive a
// restart. Without APP_BASE_URL, redirects carry paths only.
// LOGIN_MAX_ATTEMPTS is the number of failed logins allowed per email
// address (DefaultLoginMaxAttempts when unset).
func (a *Application) Bootstrap(_ context.Context) error {
	maxAttempts := DefaultLoginMaxAttempts
	if v := os.Getenv("LOGIN_MAX_ATTEMPTS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return fmt.Errorf("LOGIN_MAX_ATTEMPTS: want a positive number, not %q", v)
		}
		maxAttempts = n
	}
	loginLimit, err := newLoginLimit(maxAttempts, a.users) //nolint:contextcheck // its lookups run per request on req.Context(), not on the startup ctx
	if err != nil {
		return fmt.Errorf("login limit: %w", err)
	}
	a.loginLimit = loginLimit
	webroot, err := os.OpenRoot("webroot")
	if err != nil {
		return fmt.Errorf("webroot: %w", err)
	}
	a.webroot = webroot
	salt := os.Getenv("SECURITY_SALT")
	if salt == "" {
		if salt, err = utility.RandomString(64); err != nil {
			return err
		}
	}
	utility.SetSalt(salt)
	if err := routing.SetFullBaseURL(os.Getenv("APP_BASE_URL")); err != nil {
		return fmt.Errorf("APP_BASE_URL: %w", err)
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dir, err := filepath.Abs("tmp")
		if err != nil {
			return err
		}
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return err
		}
		dsn = "sqlite:///" + filepath.Join(dir, "blog.sqlite")
	}
	config, err := datasource.ParseDSN(dsn)
	if err != nil {
		return fmt.Errorf("DATABASE_URL: %w", err)
	}
	return datasource.SetConfig("default", config)
}

// Console adds the blog's commands.
func (a *Application) Console(commands *console.CommandCollection) *console.CommandCollection {
	return commands.
		Add("version", &command.VersionCommand{}).
		Add("migrations migrate", migrations.NewMigrateCommand(blogmigrations.Source())).
		Add("migrations rollback", migrations.NewRollbackCommand(blogmigrations.Source())).
		Add("migrations status", migrations.NewStatusCommand(blogmigrations.Source())).
		Add("server", command.NewServerCommand(a)).
		Add("routes", command.NewRoutesCommand(a.routes))
}

// newLoginLimit limits the logins tried on one account to maxAttempts per
// LoginAttemptWindow; past that the login is refused with 429 and
// Retry-After, even with the right password. Attempts are counted per
// account the users lookup resolves the address to (loginLimitKey). A
// successful login resets the count (UsersController.Login), so only
// failures add up.
//
// Every request to the login action that carries credentials is counted,
// whatever its method: the form authenticator checks the email and
// password it finds in the body of any request to /users/login, so a
// limiter that counted only POSTs let a PUT, a PATCH or a POST
// overridden by _method try passwords without limit (REV-83). Requests
// without both fields are not counted, as the authenticator does not
// check them.
func newLoginLimit(maxAttempts int, users authentication.Resolver) (*cakehttp.RateLimitMiddleware, error) {
	return cakehttp.NewRateLimitMiddleware(cakehttp.RateLimitConfig{
		Limit:     maxAttempts,
		Window:    LoginAttemptWindow,
		NoHeaders: true,
		SkipCheck: func(req *cakehttp.ServerRequest) bool {
			params, ok := routing.RequestParams(req)
			return !ok || params.Controller != "Users" || params.Action != "login" || !postsCredentials(req)
		},
		IdentifierFunc: func(req *cakehttp.ServerRequest) string {
			return loginLimitKey(req, users)
		},
	})
}

// loginLimitKey is the counter a login attempt is charged to: the
// primary key of the user the posted address finds, looked up exactly as
// the password identifier looks it up, else the address without case or
// surrounding spaces. Keying on the text sent would give each spelling
// that reaches the same row its own counter: on MySQL, whose collations
// ignore case, accents and trailing spaces, "René@example.com" and
// "rene@example.com " find the same user, and an attacker could spend a
// fresh limit on each variant (REV-83b). An address that finds no user
// cannot log in, so its key only needs to be stable.
//
// When the lookup fails, the attempt is charged to the address key: the
// authenticator's own lookup then fails too, so no password is checked
// on that request and the limit is not weakened.
func loginLimitKey(req *cakehttp.ServerRequest, users authentication.Resolver) string {
	email := req.DataString("email")
	found, err := users.Find(req.Context(), map[string]any{"email": email}, authentication.ResolverOr)
	if user, ok := found.(*model.User); err == nil && ok && user != nil {
		return "login:user:" + strconv.Itoa(user.ID)
	}
	return "login:email:" + strings.ToLower(strings.TrimSpace(email))
}

// postsCredentials reports whether the body of req has the email and
// password the form authenticator checks: both non-empty strings.
func postsCredentials(req *cakehttp.ServerRequest) bool {
	body := req.ParsedBody()
	for _, field := range []string{"email", "password"} {
		if v, ok := body[field].(string); !ok || v == "" {
			return false
		}
	}
	return true
}

// Middleware sets up the blog's middleware queue: security headers with a
// same-origin Content-Security-Policy, error pages rendered from the
// templates (with DEBUG=true, with the details), the framework's assets (Bootstrap),
// the files in webroot/, routing, JSON request bodies, CSRF protection, the login attempt
// limit, authentication, then the controllers.
func (a *Application) Middleware(queue *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	return queue.Add(
		cakehttp.NewSecurityHeadersMiddleware().
			NoSniff().
			SetXFrameOptions(cakehttp.FrameSameOrigin, "").
			SetReferrerPolicy(cakehttp.ReferrerStrictOriginWhenCrossOrigin).
			SetContentSecurityPolicy(cakehttp.ContentSecurityPolicySelf),
		cakeerror.NewMiddleware(cakeerror.Config{Templates: a.templates, Debug: a.debug}),
		routing.NewAssetMiddleware(view.Assets(), routing.AssetOptions{CacheTime: view.AssetCacheTime}),
		routing.NewAssetMiddleware(a.webroot.FS(), routing.AssetOptions{}),
		routing.NewRoutingMiddleware(a.routes),
		cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{}),
		cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{HTTPOnly: true}),
		a.loginLimit,
		authentication.NewMiddleware(a.AuthenticationService),
	)
}

// Handle passes a routed request to its controller.
func (a *Application) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return a.controllers.Handle(req)
}
