// Command hello is the application of the installation guide: one table,
// one migration, one controller, one route, one template and a theme
// stylesheet.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/migrations"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/view"

	// The database drivers: SQLite, MySQL and PostgreSQL.
	_ "github.com/gocake-dev/gocake/database"
)

// Application is the hello application: its routes, its controllers and
// the directory of its own static files.
type Application struct {
	routes      *routing.RouteCollection
	controllers *controller.Factory
	webroot     *os.Root
}

// New connects the home page to NotesController.Index and registers the
// controller with the templates under templates/, in the default look:
// Bootstrap's markup from the bootstrap template set.
func New() *Application {
	routes := routing.NewRouteCollection()
	builder := routing.NewRouteBuilder(routes, "/", nil)
	builder.Connect("/", map[string]string{"controller": "Notes", "action": "index"}, routing.RouteOptions{})

	notes := NewNotesTable()
	controllers := controller.NewFactory().
		SetTemplates(view.NewTemplates(os.DirFS("templates"), false).
			UseTemplateSet(view.TemplateSetBootstrap)).
		Register("Notes", func() controller.Controller {
			return &NotesController{Notes: notes}
		})
	return &Application{routes: routes, controllers: controllers}
}

// Bootstrap opens webroot/ in the working directory, whose files the
// server serves, and configures the default database connection from
// DATABASE_URL, or a SQLite file named hello.sqlite in the working
// directory.
func (a *Application) Bootstrap(_ context.Context) error {
	webroot, err := os.OpenRoot("webroot")
	if err != nil {
		return fmt.Errorf("webroot: %w", err)
	}
	a.webroot = webroot
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		file, err := filepath.Abs("hello.sqlite")
		if err != nil {
			return err
		}
		dsn = "sqlite:///" + file
	}
	config, err := datasource.ParseDSN(dsn)
	if err != nil {
		return fmt.Errorf("DATABASE_URL: %w", err)
	}
	return datasource.SetConfig("default", config)
}

// Console lists the commands of the binary.
func (a *Application) Console(commands *console.CommandCollection) *console.CommandCollection {
	return commands.
		Add("migrations migrate", migrations.NewMigrateCommand(Migrations())).
		Add("migrations status", migrations.NewStatusCommand(Migrations())).
		Add("migrations rollback", migrations.NewRollbackCommand(Migrations())).
		Add("routes", command.NewRoutesCommand(a.routes)).
		Add("server", command.NewServerCommand(a))
}

// Middleware serves the framework's assets (Bootstrap) and the files in
// webroot/, and routes every other request before it reaches Handle.
func (a *Application) Middleware(queue *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	return queue.Add(
		routing.NewAssetMiddleware(view.Assets(), routing.AssetOptions{CacheTime: view.AssetCacheTime}),
		routing.NewAssetMiddleware(a.webroot.FS(), routing.AssetOptions{}),
		routing.NewRoutingMiddleware(a.routes),
	)
}

// Handle passes a routed request to its controller.
func (a *Application) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return a.controllers.Handle(req)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code, err := console.NewCommandRunner(New(), "hello").Run(ctx, os.Args, nil)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
	}
	os.Exit(code)
}
