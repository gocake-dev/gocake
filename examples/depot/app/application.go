// Package app is the depot application: its configuration, its middleware
// and controllers, and the commands of its `cake` binary. It plays the
// part of CakePHP's src/Application.php.
package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/gocake-dev/gocake/cakeerror"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/view"

	depotcommand "github.com/gocake-dev/gocake/examples/depot/command"
	"github.com/gocake-dev/gocake/examples/depot/config"
	depotmigrations "github.com/gocake-dev/gocake/examples/depot/config/migrations"
	depotcontroller "github.com/gocake-dev/gocake/examples/depot/controller"
	"github.com/gocake-dev/gocake/examples/depot/controller/admin"
	"github.com/gocake-dev/gocake/examples/depot/controller/api"
	"github.com/gocake-dev/gocake/examples/depot/model"

	// The database drivers register the "Database" connection class.
	_ "github.com/gocake-dev/gocake/database"
)

// Application is the depot.
type Application struct {
	routes      *routing.RouteCollection
	tables      *model.Tables
	controllers *controller.Factory
	templates   *view.Templates
	webroot     *os.Root
	debug       bool
}

// New returns the depot application with its routes, controllers and
// templates. Templates are read from templates/ under the working
// directory; with DEBUG=true they are re-read on every request. Forms
// are written with the bootstrap template set. The
// scaffolded controllers need none of their own: the scaffold ships its
// pages, and templates/ holds the layout, the flash elements and the
// overrides (Categories/scaffold.view.html replaces the scaffold's view
// page of a category).
func New() *Application {
	routes := routing.NewRouteCollection()
	config.Routes(routing.NewRouteBuilder(routes, "/", nil))
	tables := model.NewTables()
	debug := os.Getenv("DEBUG") == "true"
	templates := view.NewTemplates(os.DirFS("templates"), debug).
		UseTemplateSet(view.TemplateSetBootstrap)
	return &Application{
		routes:    routes,
		tables:    tables,
		templates: templates,
		debug:     debug,
		controllers: controller.NewFactory().
			SetTemplates(templates).
			Register("Categories", func() controller.Controller {
				return depotcontroller.NewCategoriesController(tables.Categories)
			}).
			Register("Products", func() controller.Controller {
				return depotcontroller.NewProductsController(tables.Products)
			}).
			Register("Admin/Suppliers", func() controller.Controller {
				return admin.NewSuppliersController(tables.Suppliers)
			}).
			Register("Api/Suppliers", func() controller.Controller {
				return &api.SuppliersController{Suppliers: tables.Suppliers}
			}).
			Register("Api/Products", func() controller.Controller {
				return &api.ProductsController{Products: tables.Products}
			}).
			Register("Api/Categories", func() controller.Controller {
				return &api.CategoriesController{Categories: tables.Categories}
			}).
			Register("Api/StockMovements", func() controller.Controller {
				return &api.StockMovementsController{Products: tables.Products, StockMovements: tables.StockMovements}
			}),
	}
}

// Bootstrap opens webroot/ under the working directory, whose files (the
// theme stylesheet css/style.css) the server serves; sets the security
// salt from SECURITY_SALT and the public base URL from APP_BASE_URL; and
// configures the default database connection
// from DATABASE_URL. Without DATABASE_URL, the depot uses
// tmp/depot.sqlite under the working directory. Without SECURITY_SALT, a
// random salt is made for the process, so tokens do not survive a
// restart. Without APP_BASE_URL, redirects carry paths only.
func (a *Application) Bootstrap(_ context.Context) error {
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
		dsn = "sqlite:///" + filepath.Join(dir, "depot.sqlite")
	}
	config, err := datasource.ParseDSN(dsn)
	if err != nil {
		return fmt.Errorf("DATABASE_URL: %w", err)
	}
	return datasource.SetConfig("default", config)
}

// Console adds the depot's commands.
func (a *Application) Console(commands *console.CommandCollection) *console.CommandCollection {
	return command.AddDefaultCommands(commands, a, a.routes, depotmigrations.Source()).
		Add("stock receive", depotcommand.NewStockReceiveCommand(a.tables)).
		Add("stock report", depotcommand.NewStockReportCommand(a.tables))
}

// Middleware sets up the depot's middleware queue: security headers,
// error pages rendered from the templates (the framework's own, in the
// default look; a client asking for JSON gets the server's JSON error),
// the framework's assets (Bootstrap), the files in webroot/, routing, then JSON request bodies. The API under /api keeps no state:
// nothing in its routes' way starts a session or sets a cookie; the HTML
// pages' routes add CSRF protection (config.Routes), and their flash
// messages start a session.
func (a *Application) Middleware(queue *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	return queue.Add(
		cakehttp.NewSecurityHeadersMiddleware().
			NoSniff().
			SetXFrameOptions(cakehttp.FrameSameOrigin, "").
			SetReferrerPolicy(cakehttp.ReferrerStrictOriginWhenCrossOrigin),
		cakeerror.NewMiddleware(cakeerror.Config{Templates: a.templates, Debug: a.debug}),
		routing.NewAssetMiddleware(view.Assets(), routing.AssetOptions{CacheTime: view.AssetCacheTime}),
		routing.NewAssetMiddleware(a.webroot.FS(), routing.AssetOptions{}),
		routing.NewRoutingMiddleware(a.routes),
		cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{}),
	)
}

// ControllerFactory returns the application's controller factory, for
// `cake inspect` and other tools that list the registered controllers
// (controller.FactoryProvider).
func (a *Application) ControllerFactory() *controller.Factory {
	return a.controllers
}

// Handle passes a routed request to its controller.
func (a *Application) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return a.controllers.Handle(req)
}
