// Command tasks is the application of the quickstart: a to-do list with a
// form that is validated, flash messages and CSRF protection.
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
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/view"

	// The database drivers: SQLite, MySQL and PostgreSQL.
	_ "github.com/gocake-dev/gocake/database"
)

// Application is the tasks application: its routes, its controllers and
// the directory of its own static files.
type Application struct {
	routes      *routing.RouteCollection
	controllers *controller.Factory
	webroot     *os.Root
}

// New connects the home page to the task list, and every other
// /<controller>/<action>/<id> URL to that action (/tasks/add,
// /tasks/complete/3), then registers TasksController with the templates
// under templates/, written in the default look: Bootstrap's markup from
// the bootstrap template set.
func New() *Application {
	routes := routing.NewRouteCollection()
	builder := routing.NewRouteBuilder(routes, "/", nil)
	builder.SetRouteClass(routing.DashedRouteClass)
	builder.Connect("/", map[string]string{"controller": "Tasks", "action": "index"}, routing.RouteOptions{})
	builder.Fallbacks(nil)

	tasks := NewTasksTable()
	controllers := controller.NewFactory().
		SetTemplates(view.NewTemplates(os.DirFS("templates"), false).
			UseTemplateSet(view.TemplateSetBootstrap)).
		Register("Tasks", func() controller.Controller {
			return &TasksController{Tasks: tasks}
		})
	return &Application{routes: routes, controllers: controllers}
}

// Bootstrap opens webroot/ in the working directory, whose files (the
// theme stylesheet css/style.css) the server serves; sets the security
// salt, which signs the CSRF token, from SECURITY_SALT (without it, a
// random salt lasts until the process ends); and configures the default
// database connection from DATABASE_URL, or a SQLite file named
// tasks.sqlite in the working directory.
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
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		file, err := filepath.Abs("tasks.sqlite")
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
// webroot/, then routes each request, parses form bodies and refuses a
// POST without the CSRF token that the form helper puts in every form.
func (a *Application) Middleware(queue *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	return queue.Add(
		routing.NewAssetMiddleware(view.Assets(), routing.AssetOptions{CacheTime: view.AssetCacheTime}),
		routing.NewAssetMiddleware(a.webroot.FS(), routing.AssetOptions{}),
		routing.NewRoutingMiddleware(a.routes),
		cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{}),
		cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{HTTPOnly: true}),
	)
}

// Handle passes a routed request to its controller.
func (a *Application) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return a.controllers.Handle(req)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code, err := console.NewCommandRunner(New(), "tasks").Run(ctx, os.Args, nil)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
	}
	os.Exit(code)
}
