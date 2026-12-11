package console

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/utility"
)

// Application is what a CommandRunner runs commands for: it adds its
// commands to the collection the runner starts with (which holds "help").
// It ports CakePHP's ConsoleApplicationInterface::console.
type Application interface {
	Console(commands *CommandCollection) *CommandCollection
}

// Bootstrapper is an Application with start-up work the runner does before
// it builds the command collection (CakePHP's bootstrap hook). An error ends
// the run.
type Bootstrapper interface {
	Bootstrap(ctx context.Context) error
}

// HelpHeaderProvider is an Application that chooses the header line of the
// help listing (CakePHP's ConsoleHelpHeaderProviderInterface).
type HelpHeaderProvider interface {
	ConsoleHelpHeader() string
}

// EventsApplication is an Application that attaches event listeners early
// during bootstrap (CakePHP's EventAwareApplicationInterface::events).
type EventsApplication interface {
	Events(em *event.Manager) *event.Manager
}

// RouteCollectionProvider is an optional interface on a RoutingApplication
// supplying the RouteCollection that CommandRunner loads routes into.
type RouteCollectionProvider interface {
	RouteCollection() *routing.RouteCollection
}

// defaultAliases are a runner's aliases until SetAliases replaces them.
func defaultAliases() map[string]string {
	return map[string]string{
		"--version": "version",
		"--help":    "help",
		"-h":        "help",
		"-v":        "help",
		"--verbose": "help",
	}
}

// CommandRunner runs the command named on a command line: `cake migrations
// migrate --dry-run` runs the application's "migrations migrate" command
// with the arguments that follow. It ports CakePHP's CommandRunner.
type CommandRunner struct {
	app     Application
	root    string
	aliases map[string]string
	routes  *routing.RouteCollection
}

// NewCommandRunner returns a runner for app whose executable is called root
// ("cake" when empty), the first word of the command lines it runs.
func NewCommandRunner(app Application, root string) *CommandRunner {
	if root == "" {
		root = "cake"
	}
	return &CommandRunner{app: app, root: root, aliases: defaultAliases()}
}

// SetAliases replaces the map of aliases: names, such as "--version", that
// stand for a command name. By default --version is "version" and --help,
// -h, -v and --verbose are "help".
func (r *CommandRunner) SetAliases(aliases map[string]string) *CommandRunner {
	r.aliases = aliases
	return r
}

// EventManager returns the application's event manager when the application
// implements event.DispatcherApplication, or the global event.Instance()
// otherwise (CakePHP's CommandRunner::getEventManager).
func (r *CommandRunner) EventManager() *event.Manager {
	if ea, ok := r.app.(event.DispatcherApplication); ok {
		return ea.EventManager()
	}
	return event.Instance()
}

// SetEventManager sets the event manager on the application if it supports
// SetEventManager, returning r for chaining.
func (r *CommandRunner) SetEventManager(em *event.Manager) *CommandRunner {
	if setter, ok := r.app.(interface{ SetEventManager(*event.Manager) }); ok {
		setter.SetEventManager(em)
	}
	return r
}

// Routes returns the RouteCollection populated when Run loaded the
// application's routes, or nil if the application is not a
// routing.RoutingApplication.
func (r *CommandRunner) Routes() *routing.RouteCollection {
	return r.routes
}

// Run runs the command line argv, the executable first (os.Args), on io
// (the standard streams when nil) and returns the exit code, from 0 to 255.
//
// It bootstraps the application (then, for a core.PluginApplication, its
// plugins), builds the collection from "help", the application's commands
// and its plugins' (PluginConsole), and finds the command: the longest name of up to
// three words that the collection holds, with the aliases and CakePHP's
// inflections ("MyPlugin.tool" finds "my_plugin.tool"). No command, or an
// alias for help, shows the list of commands; a name that only starts
// commands ("cache" for "cache clear") shows the list of those. An unknown
// command, or a word after a command without arguments that is not one of
// its subcommands, prints an error and gives CodeError.
//
// An empty argv (not even the executable) is an error wrapping
// ErrConsole, as CakePHP throws. The error returned otherwise is one the
// command failed with, other than a
// *StopError (whose code is the exit code), for the caller to report.
func (r *CommandRunner) Run(ctx context.Context, argv []string, io *ConsoleIo) (int, error) {
	if len(argv) == 0 {
		return CodeError, fmt.Errorf("%w: cannot run any commands, no arguments received", ErrConsole)
	}
	if b, ok := r.app.(Bootstrapper); ok {
		if err := b.Bootstrap(ctx); err != nil {
			return CodeError, err
		}
	}
	if ea, ok := r.app.(EventsApplication); ok {
		if next := ea.Events(r.EventManager()); next != nil {
			r.SetEventManager(next)
		}
	}
	pa, plugged := r.app.(core.PluginApplication)
	if plugged {
		if ca, ok := r.app.(core.ContainerApplication); ok {
			if err := pa.Plugins().Services(ctx, ca.Container()); err != nil {
				return CodeError, err
			}
		}
		if err := pa.Plugins().Bootstrap(ctx); err != nil {
			return CodeError, err
		}
		em := r.EventManager()
		event.PluginEvents(pa.Plugins(), em)
		if ca, ok := r.app.(core.ContainerApplication); ok {
			if err := event.RegisterPluginEventListeners(ctx, pa.Plugins(), em, ca.Container()); err != nil {
				return CodeError, err
			}
		}
	}
	commands := r.app.Console(NewCommandCollection().Add("help", &HelpCommand{}))
	if plugged {
		commands = PluginConsole(pa.Plugins(), commands)
	}
	if err := r.EventManager().Dispatch(ctx, event.New("Console.buildCommands", r, map[string]any{
		"commands": commands,
	})); err != nil {
		return CodeError, err
	}
	r.loadRoutes()
	if io == nil {
		io = NewConsoleIo(nil, nil, nil)
	}

	name, rest := r.longestCommandName(commands, argv[1:])
	// -v/--verbose as the command keeps its meaning for help.
	if name == "-v" || name == "--verbose" {
		rest = append([]string{name}, rest...)
		name = "help"
	}
	// A prefix of commands ("cache") shows the help for those commands.
	if name != "" && name != "0" && !commands.Has(name) && hasCommandsWithPrefix(commands, name) {
		rest = []string{name}
		name = "help"
	}

	name, missing := r.resolveName(commands, name)
	if missing != nil {
		io.Error(missing.FullMessage())
		return CodeError, nil
	}
	cmd, err := r.command(commands, name)
	if err != nil {
		return CodeError, err
	}

	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") &&
		hasCommandsWithPrefix(commands, name) && len(CommandOptionParser(cmd).Arguments()) == 0 {
		if !commands.Has(name + " " + rest[0]) {
			io.Error(r.unknownSubcommandMessage(commands, name, rest[0]))
			return CodeError, nil
		}
	}

	em := r.EventManager()
	if sub, ok := cmd.(event.Subscriber); ok {
		em.Subscribe(sub)
	}
	if setter, ok := cmd.(interface{ SetEventManager(*event.Manager) }); ok {
		setter.SetEventManager(em)
	}

	code, err := RunCommand(ctx, cmd, rest, io)
	if stop, ok := errors.AsType[*StopError](err); ok {
		code, err = stop.Code, nil
	}
	if code < 0 || code > 255 {
		code = CodeError
	}
	if code == CodeSuccess && err == nil && io.OutputError() != nil {
		code = CodeError
	}
	return code, err
}

