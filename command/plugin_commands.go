package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/core"
)

// PluginLoadedCommand displays all currently loaded plugins
// (`cake plugin loaded`), porting CakePHP's PluginLoadedCommand.
type PluginLoadedCommand struct {
	Command
	plugins *core.PluginCollection
}

// NewPluginLoadedCommand returns a PluginLoadedCommand inspecting plugins
// (core.AppPlugins() when nil).
func NewPluginLoadedCommand(plugins *core.PluginCollection) *PluginLoadedCommand {
	return &PluginLoadedCommand{plugins: plugins}
}

// Description describes the command in the help listing.
func (c *PluginLoadedCommand) Description() string {
	return "Displays all currently loaded plugins."
}

// BuildOptionParser sets the command description.
func (c *PluginLoadedCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description())
}

// Execute prints each loaded plugin name.
func (c *PluginLoadedCommand) Execute(_ context.Context, _ *console.Arguments, io *console.ConsoleIo) (int, error) {
	col := c.plugins
	if col == nil {
		col = core.AppPlugins()
	}
	loaded := col.Loaded()
	if len(loaded) > 0 {
		io.Out(loaded...)
	}
	return console.CodeSuccess, nil
}

// PluginListCommand displays installed and configured plugins in a table
// (`cake plugin list`), porting CakePHP's PluginListCommand.
type PluginListCommand struct {
	Command
	plugins *core.PluginCollection
	config  core.PluginConfig
}

// NewPluginListCommand creates a PluginListCommand using plugins (or
// core.AppPlugins() when nil) and cfg.
func NewPluginListCommand(plugins *core.PluginCollection, cfg core.PluginConfig) *PluginListCommand {
	return &PluginListCommand{plugins: plugins, config: cfg}
}

// Description describes the command in the help listing.
func (c *PluginListCommand) Description() string {
	return "Displays all currently available plugins."
}

// BuildOptionParser defines --mod-file (Go's counterpart to --composer-path).
func (c *PluginListCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description()).AddOption(console.OptionConfig{
		Name: "mod-file",
		Help: "The absolute path to the go.mod file to retrieve module versions from",
	})
}

// Execute renders the plugin table or warns when none are found.
func (c *PluginListCommand) Execute(_ context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	col := c.plugins
	if col == nil {
		col = core.AppPlugins()
	}
	modFile, _ := args.Option("mod-file")
	installed, err := c.config.WithVersions(modFile)
	if err != nil {
		return console.CodeError, err
	}
	if len(installed) == 0 {
		io.Warning("No plugins have been found.")
		return console.CodeError, nil
	}

	rows := [][]string{
		{"Plugin", "Is Loaded", "Only Debug", "Only CLI", "Optional", "Version"},
	}
	mark := func(b bool) string {
		if b {
			return "X"
		}
		return ""
	}
	for _, info := range installed {
		if info.IsUnknown {
			return console.CodeError, fmt.Errorf("%w: plugin `%s` could not be found", core.ErrMissingPlugin, info.Name)
		}
		isLoaded := info.IsLoaded || col.Has(info.Name)
		rows = append(rows, []string{
			info.Name,
			mark(isLoaded),
			mark(info.OnlyDebug),
			mark(info.OnlyCLI),
			mark(info.Optional),
			info.Version,
		})
	}
	if err := console.NewTableHelper(io).Output(rows); err != nil {
		return console.CodeError, err
	}
	return console.CodeSuccess, nil
}

var (
	pluginDevTags = []string{"dev", "testing", "static analysis"}
	pluginCLITags = []string{"cli", "command line", "shell"}
)

// PluginLoadCommand adds a plugin entry to a JSON plugins configuration file
// (`cake plugin load <plugin>`), porting CakePHP's PluginLoadCommand.
type PluginLoadCommand struct {
	Command
	plugins    *core.PluginCollection
	configFile string
}

// NewPluginLoadCommand creates a PluginLoadCommand managing configFile
// ("config/plugins.json" when empty).
func NewPluginLoadCommand(plugins *core.PluginCollection, configFile string) *PluginLoadCommand {
	if configFile == "" {
		configFile = filepath.Join("config", "plugins.json")
	}
	return &PluginLoadCommand{plugins: plugins, configFile: configFile}
}

