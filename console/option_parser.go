package console

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/utility"
)

// Prompter asks the person at the terminal for a value. ConsoleIo implements
// it; OptionParser.Parse uses it for options that have a Prompt.
type Prompter interface {
	Ask(prompt, def string) (string, error)
	AskChoice(prompt string, choices []string, def string) (string, error)
}

// ParserSpec is an option parser as data: what BuildFromSpec builds from and
// ToSpec returns (CakePHP's buildFromArray and toArray).
type ParserSpec struct {
	Command     string
	Arguments   []ArgumentConfig
	Options     []OptionConfig
	Description string
	Epilog      string
}

// OptionParser defines the arguments and options of a command and parses a
// command line against them (CakePHP's ConsoleOptionParser).
//
// The Add methods return the parser so that definitions chain. They panic
// with an error wrapping ErrInvalidDefinition or ErrConsole when a definition
// is invalid, which is a programming error in the command.
type OptionParser struct {
	command      string
	description  string
	epilog       string
	options      map[string]*InputOption
	shortOptions map[string]string // short letter -> option name
	args         map[int]*InputArgument
	rootName     string // program name in the help's usage line
}

// NewOptionParser makes a parser for command (the name is underscored, so
// "CommandLine" becomes "command_line"). Every parser has --help (-h);
// defaultOptions adds --verbose (-v) and --quiet (-q).
func NewOptionParser(command string, defaultOptions bool) *OptionParser {
	p := &OptionParser{
		options:      map[string]*InputOption{},
		shortOptions: map[string]string{},
		args:         map[int]*InputArgument{},
		rootName:     "cake",
	}
	p.SetCommand(command)
	p.AddOption(OptionConfig{Name: "help", Short: "h", Help: "Display this help.", Boolean: true})
	if defaultOptions {
		p.AddOption(OptionConfig{Name: "verbose", Short: "v", Help: "Enable verbose output.", Boolean: true}).
			AddOption(OptionConfig{Name: "quiet", Short: "q", Help: "Enable quiet output and non-interactive mode.", Boolean: true})
	}
	return p
}

// BuildFromSpec makes a parser from a spec.
func BuildFromSpec(spec ParserSpec, defaultOptions bool) *OptionParser {
	p := NewOptionParser(spec.Command, defaultOptions)
	p.AddArguments(spec.Arguments...)
	p.AddOptions(spec.Options...)
	if spec.Description != "" {
		p.SetDescription(spec.Description)
	}
	if spec.Epilog != "" {
		p.SetEpilog(spec.Epilog)
	}
	return p
}

// ToSpec returns the parser's definitions: arguments in position order and
// options sorted by name.
func (p *OptionParser) ToSpec() ParserSpec {
	spec := ParserSpec{Command: p.command, Description: p.description, Epilog: p.epilog}
	for _, a := range p.Arguments() {
		spec.Arguments = append(spec.Arguments, a.Config())
	}
	for _, o := range p.Options() {
		spec.Options = append(spec.Options, o.Config())
	}
	return spec
}

// Merge adds the arguments, options, description and epilog of spec to the
// parser. An option of spec replaces the parser's option of the same name; an
// argument equal to one the parser has is skipped.
func (p *OptionParser) Merge(spec ParserSpec) *OptionParser {
	for _, cfg := range spec.Arguments {
		p.AddInputArgument(mustDefine(NewInputArgument(cfg)))
	}
	for _, cfg := range spec.Options {
		p.RemoveOption(cfg.Name)
	}
	for _, cfg := range spec.Options {
		p.AddInputOption(mustDefine(NewInputOption(cfg)))
	}
	if spec.Description != "" {
		p.SetDescription(spec.Description)
	}
	if spec.Epilog != "" {
		p.SetEpilog(spec.Epilog)
	}
	return p
}

