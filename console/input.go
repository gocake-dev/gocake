package console

import (
	"fmt"
	"slices"
	"strings"
)

// ArgumentConfig defines a positional argument (CakePHP's
// ConsoleInputArgument options). An empty Default means no default and an
// empty Separator means no separator.
type ArgumentConfig struct {
	Name     string
	Help     string
	Required bool
	// Choices restricts the values; each separated value must be one of them.
	Choices []string
	Default string
	// Separator splits the value into a []string, as "red,blue" with ",".
	Separator string
}

// InputArgument is a positional argument definition.
type InputArgument struct {
	cfg ArgumentConfig
}

// NewInputArgument checks and wraps an argument definition. A separator that
// contains a space is an error.
func NewInputArgument(cfg ArgumentConfig) (*InputArgument, error) {
	if strings.Contains(cfg.Separator, " ") {
		return nil, consoleError("the argument separator must not contain spaces for `%s`", cfg.Name)
	}
	cfg.Choices = slices.Clone(cfg.Choices)
	return &InputArgument{cfg: cfg}, nil
}

// Config returns the definition.
func (a *InputArgument) Config() ArgumentConfig {
	cfg := a.cfg
	cfg.Choices = slices.Clone(cfg.Choices)
	return cfg
}

// Name is the argument's name.
func (a *InputArgument) Name() string { return a.cfg.Name }

// DefaultValue is the value used when the argument is not given.
func (a *InputArgument) DefaultValue() string { return a.cfg.Default }

// IsRequired reports whether the argument must be given.
func (a *InputArgument) IsRequired() bool { return a.cfg.Required }

// Separator splits a value into a list; "" when the argument has none.
func (a *InputArgument) Separator() string { return a.cfg.Separator }

// IsEqualTo reports whether two definitions have the same name and usage.
func (a *InputArgument) IsEqualTo(other *InputArgument) bool {
	return a.Name() == other.Name() && a.Usage() == other.Usage()
}

// Help is the argument's line in the help text, its name padded to width.
func (a *InputArgument) Help(width int) string {
	name := padRight(a.cfg.Name, width)
	optional := ""
	if !a.cfg.Required {
		optional = " <comment>(optional)</comment>"
	}
	if len(a.cfg.Choices) > 0 {
		optional += fmt.Sprintf(" <comment>(choices: %s)</comment>", strings.Join(a.cfg.Choices, "|"))
	}
	if a.cfg.Default != "" {
		optional += fmt.Sprintf(` <comment>default: "%s"</comment>`, a.cfg.Default)
	}
	if a.cfg.Separator != "" {
		optional += fmt.Sprintf(` <comment>(separator: "%s")</comment>`, a.cfg.Separator)
	}
	return name + a.cfg.Help + optional
}

// Usage is the argument as shown in a usage line: <name>, or [<name>] when
// optional, with the choices in place of the name.
func (a *InputArgument) Usage() string {
	name := a.cfg.Name
	if len(a.cfg.Choices) > 0 {
		name = strings.Join(a.cfg.Choices, "|")
	}
	name = "<" + name + ">"
	if !a.cfg.Required {
		return "[" + name + "]"
	}
	return name
}

// ValidChoice checks a value against the choices; with a separator, every
// part must be a choice.
func (a *InputArgument) ValidChoice(value string) error {
	if len(a.cfg.Choices) == 0 {
		return nil
	}
	values := []string{value}
	if truthy(value) && a.cfg.Separator != "" {
		values = strings.Split(value, a.cfg.Separator)
	}
	for _, v := range values {
		if !slices.Contains(a.cfg.Choices, v) {
			return consoleError("`%s` is not a valid value for `%s`. Please use one of `%s`",
				value, a.cfg.Name, strings.Join(a.cfg.Choices, "|"))
		}
	}
	return nil
}

// OptionConfig defines an option (CakePHP's ConsoleInputOption options).
type OptionConfig struct {
	Name string
	// Short is the one-letter alias: "v" for -v.
	Short string
	Help  string
	// Boolean options take no value: given means true, absent means false.
	Boolean bool
	// Default is the value of an absent option, and of an option given
	// without a value. For a boolean option it only appears in help output,
	// where "" and "0" mean false. An empty Default means no default.
	Default string
	// Choices restricts the values. For a boolean option the choices and
	// the value are compared as booleans ("" and "0" are false).
	Choices  []string
	Multiple bool
	Required bool
	// Prompt asks for the value interactively when it is not given.
	Prompt string
	// Separator splits each value of a Multiple option into several.
	Separator string
}

// InputOption is an option definition.
type InputOption struct {
	cfg         OptionConfig
	boolDefault bool
}