// loadRoutes populates r.routes when r.app implements routing.RoutingApplication.
func (r *CommandRunner) loadRoutes() {
	ra, ok := r.app.(routing.RoutingApplication)
	if !ok {
		return
	}
	var routes *routing.RouteCollection
	if provider, ok := r.app.(RouteCollectionProvider); ok {
		routes = provider.RouteCollection()
	}
	r.routes = routing.LoadRoutes(routes, ra)
}

// command returns the command called name, named "<root> <name>" and given
// the collection when it wants it.
func (r *CommandRunner) command(commands *CommandCollection, name string) (Command, error) {
	cmd, err := commands.Get(name)
	if err != nil {
		return nil, err
	}
	if help, ok := cmd.(*HelpCommand); ok {
		if p, ok := r.app.(HelpHeaderProvider); ok {
			help.SetHeaderLine(p.ConsoleHelpHeader())
		}
	}
	cmd.SetName(r.root + " " + name)
	if aware, ok := cmd.(CommandCollectionAware); ok {
		aware.SetCommandCollection(commands)
	}
	return cmd, nil
}

// longestCommandName returns the longest name of three or two words of argv
// that the collection holds, possibly after inflecting a plugin name, and
// the words after it; else the first word and the rest.
func (r *CommandRunner) longestCommandName(commands *CommandCollection, argv []string) (string, []string) {
	for i := 3; i > 1; i-- {
		n := min(i, len(argv))
		name := strings.Join(argv[:n], " ")
		if commands.Has(name) {
			return name, argv[n:]
		}
		if name != "" && name[0] == asciiUpper(name[:1])[0] && strings.Contains(name, ".") {
			if under := utility.Underscore(name); commands.Has(under) {
				return under, argv[n:]
			}
		}
	}
	if len(argv) == 0 {
		return "", nil
	}
	return argv[0], argv[1:]
}

// resolveName applies the aliases and the underscore inflection to name ("" is
// help) and returns a name the collection holds, or the error that suggests
// the known names.
func (r *CommandRunner) resolveName(commands *CommandCollection, name string) (string, *MissingOptionError) {
	if name == "" || name == "0" {
		name = "help"
	}
	if alias, ok := r.aliases[name]; ok {
		name = alias
	}
	if !commands.Has(name) {
		name = utility.Underscore(name)
	}
	if !commands.Has(name) {
		return "", &MissingOptionError{
			Message: fmt.Sprintf("Unknown command `%s %s`. Run `%s --help` to get the list of commands.",
				r.root, name, r.root),
			Requested:   name,
			Suggestions: commands.Keys(),
		}
	}
	return name, nil
}

// hasCommandsWithPrefix reports whether a command's name starts with prefix
// and a space.
func hasCommandsWithPrefix(commands *CommandCollection, prefix string) bool {
	for _, name := range commands.Keys() {
		if strings.HasPrefix(name, prefix+" ") {
			return true
		}
	}
	return false
}

// unknownSubcommandMessage is the error for `cake <name> <token>` when token
// is not a subcommand of name.
func (r *CommandRunner) unknownSubcommandMessage(commands *CommandCollection, name, token string) string {
	var available []string
	for _, key := range commands.Keys() {
		if strings.HasPrefix(key, name+" ") {
			available = append(available, key)
		}
	}
	slices.Sort(available)
	msg := fmt.Sprintf("Unknown command `%s %s %s`.", r.root, name, token)
	if len(available) > 0 {
		msg += "\nAvailable subcommands: `" + strings.Join(available, "`, `") + "`."
	}
	return msg + fmt.Sprintf("\nRun `%s %s --help` to see usage.", r.root, name)
}