func mustDefine[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// SetCommand sets the command name, underscored.
func (p *OptionParser) SetCommand(text string) *OptionParser {
	p.command = utility.Underscore(text)
	return p
}

// Command is the command name.
func (p *OptionParser) Command() string { return p.command }

// SetDescription sets the text shown above the help; several lines are
// joined with newlines.
func (p *OptionParser) SetDescription(lines ...string) *OptionParser {
	p.description = strings.Join(lines, "\n")
	return p
}

// Description is the text shown above the help.
func (p *OptionParser) Description() string { return p.description }

// SetEpilog sets the text shown below the help; several lines are joined
// with newlines.
func (p *OptionParser) SetEpilog(lines ...string) *OptionParser {
	p.epilog = strings.Join(lines, "\n")
	return p
}

// Epilog is the text shown below the help.
func (p *OptionParser) Epilog() string { return p.epilog }

// AddOption defines an option. Defining a name again replaces the option; a
// short letter that another option has is a programming error.
func (p *OptionParser) AddOption(cfg OptionConfig) *OptionParser {
	return p.AddInputOption(mustDefine(NewInputOption(cfg)))
}

// AddOptions defines several options.
func (p *OptionParser) AddOptions(cfgs ...OptionConfig) *OptionParser {
	for _, cfg := range cfgs {
		p.AddOption(cfg)
	}
	return p
}

// AddInputOption defines an option from a ready definition.
func (p *OptionParser) AddInputOption(o *InputOption) *OptionParser {
	name := o.Name()
	p.options[name] = o
	if short := o.Short(); short != "" {
		if owner, ok := p.shortOptions[short]; ok {
			panic(fmt.Errorf("%w: short option `%s` is already defined for option `%s`. You cannot redefine short options",
				ErrInvalidDefinition, short, owner))
		}
		p.shortOptions[short] = name
	}
	return p
}

// RemoveOption removes an option and its short alias.
func (p *OptionParser) RemoveOption(name string) *OptionParser {
	delete(p.options, name)
	for short, owner := range p.shortOptions {
		if owner == name {
			delete(p.shortOptions, short)
		}
	}
	return p
}

// Options returns the options sorted by name.
func (p *OptionParser) Options() []*InputOption {
	out := make([]*InputOption, 0, len(p.options))
	for _, name := range sortedKeys(p.options) {
		out = append(out, p.options[name])
	}
	return out
}

// Option returns the named option.
func (p *OptionParser) Option(name string) (*InputOption, bool) {
	o, ok := p.options[name]
	return o, ok
}

// AddArgument defines the next positional argument.
func (p *OptionParser) AddArgument(cfg ArgumentConfig) *OptionParser {
	return p.AddArgumentAt(len(p.args), cfg)
}

// AddArguments defines several positional arguments, in order.
func (p *OptionParser) AddArguments(cfgs ...ArgumentConfig) *OptionParser {
	for _, cfg := range cfgs {
		p.AddArgument(cfg)
	}
	return p
}

// AddArgumentAt defines the positional argument at index, replacing one that
// is there. An argument equal to a defined one is skipped; a required
// argument after an optional one is a programming error.
func (p *OptionParser) AddArgumentAt(index int, cfg ArgumentConfig) *OptionParser {
	arg := mustDefine(NewInputArgument(cfg))
	for _, i := range p.argIndexes() {
		a := p.args[i]
		if a.IsEqualTo(arg) {
			return p
		}
		if cfg.Required && !a.IsRequired() {
			panic(fmt.Errorf("%w: a required argument cannot follow an optional one", ErrInvalidDefinition))
		}
	}
	p.args[index] = arg
	return p
}

// AddInputArgument appends a ready argument definition, unless an equal one
// is defined.
func (p *OptionParser) AddInputArgument(arg *InputArgument) *OptionParser {
	for _, i := range p.argIndexes() {
		if p.args[i].IsEqualTo(arg) {
			return p
		}
	}
	p.args[len(p.args)] = arg
	return p
}

func (p *OptionParser) argIndexes() []int {
	return slices.Sorted(maps.Keys(p.args))
}

// Arguments returns the positional arguments in position order.
func (p *OptionParser) Arguments() []*InputArgument {
	out := make([]*InputArgument, 0, len(p.args))
	for _, i := range p.argIndexes() {
		out = append(out, p.args[i])
	}
	return out
}

// ArgumentNames returns the names of the positional arguments in order.
func (p *OptionParser) ArgumentNames() []string {
	var out []string
	for _, a := range p.Arguments() {
		out = append(out, a.Name())
	}
	return out
}

// Parse parses argv (the command line after the command name) into options
// and positional arguments; see Arguments for the value types. Absent
// options get their defaults and absent boolean options false. An option
// with a Prompt that was not given is asked for through io, which may be nil
// when no option prompts. "--" ends the options: every later token is a
// positional argument. When --help is given, required arguments and options
// are not checked.
func (p *OptionParser) Parse(argv []string, io Prompter) (map[string]any, []any, error) {
	params := map[string]any{}
	var args []any
	// pushed is a LIFO stack for tokens split out of --opt=val or -abc so
	// bundled short options never copy the remaining argv slice.
	var pushed []string
	idx := 0
	afterDoubleDash := false
	var err error
	for len(pushed) > 0 || idx < len(argv) {
		var token string
		if n := len(pushed); n > 0 {
			token = pushed[n-1]
			pushed = pushed[:n-1]
		} else {
			token = argv[idx]
			idx++
		}
		switch {
		case token == "--":
			afterDoubleDash = true
		case afterDoubleDash || !strings.HasPrefix(token, "-") || p.isNegativeNumber(token):
			args, err = p.parseArg(token, args)
		case strings.HasPrefix(token, "--"):
			pushed, idx, err = p.parseLongOption(token, pushed, argv, idx, params)
		default:
			pushed, idx, err = p.parseShortOption(token, pushed, argv, idx, params)
		}
		if err != nil {
			return nil, nil, err
		}
	}
	if _, ok := params["help"]; ok {
		return params, args, nil
	}
	for _, i := range p.argIndexes() {
		arg := p.args[i]
		if i < len(args) && args[i] != nil {
			continue
		}
		if arg.IsRequired() {
			return nil, nil, consoleError("missing required argument. The `%s` argument is required.", arg.Name())
		}
		if arg.DefaultValue() != "" {
			for len(args) <= i {
				args = append(args, nil)
			}
			args[i] = arg.DefaultValue()
		}
	}
	for _, name := range sortedKeys(p.options) {
		option := p.options[name]
		_, given := params[name]
		if !given && option.IsBoolean() {
			params[name] = false
		} else if !given && option.DefaultValue() != "" {
			params[name] = option.DefaultValue()
		}
		if _, ok := params[name]; !ok && option.Prompt() != "" {
			if io == nil {
				return nil, nil, consoleError("cannot use interactive option prompts without a ConsoleIo instance. Please provide a Prompter to `Parse()`")
			}
			var value string
			if choices := option.Choices(); len(choices) > 0 {
				value, err = io.AskChoice(option.Prompt(), choices, "")
			} else {
				value, err = io.Ask(option.Prompt(), "")
			}
			if err != nil {
				return nil, nil, fmt.Errorf("option `%s`: %w", name, err)
			}
			params[name] = value
		}
		if _, ok := params[name]; !ok && option.IsRequired() {
			return nil, nil, consoleError("missing required option. The `%s` option is required and has no default value.", name)
		}
	}
	return params, args, nil
}

func (p *OptionParser) parseLongOption(token string, pushed, argv []string, idx int, params map[string]any) ([]string, int, error) {
	name := token[2:]
	if before, value, found := strings.Cut(name, "="); found {
		name = before
		pushed = append(pushed, value)
	}
	return p.parseOption(name, pushed, argv, idx, params)
}

func (p *OptionParser) parseShortOption(token string, pushed, argv []string, idx int, params map[string]any) ([]string, int, error) {
	key := token[1:]
	if len(key) > 1 {
		// "-abc" is "-a -c -b" in CakePHP's array_unshift order: pushing
		// key[1], key[2], ... onto the LIFO stack pops them in reverse order
		// without copying the remaining tokens.
		for i := 1; i < len(key); i++ {
			pushed = append(pushed, "-"+key[i:i+1])
		}
		key = key[:1]
	}
	name, ok := p.shortOptions[key]
	if !ok {
		var suggestions []string
		for _, short := range p.shortsByOption() {
			suggestions = append(suggestions, fmt.Sprintf("%s (short for `--%s`)", short, p.shortOptions[short]))
		}
		return nil, idx, &MissingOptionError{Requested: key, Short: true, Suggestions: suggestions}
	}
	return p.parseOption(name, pushed, argv, idx, params)
}

// shortsByOption returns the short letters ordered by the names of their
// options, CakePHP's asort of the short option map.
func (p *OptionParser) shortsByOption() []string {
	shorts := sortedKeys(p.shortOptions)
	slices.SortStableFunc(shorts, func(a, b string) int {
		return strings.Compare(p.shortOptions[a], p.shortOptions[b])
	})
	return shorts
}

func (p *OptionParser) parseOption(name string, pushed, argv []string, idx int, params map[string]any) ([]string, int, error) {
	option, ok := p.options[name]
	if !ok {
		return nil, idx, &MissingOptionError{Requested: name, Suggestions: sortedKeys(p.options)}
	}
	next := ""
	hasNext := false
	if n := len(pushed); n > 0 {
		next, hasNext = pushed[n-1], true
	} else if idx < len(argv) {
		next, hasNext = argv[idx], true
	}
	var value any
	var text string
	switch {
	case !option.IsBoolean() && hasNext && next != "" && !p.optionExists(next):
		if len(pushed) > 0 {
			pushed = pushed[:len(pushed)-1]
		} else {
			idx++
		}
		value, text = next, next
	case option.IsBoolean():
		value, text = true, "1"
	default:
		value, text = option.DefaultValue(), option.DefaultValue()
	}
	if err := option.ValidChoice(text); err != nil {
		return nil, idx, err
	}
	if !option.AcceptsMultiple() {
		params[name] = value
		return pushed, idx, nil
	}
	values := []string{text}
	if !option.IsBoolean() && option.Separator() != "" {
		values = strings.Split(text, option.Separator())
	}
	prev, _ := params[name].([]string)
	params[name] = append(prev, values...)
	return pushed, idx, nil
}

// isNegativeNumber reports whether token is a negative number ("-5",
// "-1.5") to be read as a positional argument. CakePHP reads it as short
// options and fails; gocake follows Python's argparse instead: unless the
// parser defines a short option that is a digit, a negative number is a
// value, so `cake stock receive SKU -5` works without "--".
func (p *OptionParser) isNegativeNumber(token string) bool {
	if !negativeNumber.MatchString(token) {
		return false
	}
	for short := range p.shortOptions {
		if short >= "0" && short <= "9" {
			return false
		}
	}
	return true
}

var negativeNumber = regexp.MustCompile(`^-(\d+(\.\d*)?|\.\d+)$`)

func (p *OptionParser) optionExists(token string) bool {
	if name, ok := strings.CutPrefix(token, "--"); ok {
		_, exists := p.options[name]
		return exists
	}
	if strings.HasPrefix(token, "-") && len(token) > 1 {
		_, exists := p.shortOptions[token[1:2]]
		return exists
	}
	return false
}

func (p *OptionParser) parseArg(token string, args []any) ([]any, error) {
	if len(p.args) == 0 {
		return append(args, token), nil
	}
	next := len(args)
	arg, ok := p.args[next]
	if !ok {
		return nil, consoleError("received too many arguments. Got `%d` (or more) but only `%d` arguments are defined.",
			next+1, len(p.args))
	}
	if err := arg.ValidChoice(token); err != nil {
		return nil, err
	}
	if arg.Separator() != "" {
		return append(args, strings.Split(token, arg.Separator())), nil
	}
	return append(args, token), nil
}