// NewInputOption checks and wraps an option definition. A short option of
// more than one byte, a separator with a space, and a Default together with a
// Prompt are errors.
func NewInputOption(cfg OptionConfig) (*InputOption, error) {
	o := &InputOption{cfg: cfg}
	o.cfg.Choices = slices.Clone(cfg.Choices)
	hasDefault := cfg.Default != ""
	if cfg.Boolean {
		o.boolDefault = truthy(cfg.Default)
		hasDefault = true
	}
	if len(cfg.Short) > 1 {
		return nil, consoleError("short option `%s` is invalid, short options must be one letter", cfg.Short)
	}
	if hasDefault && cfg.Prompt != "" {
		return nil, consoleError("you cannot set both `prompt` and `default` options. Use either a static `default` or interactive `prompt`")
	}
	if strings.Contains(cfg.Separator, " ") {
		return nil, consoleError("the option separator must not contain spaces for `%s`", cfg.Name)
	}
	return o, nil
}

// Config returns the definition.
func (o *InputOption) Config() OptionConfig {
	cfg := o.cfg
	cfg.Choices = slices.Clone(cfg.Choices)
	return cfg
}

// Name is the long name, without dashes.
func (o *InputOption) Name() string { return o.cfg.Name }

// Short is the one-letter alias, or "".
func (o *InputOption) Short() string { return o.cfg.Short }

// DefaultValue is the default of a non-boolean option ("" for none).
func (o *InputOption) DefaultValue() string {
	if o.cfg.Boolean {
		return ""
	}
	return o.cfg.Default
}

// BooleanDefault is the default of a boolean option.
func (o *InputOption) BooleanDefault() bool { return o.boolDefault }

// IsRequired reports whether the option must have a value.
func (o *InputOption) IsRequired() bool { return o.cfg.Required }

// IsBoolean reports whether the option is a flag without a value.
func (o *InputOption) IsBoolean() bool { return o.cfg.Boolean }

// AcceptsMultiple reports whether the option collects several values.
func (o *InputOption) AcceptsMultiple() bool { return o.cfg.Multiple }

// Choices are the allowed values.
func (o *InputOption) Choices() []string { return slices.Clone(o.cfg.Choices) }

// Prompt is the question asked when the option is not given.
func (o *InputOption) Prompt() string { return o.cfg.Prompt }

// Separator splits a value into several; "" when the option has none.
func (o *InputOption) Separator() string { return o.cfg.Separator }

// Help is the option's line in the help text, "--name, -s" padded to width.
func (o *InputOption) Help(width int) string {
	extra := ""
	if !o.cfg.Boolean && truthy(o.cfg.Default) {
		extra = fmt.Sprintf(" <comment>(default: %s)</comment>", o.cfg.Default)
	}
	if len(o.cfg.Choices) > 0 {
		extra += fmt.Sprintf(" <comment>(choices: %s)</comment>", strings.Join(o.cfg.Choices, "|"))
	}
	if o.cfg.Multiple && o.cfg.Separator != "" {
		extra += fmt.Sprintf(" <comment>(separator: `%s`)</comment>", o.cfg.Separator)
	}
	short := ""
	if o.cfg.Short != "" {
		short = ", -" + o.cfg.Short
	}
	name := padRight("--"+o.cfg.Name+short, width)
	required := ""
	if o.cfg.Required {
		required = " <comment>(required)</comment>"
	}
	return name + o.cfg.Help + extra + required
}

// Usage is the option as shown in a usage line: [--name default] or
// [-s choice|choice], without brackets when required.
func (o *InputOption) Usage() string {
	name := "--" + o.cfg.Name
	if o.cfg.Short != "" {
		name = "-" + o.cfg.Short
	}
	def := ""
	if !o.cfg.Boolean && o.cfg.Default != "" {
		def = " " + o.cfg.Default
	}
	if len(o.cfg.Choices) > 0 {
		def = " " + strings.Join(o.cfg.Choices, "|")
	}
	if o.cfg.Required {
		return name + def
	}
	return "[" + name + def + "]"
}

// ValidChoice checks a value against the choices; with a separator, every
// part must be a choice.
func (o *InputOption) ValidChoice(value string) error {
	if len(o.cfg.Choices) == 0 {
		return nil
	}
	values := []string{value}
	if o.cfg.Separator != "" {
		values = strings.Split(value, o.cfg.Separator)
	}
	for _, v := range values {
		if !o.isChoice(v) {
			return consoleError("`%s` is not a valid value for `--%s`. Please use one of `%s`",
				value, o.cfg.Name, strings.Join(o.cfg.Choices, "|"))
		}
	}
	return nil
}

func (o *InputOption) isChoice(v string) bool {
	if !o.cfg.Boolean {
		return slices.Contains(o.cfg.Choices, v)
	}
	b := truthy(v)
	return slices.ContainsFunc(o.cfg.Choices, func(c string) bool { return truthy(c) == b })
}

// truthy is PHP's string-to-bool conversion: "" and "0" are false.
func truthy(s string) bool { return s != "" && s != "0" }

// padRight pads s with spaces to width bytes, as PHP's str_pad does.
func padRight(s string, width int) string {
	if len(s) < width {
		return s + strings.Repeat(" ", width-len(s))
	}
	return s
}