// Description describes the command in the help listing.
func (c *PluginLoadCommand) Description() string {
	return "Command for loading plugins."
}

// BuildOptionParser defines the plugin argument and load/hook flags.
func (c *PluginLoadCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description()).
		AddArgument(console.ArgumentConfig{
			Name:     "plugin",
			Help:     "Name of the plugin to load. Must be in CamelCase format. Example: cake plugin load Example",
			Required: true,
		}).
		AddOptions(
			console.OptionConfig{Name: "only-debug", Boolean: true, Help: "Load the plugin only when `debug` is enabled."},
			console.OptionConfig{Name: "only-cli", Boolean: true, Help: "Load the plugin only for CLI."},
			console.OptionConfig{Name: "optional", Boolean: true, Help: "Do not throw an error if the plugin is not available."},
			console.OptionConfig{Name: "no-bootstrap", Boolean: true, Help: "Do not run the `bootstrap()` hook."},
			console.OptionConfig{Name: "no-console", Boolean: true, Help: "Do not run the `console()` hook."},
			console.OptionConfig{Name: "no-middleware", Boolean: true, Help: "Do not run the `middleware()` hook."},
			console.OptionConfig{Name: "no-routes", Boolean: true, Help: "Do not run the `routes()` hook."},
			console.OptionConfig{Name: "no-services", Boolean: true, Help: "Do not run the `services()` hook."},
			console.OptionConfig{Name: "no-events", Boolean: true, Help: "Do not run the `events()` hook."},
			console.OptionConfig{Name: "no-jobs", Boolean: true, Help: "Do not run the `jobs()` hook."},
			console.OptionConfig{Name: "no-realtime", Boolean: true, Help: "Do not run the `realtime()` hook."},
		)
}

// Execute validates the plugin, applies keyword recommendations, and updates configFile.
func (c *PluginLoadCommand) Execute(_ context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	plugin, err := args.Argument("plugin")
	if err != nil {
		return console.CodeError, err
	}
	options := map[string]bool{}
	if v, _ := args.BooleanOption("only-debug"); v {
		options["onlyDebug"] = true
	}
	if v, _ := args.BooleanOption("only-cli"); v {
		options["onlyCli"] = true
	}
	if v, _ := args.BooleanOption("optional"); v {
		options["optional"] = true
	}
	for _, hook := range core.Hooks() {
		if v, _ := args.BooleanOption("no-" + string(hook)); v {
			options[string(hook)] = false
		}
	}

	col := c.plugins
	if col == nil {
		col = core.AppPlugins()
	}
	path, err := col.FindPath(plugin)
	if err != nil {
		if !options["optional"] {
			io.Error(fmt.Sprintf("Plugin `%s` could not be found.", plugin))
			io.Error("Ensure you have the correct spelling and casing.")
			return console.CodeError, nil
		}
		path = ""
	}

	if path != "" {
		recs := pluginRecommendations(path)
		for _, rec := range recs {
			if cur, exists := options[rec.key]; exists && cur == rec.val {
				continue
			}
			valStr := "false"
			if rec.val {
				valStr = "true"
			}
			q := fmt.Sprintf("Based on the plugin composer keywords, this seems to be `%s: %s`. Do you want to change this?", rec.key, valStr)
			ans, askErr := io.AskChoice(q, []string{"y", "n"}, "y")
			if askErr != nil {
				return console.CodeError, askErr
			}
			if ans == "y" || ans == "Y" {
				options[rec.key] = rec.val
			}
		}
	}

	if err := writePluginLoadEntry(c.configFile, plugin, options); err != nil {
		io.Error(fmt.Sprintf("Failed to update `%s`", c.configFile))
		return console.CodeError, nil
	}
	io.Success(fmt.Sprintf("Plugin added successfully to `%s`", c.configFile))
	return console.CodeSuccess, nil
}

type pluginRec struct {
	key string
	val bool
}

