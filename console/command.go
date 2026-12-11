package console

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/gocake-dev/gocake/event"
)

// Command is a console command: what a CommandCollection holds and the
// command runner dispatches `cake <name>` to. It ports CakePHP's
// CommandInterface and BaseCommand::execute. A command normally embeds
// BaseCommand, which provides the name methods, and implements Execute:
//
//	type GreetCommand struct{ console.BaseCommand }
//
//	func (c *GreetCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
//		io.Out("Hello")
//		return console.CodeSuccess, nil
//	}
//
// Execute returns the exit code. A non-nil error ends the command as a
// failure; a *StopError (from Abort) carries its own exit code.
//
// The hooks of CakePHP's BaseCommand are optional interfaces a command may
// implement: Describer, ParserBuilder, Initializer, BeforeExecuter,
// AfterExecuter, and HiddenCommand.
type Command interface {
	// Name is the command's full name, root first ("cake routes").
	Name() string
	// SetName sets the full name; the runner calls it before running.
	SetName(name string)
	// Execute runs the command with its parsed arguments.
	Execute(ctx context.Context, args *Arguments, io *ConsoleIo) (int, error)
}

// Describer is a command with a description, shown in its help and in the
// list of commands (CakePHP's static getDescription).
type Describer interface {
	Description() string
}

// ParserBuilder is a command that defines arguments and options: it receives
// the default parser and returns the parser to use (CakePHP's
// buildOptionParser hook).
type ParserBuilder interface {
	BuildOptionParser(parser *OptionParser) *OptionParser
}

// Initializer is a command with set-up work that runs after the command line
// is parsed, when Args and IO are available, and before help is shown or the
// command executes (CakePHP's initialize hook). An error ends the run.
type Initializer interface {
	Initialize(ctx context.Context) error
}

// BeforeExecuter is called just before Execute (CakePHP's beforeExecute
// callback of the Command.beforeExecute event).
type BeforeExecuter interface {
	BeforeExecute(ctx context.Context, args *Arguments, io *ConsoleIo)
}

// AfterExecuter is called after Execute returns without an error, with its
// exit code (CakePHP's afterExecute callback of Command.afterExecute).
type AfterExecuter interface {
	AfterExecute(ctx context.Context, args *Arguments, io *ConsoleIo, code int)
}

// HiddenCommand is a command that the help command leaves out of its list
// when Hidden returns true. It can still be run by name. It ports CakePHP's
// CommandHiddenInterface marker.
type HiddenCommand interface {
	Command
	Hidden() bool
}

// hydrater is implemented by *BaseCommand, and so by every command that
// embeds it: RunCommand gives it the parsed arguments and the ConsoleIo.
type hydrater interface {
	hydrateIO(io *ConsoleIo)
	hydrateArgs(args *Arguments)
}

// defaultCommandName is the name of a command nobody has named yet.
const defaultCommandName = "cake unknown"

// BaseCommand is embedded in a command to give it CakePHP's BaseCommand
// behaviour: a full name ("cake unknown" until SetName), the root name, and
// the parsed Arguments and ConsoleIo of the current run, available from
// Initialize and Execute. Embed it by value and use the command as a pointer.
type BaseCommand struct {
	event.Dispatcher
	name string
	args *Arguments
	io   *ConsoleIo
}

// Name returns the command's full name, "cake unknown" when not set.
func (c *BaseCommand) Name() string {
	if c.name == "" {
		return defaultCommandName
	}
	return c.name
}

// SetName sets the full name, which must contain a space and not start with
// one ("cake routes"). A name that does not is a programming error and
// panics with ErrInvalidDefinition, as CakePHP's assertion fails.
func (c *BaseCommand) SetName(name string) {
	if !strings.Contains(name, " ") || strings.HasPrefix(name, " ") {
		panic(fmt.Errorf("%w: the name '%s' is missing a space. Names should look like `cake routes`",
			ErrInvalidDefinition, name))
	}
	c.name = name
}

// RootName returns the first word of the name ("cake").
func (c *BaseCommand) RootName() string {
	root, _, _ := strings.Cut(c.Name(), " ")
	return root
}

// Args returns the parsed arguments of the current run, nil before one.
func (c *BaseCommand) Args() *Arguments { return c.args }

// IO returns the ConsoleIo of the current run, nil before one.
func (c *BaseCommand) IO() *ConsoleIo { return c.io }

func (c *BaseCommand) hydrateIO(io *ConsoleIo)     { c.io = io }
func (c *BaseCommand) hydrateArgs(args *Arguments) { c.args = args }

// Abort returns a *StopError with the message "Command aborted" and code,
// for Execute to return: `return 0, c.Abort(127)`. It writes nothing; use
// ConsoleIo.Abort to print a message as well.
func (c *BaseCommand) Abort(code int) error {
	return &StopError{Message: "Command aborted", Code: code}
}

