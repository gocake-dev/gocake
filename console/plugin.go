package console

import (
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/utility"
)

// CommandsPlugin is a plugin that comes with commands. CakePHP finds a
// plugin's commands by scanning its src/Command directory for classes; Go
// cannot load code from a directory, so the plugin lists them: Commands
// maps each command's name ("sample", "sample sub") to the command.
type CommandsPlugin interface {
	core.Plugin
	Commands() map[string]Command
}

// ConsolePlugin is a plugin that adds commands to the application's
// collection itself, CakePHP's PluginInterface::console. A plugin without
// the method gets BasePlugin's default: the commands DiscoverPlugin
// returns for it are added. A plugin with the method replaces that
// default, and calls DiscoverPlugin itself to keep it.
type ConsolePlugin interface {
	core.Plugin
	Console(commands *CommandCollection) *CommandCollection
}

// DiscoverPlugin returns the commands of the plugin name of plugins under
// the names CakePHP gives a plugin's commands: each command under its own
// name, unless the collection has a command of that name already, and
// under its long name, the plugin's name underscored, a dot and the
// command's name ("test_plugin.sample"). A plugin that is not in plugins,
// or that is not a CommandsPlugin, has no commands. It ports
// CommandCollection::discoverPlugin.
func (c *CommandCollection) DiscoverPlugin(plugins *core.PluginCollection, name string) map[string]Command {
	out := map[string]Command{}
	if !plugins.Has(name) {
		return out
	}
	p, err := plugins.Get(name)
	if err != nil {
		return out
	}
	cp, ok := p.(CommandsPlugin)
	if !ok {
		return out
	}
	prefix := utility.Underscore(name) + "."
	commands := cp.Commands()
	for _, short := range sortedKeys(commands) {
		cmd := commands[short]
		if !c.Has(short) {
			out[short] = cmd
		}
		out[prefix+short] = cmd
	}
	return out
}

// PluginConsole adds the commands of every plugin of plugins whose
// console hook is enabled, in order, and returns the collection the last
// one returned: CakePHP's BaseApplication::pluginConsole. A ConsolePlugin
// adds its commands with its Console method; any other plugin gets the
// commands DiscoverPlugin returns for it. CommandRunner calls it for a
// core.PluginApplication after the application's Console method, so that
// the application's own commands keep their short names.
func PluginConsole(plugins *core.PluginCollection, commands *CommandCollection) *CommandCollection {
	for p := range plugins.With(core.HookConsole) {
		if cp, ok := p.(ConsolePlugin); ok {
			commands = cp.Console(commands)
			continue
		}
		commands.AddMany(commands.DiscoverPlugin(plugins, p.Name()))
	}
	return commands
}
