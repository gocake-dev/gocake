package command

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/utility"
)

// The defaults of `cake server`, as in CakePHP.
const (
	DefaultServerHost = "localhost"
	DefaultServerPort = 8765
)

// ServerCommand serves the application over HTTP (`cake server -H host -p
// port`) until the command's context is cancelled (SIGINT or SIGTERM in
// the application's main), then shuts down cleanly. CakePHP's
// ServerCommand starts PHP's built-in server; gocake's runs net/http in
// the process, with the limits of cakehttp.ServerConfigFromEnv.
type ServerCommand struct {
	console.BaseCommand
	app cakehttp.Application
	// LookupEnv reads the server limits; os.LookupEnv when nil.
	LookupEnv func(string) (string, bool)
	// Logger receives server errors; a text logger on standard error when
	// nil.
	Logger *slog.Logger
}

// BackgroundRunner is implemented by an application that runs services
// beside its HTTP server: a jobs worker and cron scheduler
// (jobs.RunEmbedded), a mail queue, a cache warmer. `cake server` (and so
// `cake dev`) calls RunBackground once, in its own goroutine, before the
// server starts to listen. Its context is cancelled when the server
// stops, and the command waits for RunBackground to return before it
// exits, so in-flight work drains. RunBackground returning an error while
// the server runs stops the server and fails the command.
type BackgroundRunner interface {
	RunBackground(ctx context.Context) error
}

// NewServerCommand returns the command for app.
func NewServerCommand(app cakehttp.Application) *ServerCommand {
	return &ServerCommand{app: app}
}

// Description describes the command in the help listing.
func (c *ServerCommand) Description() string { return "Start the application's HTTP server." }

// BuildOptionParser defines --host and --port.
func (c *ServerCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description()).AddOptions(
		console.OptionConfig{Name: "host", Short: "H", Help: "ServerHost", Default: DefaultServerHost},
		console.OptionConfig{Name: "port", Short: "p", Help: "ListenPort", Default: strconv.Itoa(DefaultServerPort)},
	)
}

// Execute serves until ctx is cancelled.
func (c *ServerCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	host, err := args.Option("host")
	if err != nil {
		return console.CodeError, err
	}
	portArg, err := args.Option("port")
	if err != nil {
		return console.CodeError, err
	}
	port, err := strconv.Atoi(portArg)
	if err != nil || port < 0 || port > 65535 {
		io.Error(fmt.Sprintf("Invalid port `%s`: it must be a number from 0 to 65535.", portArg))
		return console.CodeError, nil
	}
	lookup := c.LookupEnv
	if lookup == nil {
		lookup = os.LookupEnv
	}
	config, err := cakehttp.ServerConfigFromEnv(lookup)
	if err != nil {
		io.Error(err.Error())
		return console.CodeError, nil
	}
	logger := c.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(os.Stderr, nil))
	}
	if _, saltErr := utility.Salt(); saltErr != nil {
		io.Warning("Security salt is not set; set SECURITY_SALT or call utility.LoadOrCreateDevSalt(\"tmp/security-salt\") in Bootstrap. When running multiple apps on localhost, give each a distinct CsrfConfig.CookieName.")
	}
	server := cakehttp.NewServer(c.app, config, logger) //nolint:contextcheck // NewServer dispatches startup Server.buildMiddleware before serving requests
	serveCtx, stop := context.WithCancel(ctx)
	defer stop()
	background := runBackground(serveCtx, stop, c.app)
	err = server.ListenAndServe(serveCtx, net.JoinHostPort(host, strconv.Itoa(port)), func(addr net.Addr) {
		io.Out(fmt.Sprintf("gocake server is running at http://%s/", addr))
		io.Out("You can exit with <info>`CTRL-C`</info>")
	})
	stop()
	if bgErr := <-background; bgErr != nil {
		io.Error(fmt.Sprintf("Background services: %s", bgErr))
		return console.CodeError, nil
	}
	if err != nil {
		io.Error(err.Error())
		return console.CodeError, nil
	}
	return console.CodeSuccess, nil
}

// runBackground starts app's RunBackground, when app is a
// BackgroundRunner, and returns the channel its result arrives on (a nil
// result at once for any other app). An error from RunBackground calls
// stop, which ends the server; the end of ctx alone is not an error.
func runBackground(ctx context.Context, stop context.CancelFunc, app cakehttp.Application) <-chan error {
	done := make(chan error, 1)
	runner, ok := app.(BackgroundRunner)
	if !ok {
		done <- nil
		return done
	}
	go func() {
		err := runner.RunBackground(ctx)
		if err != nil && ctx.Err() != nil && errors.Is(err, ctx.Err()) {
			err = nil
		}
		if err != nil {
			stop()
		}
		done <- err
	}()
	return done
}
