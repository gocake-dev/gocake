package console

import "maps"

// Arguments is what a command receives: the positional arguments and the
// options of its command line, as OptionParser.Parse produced them.
//
// A positional argument is a string, or a []string when its definition has a
// separator. An option is a string, a bool (boolean options) or a []string
// (options that accept multiple values). A nil value counts as absent.
type Arguments struct {
	args     []any
	options  map[string]any
	argNames []string
}

// NewArguments wraps parsed values. argNames are the names of the positional
// arguments in order, so that Argument can look them up by name.
func NewArguments(args []any, options map[string]any, argNames []string) *Arguments {
	if options == nil {
		options = map[string]any{}
	}
	return &Arguments{args: args, options: options, argNames: argNames}
}

// Arguments returns the positional arguments.
func (a *Arguments) Arguments() []any { return a.args }

// HasArgumentAt reports whether the positional argument at index was given.
func (a *Arguments) HasArgumentAt(index int) bool {
	return index >= 0 && index < len(a.args) && a.args[index] != nil
}

// ArgumentAt returns the positional argument at index, or "" when there is
// none. A list value is an error: read it with ArrayArgumentAt.
func (a *Arguments) ArgumentAt(index int) (string, error) {
	if !a.HasArgumentAt(index) {
		return "", nil
	}
	s, ok := a.args[index].(string)
	if !ok {
		return "", consoleError("argument at index `%d` is not of type `string`, use `ArrayArgumentAt()` instead", index)
	}
	return s, nil
}

// ArrayArgumentAt returns the list argument at index, or nil when there is
// none. A string value is an error: read it with ArgumentAt.
func (a *Arguments) ArrayArgumentAt(index int) ([]string, error) {
	if !a.HasArgumentAt(index) {
		return nil, nil
	}
	l, ok := a.args[index].([]string)
	if !ok {
		return nil, consoleError("argument at index `%d` is not of type `array`, use `ArgumentAt()` instead", index)
	}
	return l, nil
}

func (a *Arguments) offset(name string) int {
	for i, n := range a.argNames {
		if n == name {
			return i
		}
	}
	return -1
}

// HasArgument reports whether the named positional argument was given.
func (a *Arguments) HasArgument(name string) bool {
	i := a.offset(name)
	return i >= 0 && a.HasArgumentAt(i)
}

func (a *Arguments) named(name string) (any, error) {
	i := a.offset(name)
	if i < 0 {
		return nil, consoleError("argument `%s` is not defined on this Command. Could this be an option maybe?", name)
	}
	if !a.HasArgumentAt(i) {
		return nil, nil
	}
	return a.args[i], nil
}

// Argument returns the named positional argument, or "" when it was not
// given. A name the command does not define is an error, as is a list value.
func (a *Arguments) Argument(name string) (string, error) {
	v, err := a.named(name)
	if err != nil || v == nil {
		return "", err
	}
	s, ok := v.(string)
	if !ok {
		return "", consoleError("argument `%s` is not of type `string`, use `ArrayArgument()` instead", name)
	}
	return s, nil
}

// ArrayArgument returns the named list argument, or nil when it was not
// given. A name the command does not define is an error, as is a string value.
func (a *Arguments) ArrayArgument(name string) ([]string, error) {
	v, err := a.named(name)
	if err != nil || v == nil {
		return nil, err
	}
	l, ok := v.([]string)
	if !ok {
		return nil, consoleError("argument `%s` is not of type `array`, use `Argument()` instead", name)
	}
	return l, nil
}

// Options returns a copy of all options.
func (a *Arguments) Options() map[string]any { return maps.Clone(a.options) }

// HasOption reports whether the option has a value.
func (a *Arguments) HasOption(name string) bool { return a.options[name] != nil }

// Option returns a string option, or "" when it has no value. A boolean or a
// list value is an error: read those with BooleanOption and ArrayOption.
func (a *Arguments) Option(name string) (string, error) {
	switch v := a.options[name].(type) {
	case nil:
		return "", nil
	case string:
		return v, nil
	case bool:
		return "", consoleError("option `%s` is not of type `string`, use `BooleanOption()` instead", name)
	default:
		return "", consoleError("cannot get multiple values for option `%s`, use `ArrayOption()` instead", name)
	}
}

// BooleanOption returns a boolean option, or false when it has no value.
func (a *Arguments) BooleanOption(name string) (bool, error) {
	switch v := a.options[name].(type) {
	case nil:
		return false, nil
	case bool:
		return v, nil
	default:
		return false, consoleError("option `%s` is not of type `bool`, use `Option()` instead", name)
	}
}

// ArrayOption returns the values of an option that accepts several, or nil
// when it has none.
func (a *Arguments) ArrayOption(name string) ([]string, error) {
	switch v := a.options[name].(type) {
	case nil:
		return nil, nil
	case []string:
		return v, nil
	default:
		return nil, consoleError("option `%s` is not of type `array`, use `Option()` instead", name)
	}
}
