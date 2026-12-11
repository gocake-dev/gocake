package command

import (
	"context"
	"reflect"
	"strings"

	"github.com/gocake-dev/gocake/console"
)

// CompletionCommand outputs command names, subcommands, and option flags for
// shell autocomplete scripts (`cake completion commands|subcommands|options`),
// porting CakePHP's CompletionCommand.
type CompletionCommand struct {
	Command
	commands *console.CommandCollection
}

var _ console.CommandCollectionAware = (*CompletionCommand)(nil)

// SetCommandCollection sets the command collection inspected for completions.
func (c *CompletionCommand) SetCommandCollection(commands *console.CommandCollection) {
	c.commands = commands
}

// Description describes the command in the help listing.
func (c *CompletionCommand) Description() string {
	return "Used by shells like bash to autocomplete command name, options and arguments"
}

// BuildOptionParser defines the mode, command, and subcommand arguments.
func (c *CompletionCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	modes := []struct {
		key  string
		help string
	}{
		{"commands", "Output a list of available commands"},
		{"subcommands", "Output a list of available sub-commands for a command"},
		{"options", "Output a list of available options for a command and possible subcommand."},
	}
	var modeHelp strings.Builder
	choices := make([]string, 0, len(modes))
	for _, m := range modes {
		choices = append(choices, m.key)
		modeHelp.WriteString("- <info>" + m.key + "</info> " + m.help + "\n")
	}

	epilog := strings.Join([]string{
		"The various modes allow you to get help information on commands and their arguments.",
		"The available modes are:",
		"",
		modeHelp.String(),
		"",
		"This command is not intended to be called manually, and should be invoked from a terminal completion script.",
	}, "\n")

	return p.SetDescription(c.Description()).
		AddArgument(console.ArgumentConfig{
			Name:     "mode",
			Help:     "The type of thing to get completion on.",
			Required: true,
			Choices:  choices,
		}).
		AddArgument(console.ArgumentConfig{
			Name: "command",
			Help: "The command name to get information on.",
		}).
		AddArgument(console.ArgumentConfig{
			Name: "subcommand",
			Help: "The sub-command related to command to get information on.",
		}).
		SetEpilog(epilog)
}

// Execute dispatches to commands, subcommands, or options completion.
func (c *CompletionCommand) Execute(_ context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	mode, err := args.Argument("mode")
	if err != nil {
		return console.CodeError, err
	}
	switch mode {
	case "commands":
		return c.getCommands(io), nil
	case "subcommands":
		return c.getSubcommands(args, io)
	case "options":
		return c.getOptions(args, io)
	default:
		return console.CodeError, nil
	}
}

func isHiddenCmd(cmd console.Command) bool {
	h, ok := cmd.(console.HiddenCommand)
	return ok && h.Hidden()
}

func sameCommand(a, b console.Command) bool {
	if a == nil || b == nil {
		return a == b
	}
	ta, tb := reflect.TypeOf(a), reflect.TypeOf(b)
	if ta != tb {
		return false
	}
	if ta.Comparable() {
		return a == b
	}
	return true
}

func (c *CompletionCommand) getCommands(io *console.ConsoleIo) int {
	if c.commands == nil {
		io.Out("")
		return console.CodeSuccess
	}
	verbose := io.Level() >= console.Verbose

	baseCommands := map[string]console.Command{}
	for key, cmd := range c.commands.All() {
		if isHiddenCmd(cmd) {
			continue
		}
		parts := strings.Split(key, " ")
		if len(parts) == 1 {
			if _, exists := baseCommands[parts[0]]; !exists {
				baseCommands[parts[0]] = cmd
			}
		}
	}

	var options []string
	seen := map[string]bool{}
	for key, cmd := range c.commands.All() {
		if isHiddenCmd(cmd) {
			continue
		}
		parts := strings.Split(key, " ")
		cmdName := parts[0]

		if !verbose {
			if _, shortName, hasDot := strings.Cut(cmdName, "."); hasDot {
				shortCmd, okShort := baseCommands[shortName]
				fullCmd, okFull := baseCommands[cmdName]
				if okShort && okFull && sameCommand(shortCmd, fullCmd) {
					continue
				}
			}
		}
		if !seen[cmdName] {
			seen[cmdName] = true
			options = append(options, cmdName)
		}
	}
	io.Out(strings.Join(options, " "))
	return console.CodeSuccess
}

func (c *CompletionCommand) getSubcommands(args *console.Arguments, io *console.ConsoleIo) (int, error) {
	name, err := args.Argument("command")
	if err != nil {
		return console.CodeError, err
	}
	if name == "" || c.commands == nil {
		return console.CodeSuccess, nil
	}

	var options []string
	seen := map[string]bool{}
	for key, cmd := range c.commands.All() {
		if isHiddenCmd(cmd) {
			continue
		}
		parts := strings.Split(key, " ")
		if parts[0] != name {
			continue
		}
		if len(parts) > 1 {
			sub := strings.Join(parts[1:], " ")
			if !seen[sub] {
				seen[sub] = true
				options = append(options, sub)
			}
		}
	}
	io.Out(strings.Join(options, " "))
	return console.CodeSuccess, nil
}

func (c *CompletionCommand) getOptions(args *console.Arguments, io *console.ConsoleIo) (int, error) {
	name, err := args.Argument("command")
	if err != nil {
		return console.CodeError, err
	}
	subcommand, err := args.Argument("subcommand")
	if err != nil {
		return console.CodeError, err
	}
	if name == "" || c.commands == nil {
		io.Out("")
		return console.CodeSuccess, nil
	}

	var options []string
	seen := map[string]bool{}
	addOpt := func(flag string) {
		if !seen[flag] {
			seen[flag] = true
			options = append(options, flag)
		}
	}

	for key, cmd := range c.commands.All() {
		if isHiddenCmd(cmd) {
			continue
		}
		parts := strings.Split(key, " ")
		if parts[0] != name {
			continue
		}
		if subcommand != "" && (len(parts) < 2 || parts[1] != subcommand) {
			continue
		}
		parser := console.CommandOptionParser(cmd)
		for _, opt := range parser.Options() {
			addOpt("--" + opt.Name())
			if short := opt.Short(); short != "" {
				addOpt("-" + short)
			}
		}
	}
	io.Out(strings.Join(options, " "))
	return console.CodeSuccess, nil
}
