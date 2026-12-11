package command

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/utility"
)

// I18nOptions configures the application paths and registries used by
// I18nInitCommand and I18nExtractCommand. Zero values fall back to
// core.AppConfig(), core.AppPlugins(), and the current working directory.
type I18nOptions struct {
	Config   *core.Configure
	Plugins  *core.PluginCollection
	Root     string
	AppPath  string
	CorePath string
}

func (o I18nOptions) config() *core.Configure {
	if o.Config != nil {
		return o.Config
	}
	return core.AppConfig()
}

func (o I18nOptions) plugins() *core.PluginCollection {
	if o.Plugins != nil {
		return o.Plugins
	}
	return core.AppPlugins()
}

func (o I18nOptions) root() string {
	if o.Root != "" {
		return o.Root
	}
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	return "."
}

// configPaths reads an App.paths.<key> setting as a sorted slice of paths,
// supporting []string, []any, map[string]string, and map[string]any
// (associative path arrays in CakePHP).
func configPaths(cfg *core.Configure, key string) []string {
	raw := cfg.Read(key)
	switch v := raw.(type) {
	case []string:
		return slices.Clone(v)
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	case map[string]string:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		out := make([]string, 0, len(keys))
		for _, k := range keys {
			if v[k] != "" {
				out = append(out, v[k])
			}
		}
		return out
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		out := make([]string, 0, len(keys))
		for _, k := range keys {
			if s, ok := v[k].(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

// I18nCommand runs interactive I18n management (`cake i18n`), dispatching to
// I18nExtractCommand and I18nInitCommand, porting CakePHP's I18nCommand.
type I18nCommand struct {
	Command
	extract *I18nExtractCommand
	initCmd *I18nInitCommand
}

// NewI18nCommand creates an interactive I18nCommand with optional subcommands.
func NewI18nCommand(extract *I18nExtractCommand, initCmd *I18nInitCommand) *I18nCommand {
	return &I18nCommand{extract: extract, initCmd: initCmd}
}

// Description describes the command in the help listing.
func (c *I18nCommand) Description() string {
	return "I18n commands let you generate .pot files to power translations in your application."
}

// BuildOptionParser sets the command description.
func (c *I18nCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description())
}

// Execute runs the interactive prompt loop until the user chooses Quit.
func (c *I18nCommand) Execute(ctx context.Context, _ *console.Arguments, io *console.ConsoleIo) (int, error) {
	io.Out("<info>I18n Command</info>")
	io.Hr(0, 0)
	io.Out("[E]xtract POT file from sources")
	io.Out("[I]nitialize a language from POT file")
	io.Out("[H]elp")
	io.Out("[Q]uit")

	for {
		choice, err := io.AskChoice("What would you like to do?", []string{"E", "I", "H", "Q"}, "")
		if err != nil {
			return console.CodeError, err
		}
		choice = asciiLower(choice)
		code := console.CodeSuccess
		switch choice {
		case "e":
			ext := c.extract
			if ext == nil {
				ext = NewI18nExtractCommand(I18nOptions{})
			}
			code, err = c.ExecuteCommand(ctx, ext, nil, io)
			if err != nil {
				return console.CodeError, err
			}
		case "i":
			ini := c.initCmd
			if ini == nil {
				ini = NewI18nInitCommand(I18nOptions{})
			}
			code, err = c.ExecuteCommand(ctx, ini, nil, io)
			if err != nil {
				return console.CodeError, err
			}
		case "h":
			helpText, helpErr := console.CommandOptionParser(c).Help(console.HelpText, 0)
			if helpErr != nil {
				return console.CodeError, helpErr
			}
			io.Out(helpText)
		case "q":
			return console.CodeSuccess, nil
		}
		if code == console.CodeError {
			return 0, c.Abort(console.CodeError)
		}
	}
}

// I18nInitCommand initializes language PO files from existing POT templates
// (`cake i18n init [language]`), porting CakePHP's I18nInitCommand.
type I18nInitCommand struct {
	Command
	opts I18nOptions
}

// NewI18nInitCommand creates an I18nInitCommand configured with opts.
func NewI18nInitCommand(opts I18nOptions) *I18nInitCommand {
	return &I18nInitCommand{opts: opts}
}

// Description describes the command in the help listing.
func (c *I18nInitCommand) Description() string {
	return "Initialize a language PO file from the POT file."
}

// BuildOptionParser defines --plugin/-p and optional language argument.
func (c *I18nInitCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description()).
		AddOption(console.OptionConfig{
			Name:  "plugin",
			Short: "p",
			Help:  "The plugin to create a PO file in.",
		}).
		AddArgument(console.ArgumentConfig{
			Name: "language",
			Help: "Two-letter language code to create PO files for.",
		})
}

// Execute prompts for language/folder when needed and copies POT files to PO files.
func (c *I18nInitCommand) Execute(_ context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	language, err := args.Argument("language")
	if err != nil {
		return console.CodeError, err
	}
	if language == "" {
		language, err = io.Ask("Please specify language code, e.g. `en`, `eng`, `en_US` etc.", "")
		if err != nil {
			return console.CodeError, err
		}
	}
	if len(language) < 2 {
		io.Error("Invalid language code. Valid is `en`, `eng`, `en_US` etc.")
		return console.CodeError, nil
	}

	paths := configPaths(c.opts.config(), "App.paths.locales")
	if args.HasOption("plugin") {
		pluginOpt, _ := args.Option("plugin")
		pluginName := utility.Camelize(pluginOpt, "_")
		p, pErr := c.opts.plugins().Get(pluginName)
		if pErr != nil {
			io.Error(pErr.Error())
			return console.CodeError, nil
		}
		paths = []string{filepath.Join(p.Path(), "resources", "locales")}
	}
	if len(paths) == 0 {
		paths = []string{filepath.Join(c.opts.root(), "resources", "locales")}
	}

	defaultDir := strings.TrimRight(paths[0], string(os.PathSeparator)) + string(os.PathSeparator)
	response, err := io.Ask("What folder?", defaultDir)
	if err != nil {
		return console.CodeError, err
	}
	sourceFolder := strings.TrimRight(response, string(os.PathSeparator))
	targetFolder := filepath.Join(sourceFolder, language)
	if err := os.MkdirAll(targetFolder, 0o777); err != nil { //nolint:gosec // locale dir follows umask
		return console.CodeError, err
	}

	entries, err := os.ReadDir(sourceFolder)
	if err != nil {
		io.Error(fmt.Sprintf("Cannot read directory `%s`: %v", sourceFolder, err))
		return console.CodeError, nil
	}

	count := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		filename := entry.Name()
		newFilename := strings.TrimSuffix(filename, ".pot") + ".po"
		content, readErr := os.ReadFile(filepath.Join(sourceFolder, filename)) // #nosec G304 -- reads POT file in user-specified locale folder
		if readErr != nil {
			return console.CodeError, fmt.Errorf("cannot read file content of `%s`: %w", filepath.Join(sourceFolder, filename), readErr)
		}
		if _, err := io.CreateFile(filepath.Join(targetFolder, newFilename), string(content), false); err != nil {
			return console.CodeError, err
		}
		count++
	}

	io.Out(fmt.Sprintf("Generated %d PO files in %s%s", count, targetFolder, string(os.PathSeparator)))
	return console.CodeSuccess, nil
}