func pluginRecommendations(path string) []pluginRec {
	data, err := os.ReadFile(filepath.Join(path, "composer.json")) // #nosec G304 -- reads plugin metadata inside plugin path
	if err != nil {
		data, err = os.ReadFile(filepath.Join(path, "plugin.json")) // #nosec G304 -- reads plugin metadata inside plugin path
		if err != nil {
			return nil
		}
	}
	var meta struct {
		Keywords []string `json:"keywords"`
	}
	if err := json.Unmarshal(data, &meta); err != nil || len(meta.Keywords) == 0 {
		return nil
	}

	var recs []pluginRec
	onlyDebug := false
	for _, tag := range pluginDevTags {
		if slices.Contains(meta.Keywords, tag) {
			onlyDebug = true
			break
		}
	}
	if onlyDebug {
		recs = append(recs, pluginRec{"onlyDebug", true})
	}
	for _, tag := range pluginCLITags {
		if slices.Contains(meta.Keywords, tag) {
			recs = append(recs, pluginRec{"onlyCli", true})
			break
		}
	}
	if onlyDebug {
		recs = append(recs, pluginRec{"optional", true})
	}
	return recs
}

func readPluginsConfig(path string) (map[string]map[string]bool, error) {
	data, err := os.ReadFile(path) // #nosec G304 -- reads application plugin config file
	if err != nil {
		return nil, err
	}
	var cfg map[string]map[string]bool
	if err := json.Unmarshal(data, &cfg); err != nil || cfg == nil {
		return nil, errors.New("not a JSON object")
	}
	return cfg, nil
}

func writePluginLoadEntry(path, plugin string, options map[string]bool) error {
	cfg, err := readPluginsConfig(path)
	if err != nil {
		cfg = map[string]map[string]bool{}
	}
	cfg[plugin] = options
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil { //nolint:gosec // config dir follows umask
		return err
	}
	return os.WriteFile(path, append(out, '\n'), 0o666) //nolint:gosec // config file follows umask
}

// PluginUnloadCommand removes a plugin entry from a JSON plugins configuration
// file (`cake plugin unload <plugin>`), porting CakePHP's PluginUnloadCommand.
type PluginUnloadCommand struct {
	Command
	configFile string
}

// NewPluginUnloadCommand creates a PluginUnloadCommand managing configFile
// ("config/plugins.json" when empty).
func NewPluginUnloadCommand(configFile string) *PluginUnloadCommand {
	if configFile == "" {
		configFile = filepath.Join("config", "plugins.json")
	}
	return &PluginUnloadCommand{configFile: configFile}
}

// Description describes the command in the help listing.
func (c *PluginUnloadCommand) Description() string {
	return "Command for unloading plugins."
}

// BuildOptionParser defines the required `plugin` argument.
func (c *PluginUnloadCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description()).AddArgument(console.ArgumentConfig{
		Name:     "plugin",
		Help:     "Name of the plugin to unload.",
		Required: true,
	})
}

// Execute removes the plugin from configFile.
func (c *PluginUnloadCommand) Execute(_ context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	plugin, err := args.Argument("plugin")
	if err != nil {
		return console.CodeError, err
	}
	cfg, err := readPluginsConfig(c.configFile)
	if err != nil {
		io.Err(fmt.Sprintf("`%s` not found or does not return an array", c.configFile))
		return console.CodeError, nil
	}
	if _, ok := cfg[plugin]; !ok {
		io.Err(fmt.Sprintf("Plugin `%s` could not be found", plugin))
		return console.CodeError, nil
	}
	delete(cfg, plugin)
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		io.Err(fmt.Sprintf("Failed to update `%s`", c.configFile))
		return console.CodeError, nil
	}
	if err := os.WriteFile(c.configFile, append(out, '\n'), 0o666); err != nil { //nolint:gosec // config file follows umask
		io.Err(fmt.Sprintf("Failed to update `%s`", c.configFile))
		return console.CodeError, nil
	}
	io.Success(fmt.Sprintf("Plugin removed from `%s`", c.configFile))
	return console.CodeSuccess, nil
}