// ExecuteCommand runs another command with argv on io (reusing the calling
// command's ConsoleIo when io is nil and the calling command has one, else
// standard streams) and returns its exit code. A *StopError from it becomes
// its code and a nil error, as CakePHP's executeCommand catches StopException.
func (c *BaseCommand) ExecuteCommand(ctx context.Context, cmd Command, argv []string, io *ConsoleIo) (int, error) {
	if io == nil {
		io = c.io
	}
	if io == nil {
		io = NewConsoleIo(nil, nil, nil)
	}
	code, err := RunCommand(ctx, cmd, argv, io)
	if stop, ok := errors.AsType[*StopError](err); ok {
		return stop.Code, nil
	}
	return code, err
}

// CommandOptionParser returns the option parser of cmd: a parser for the
// name after the root, with the default options, the root name, the
// command's description, and whatever its BuildOptionParser adds. It ports
// BaseCommand::getOptionParser.
func CommandOptionParser(cmd Command) *OptionParser {
	root, name, found := strings.Cut(cmd.Name(), " ")
	if !found {
		root, name = "cake", root
	}
	parser := NewOptionParser(name, true)
	parser.SetRootName(root)
	if d, ok := cmd.(Describer); ok {
		parser.SetDescription(d.Description())
	}
	if b, ok := cmd.(ParserBuilder); ok {
		parser = b.BuildOptionParser(parser)
	}
	return parser
}

// RunCommand runs cmd with the command line argv (without the command's
// name) on io, and returns the exit code. It ports BaseCommand::run:
//
//   - the command line is parsed; an error in it is printed as
//     "Error: <message>" and gives CodeError with a nil error;
//   - --quiet and --verbose set the output level;
//   - Initialize runs;
//   - --help prints the help (as XML when the first argument is "xml") and
//     gives CodeSuccess;
//   - --quiet makes io non-interactive;
//   - BeforeExecute, Execute and, when Execute succeeds, AfterExecute run.
//
// An error from Execute is returned with its exit code: a *StopError's Code,
// otherwise CodeError when Execute returned CodeSuccess.
func RunCommand(ctx context.Context, cmd Command, argv []string, io *ConsoleIo) (int, error) {
	if io == nil {
		io = NewConsoleIo(nil, nil, nil)
	}
	h, hydrate := cmd.(hydrater)
	if hydrate {
		h.hydrateIO(io)
	}
	parser := CommandOptionParser(cmd)
	options, arguments, err := parser.Parse(argv, io)
	if err != nil {
		if errors.Is(err, ErrConsole) {
			io.Error("Error: " + ErrorMessage(err))
			return CodeError, nil
		}
		return CodeError, err
	}
	args := NewArguments(arguments, options, parser.ArgumentNames())
	if hydrate {
		h.hydrateArgs(args)
	}

	quiet, _ := args.BooleanOption("quiet")
	verbose, _ := args.BooleanOption("verbose")
	if quiet {
		io.SetLevel(Quiet)
	}
	if verbose {
		io.SetLevel(Verbose)
	}
	if i, ok := cmd.(Initializer); ok {
		if err := i.Initialize(ctx); err != nil {
			return exitCode(CodeError, err), err
		}
	}
	if help, _ := args.BooleanOption("help"); help {
		return displayHelp(parser, args, io)
	}
	if quiet {
		io.SetInteractive(false)
	}

	if b, ok := cmd.(BeforeExecuter); ok {
		b.BeforeExecute(ctx, args, io)
	}
	if da, ok := cmd.(event.DispatcherApplication); ok {
		if err := da.EventManager().Dispatch(ctx, event.New("Command.beforeExecute", cmd, map[string]any{
			"args": args,
			"io":   io,
		})); err != nil {
			return exitCode(CodeError, err), err
		}
	}
	code, err := cmd.Execute(ctx, args, io)
	if err != nil {
		return exitCode(code, err), err
	}
	if a, ok := cmd.(AfterExecuter); ok {
		a.AfterExecute(ctx, args, io, code)
	}
	if da, ok := cmd.(event.DispatcherApplication); ok {
		if err := da.EventManager().Dispatch(ctx, event.New("Command.afterExecute", cmd, map[string]any{
			"args":   args,
			"io":     io,
			"result": code,
		})); err != nil {
			return exitCode(code, err), err
		}
	}
	return code, nil
}

// displayHelp prints the parser's help, as XML in raw mode when the first
// argument is "xml".
func displayHelp(parser *OptionParser, args *Arguments, io *ConsoleIo) (int, error) {
	format := HelpText
	if first, _ := args.ArgumentAt(0); first == "xml" {
		format = HelpXML
		io.SetOutputAs(Raw)
	}
	text, err := parser.Help(format, 0)
	if err != nil {
		return CodeError, err
	}
	io.Out(text)
	return CodeSuccess, nil
}

// exitCode is the exit code for a command that failed with err after
// returning code: a *StopError's own code, else code unless that claims
// success.
func exitCode(code int, err error) int {
	if stop, ok := errors.AsType[*StopError](err); ok {
		return stop.Code
	}
	if code == CodeSuccess {
		return CodeError
	}
	return code
}
