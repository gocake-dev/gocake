package console

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// mustPanic runs f and returns the error it panicked with.
func mustPanic(t *testing.T, f func()) (err error) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("no panic")
		}
		var ok bool
		if err, ok = r.(error); !ok {
			t.Fatalf("panicked with %v, want an error", r)
		}
	}()
	f()
	return nil
}

// parse runs Parse without a prompter and fails the test on an error.
func parse(t *testing.T, p *OptionParser, argv ...string) (map[string]any, []any) {
	t.Helper()
	params, args, err := p.Parse(argv, nil)
	if err != nil {
		t.Fatalf("Parse(%q): %v", argv, err)
	}
	return params, args
}

func wantParams(t *testing.T, got, want map[string]any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("options = %#v, want %#v", got, want)
	}
}

// Ports: Console/ConsoleOptionParserTest::testDescription, Console/ConsoleOptionParserTest::testEpilog, Console/ConsoleOptionParserTest::testCreateFactory, Console/ConsoleOptionParserTest::testCommandInflection
//
// The texts around the help accept several lines, and the command name is
// normalised the way CakePHP names commands.
func TestOptionParserTexts(t *testing.T) {
	p := NewOptionParser("test", false)
	if p.SetDescription("A test") != p || p.Description() != "A test" {
		t.Errorf("Description() = %q", p.Description())
	}
	p.SetDescription("A test", "something")
	if p.Description() != "A test\nsomething" {
		t.Errorf("Description() = %q", p.Description())
	}
	if p.SetEpilog("A test") != p || p.Epilog() != "A test" {
		t.Errorf("Epilog() = %q", p.Epilog())
	}
	p.SetEpilog("A test", "something")
	if p.Epilog() != "A test\nsomething" {
		t.Errorf("Epilog() = %q", p.Epilog())
	}
	if got := NewOptionParser("factory", false).Command(); got != "factory" {
		t.Errorf("Command() = %q", got)
	}
	if got := NewOptionParser("CommandLine", true).Command(); got != "command_line" {
		t.Errorf("Command() = %q", got)
	}
}

// Ports: Console/ConsoleOptionParserTest::testAddOptionReturnSelf, Console/ConsoleOptionParserTest::testRemoveOption, Console/ConsoleOptionParserTest::testRemoveOptionAlsoClearsShort, Console/ConsoleOptionParserTest::testAddOptions
//
// Removing an option frees its short letter, so a command can redefine an
// inherited option.
func TestOptionParserAddRemoveOptions(t *testing.T) {
	p := NewOptionParser("test", false)
	if p.AddOption(OptionConfig{Name: "test"}) != p {
		t.Fatal("AddOption does not return the parser")
	}
	if p.RemoveOption("test").RemoveOption("help") != p || len(p.Options()) != 0 {
		t.Fatalf("Options() = %v", p.Options())
	}

	p = NewOptionParser("test", false)
	p.AddOption(OptionConfig{Name: "test", Short: "t"}).RemoveOption("test").RemoveOption("help").
		AddOption(OptionConfig{Name: "test", Short: "t"})
	params, _ := parse(t, p, "-t", "x")
	wantParams(t, params, map[string]any{"test": "x"})

	p = NewOptionParser("something", false)
	if p.AddOptions(OptionConfig{Name: "name", Help: "The name"}, OptionConfig{Name: "other", Help: "The other arg"}) != p {
		t.Fatal("AddOptions does not return the parser")
	}
	if len(p.Options()) != 3 {
		t.Fatalf("Options() has %d entries, want 3", len(p.Options()))
	}
}

// Ports: Console/ConsoleOptionParserTest::testAddOptionLong, Console/ConsoleOptionParserTest::testAddOptionZero, Console/ConsoleOptionParserTest::testAddOptionObject, Console/ConsoleOptionParserTest::testAddOptionLongEquals, Console/ConsoleOptionParserTest::testAddOptionShort
//
// The spellings --name value, --name=value and -n value are the same, and
// "0" is a value, not a missing one.
func TestOptionParserOptionSpellings(t *testing.T) {
	p := NewOptionParser("test", false).AddOption(OptionConfig{Name: "test", Short: "t"})
	for _, argv := range [][]string{{"--test", "value"}, {"--test=value"}, {"-t", "value"}} {
		params, _ := parse(t, p, argv...)
		wantParams(t, params, map[string]any{"test": "value", "help": false})
	}

	p = NewOptionParser("test", false).AddOption(OptionConfig{Name: "count"})
	params, _ := parse(t, p, "--count", "0")
	wantParams(t, params, map[string]any{"count": "0", "help": false})

	o, err := NewInputOption(OptionConfig{Name: "test", Short: "t"})
	if err != nil {
		t.Fatal(err)
	}
	p = NewOptionParser("test", false).AddInputOption(o)
	params, _ = parse(t, p, "--test=value")
	wantParams(t, params, map[string]any{"test": "value", "help": false})
}

// Ports: Console/ConsoleOptionParserTest::testAddOptionDefault, Console/ConsoleOptionParserTest::testAddOptionRequiredDefaultValue, Console/ConsoleOptionParserTest::testAddOptionRequiredMissing
//
// A default fills in an absent option and an option given without a value;
// a required option without a default must be given.
func TestOptionParserDefaults(t *testing.T) {
	p := NewOptionParser("test", false).
		AddOption(OptionConfig{Name: "test", Default: "default value"}).
		AddOption(OptionConfig{Name: "no-default"})
	params, _ := parse(t, p, "--test")
	wantParams(t, params, map[string]any{"test": "default value", "help": false})

	p = NewOptionParser("test", false).AddOption(OptionConfig{Name: "test", Default: "default value"})
	params, _ = parse(t, p)
	wantParams(t, params, map[string]any{"test": "default value", "help": false})

	p = NewOptionParser("test", false).
		AddOption(OptionConfig{Name: "test", Default: "default value", Required: true}).
		AddOption(OptionConfig{Name: "no-default", Required: true})
	params, _ = parse(t, p, "--test", "--no-default", "value")
	wantParams(t, params, map[string]any{"test": "default value", "no-default": "value", "help": false})
	params, _ = parse(t, p, "--no-default", "value")
	wantParams(t, params, map[string]any{"test": "default value", "no-default": "value", "help": false})

	_, _, err := p.Parse([]string{"--test"}, nil)
	if !errors.Is(err, ErrConsole) || ErrorMessage(err) != "Missing required option. The `no-default` option is required and has no default value." {
		t.Errorf("missing required option: err = %v (message %q)", err, ErrorMessage(err))
	}
}

// Ports: Console/ConsoleOptionParserTest::testAddOptionShortConflict, Console/ConsoleOptionParserTest::testAddOptionShortOneLetter, Console/ConsoleOptionParserTest::testAddOptionWithPromptAndDefault, Console/ConsoleOptionParserTest::testPositionalArgRequiredAfterOptional
//
// Inconsistent definitions are programming errors in the command and panic
// when the parser is built, like the flag package's redefinitions.
func TestOptionParserInvalidDefinitions(t *testing.T) {
	err := mustPanic(t, func() {
		NewOptionParser("test", false).AddOption(OptionConfig{Name: "test", Short: "t"}).
			AddOption(OptionConfig{Name: "other", Short: "t"})
	})
	if !errors.Is(err, ErrInvalidDefinition) || !strings.Contains(err.Error(), "short option `t` is already defined for option `test`.") {
		t.Errorf("short conflict: %v", err)
	}

	err = mustPanic(t, func() { NewOptionParser("test", false).AddOption(OptionConfig{Name: "test", Short: "te"}) })
	wantConsoleError(t, err, "short options must be one letter")

	err = mustPanic(t, func() {
		NewOptionParser("test", false).AddOption(OptionConfig{Name: "color", Prompt: "What is your favorite?", Default: "blue"})
	})
	wantConsoleError(t, err, "you cannot set both `prompt` and `default`")

	err = mustPanic(t, func() {
		NewOptionParser("test", true).AddArgument(ArgumentConfig{Name: "name"}).
			AddArgument(ArgumentConfig{Name: "other", Required: true})
	})
	if !errors.Is(err, ErrInvalidDefinition) || !strings.Contains(err.Error(), "a required argument cannot follow an optional one") {
		t.Errorf("required after optional: %v", err)
	}
}

// Ports: Console/ConsoleOptionParserTest::testAddOptionBoolean, Console/ConsoleOptionParserTest::testAddOptionMultipleShort, Console/ConsoleOptionParserTest::testOptionWithBooleanParam
//
// A boolean option never swallows the next word, absent means false, and
// short flags can be bundled as -otf.
func TestOptionParserBooleans(t *testing.T) {
	p := NewOptionParser("test", false).AddOption(OptionConfig{Name: "test", Boolean: true})
	params, args := parse(t, p, "--test", "value")
	wantParams(t, params, map[string]any{"test": true, "help": false})
	if !reflect.DeepEqual(args, []any{"value"}) {
		t.Errorf("args = %v", args)
	}
	params, args = parse(t, p, "value")
	wantParams(t, params, map[string]any{"test": false, "help": false})
	if !reflect.DeepEqual(args, []any{"value"}) {
		t.Errorf("args = %v", args)
	}

	p = NewOptionParser("test", false).
		AddOption(OptionConfig{Name: "test", Short: "t", Boolean: true}).
		AddOption(OptionConfig{Name: "file", Short: "f", Boolean: true}).
		AddOption(OptionConfig{Name: "output", Short: "o", Boolean: true})
	want := map[string]any{"file": true, "test": true, "output": true, "help": false}
	params, _ = parse(t, p, "-o", "-t", "-f")
	wantParams(t, params, want)
	params, _ = parse(t, p, "-otf")
	wantParams(t, params, want)

	p = NewOptionParser("test", false).
		AddOption(OptionConfig{Name: "no-commit", Boolean: true}).
		AddOption(OptionConfig{Name: "table", Short: "t"})
	params, args = parse(t, p, "--table", "posts", "--no-commit", "arg1", "arg2")
	wantParams(t, params, map[string]any{"table": "posts", "no-commit": true, "help": false})
	if !reflect.DeepEqual(args, []any{"arg1", "arg2"}) {
		t.Errorf("args = %v", args)
	}
}

// Ports: Console/ConsoleOptionParserTest::testAddOptionMultipleOptions, Console/ConsoleOptionParserTest::testOptionWithValueStartingWithMinus
//
// An option followed by another option takes its default instead of eating
// the option; a value starting with "-" that is not an option is a value.
func TestOptionParserValuesAndOptions(t *testing.T) {
	p := NewOptionParser("test", false).
		AddOption(OptionConfig{Name: "test"}).
		AddOption(OptionConfig{Name: "connection"}).
		AddOption(OptionConfig{Name: "table", Short: "t", Default: "1"})
	params, _ := parse(t, p, "--test", "value", "-t", "--connection", "postgres")
	wantParams(t, params, map[string]any{"test": "value", "table": "1", "connection": "postgres", "help": false})

	p = NewOptionParser("test", false).AddOption(OptionConfig{Name: "name"}).AddOption(OptionConfig{Name: "age"})
	params, _ = parse(t, p, "--name", "-foo", "--age", "old")
	wantParams(t, params, map[string]any{"name": "-foo", "age": "old", "help": false})
}

// Ports: Console/ConsoleOptionParserTest::testAddOptionWithMultipleShort, Console/ConsoleOptionParserTest::testAddOptionWithMultiple, Console/ConsoleOptionParserTest::testAddOptionMultipleOptionsWithMultiple
//
// An option that accepts several values collects every occurrence, long or
// short, in order.
func TestOptionParserMultiple(t *testing.T) {
	p := NewOptionParser("test", false).AddOption(OptionConfig{Name: "source", Short: "s", Multiple: true})
	for _, argv := range [][]string{{"-s", "mysql", "-s", "postgres"}, {"--source", "mysql", "-s", "postgres"}} {
		params, _ := parse(t, p, argv...)
		wantParams(t, params, map[string]any{"source": []string{"mysql", "postgres"}, "help": false})
	}

	p = NewOptionParser("test", false).
		AddOption(OptionConfig{Name: "source", Multiple: true}).
		AddOption(OptionConfig{Name: "name"}).
		AddOption(OptionConfig{Name: "export", Boolean: true})
	params, _ := parse(t, p, "--export", "--source", "mysql", "--name", "annual-report", "--source", "postgres")
	wantParams(t, params, map[string]any{"export": true, "source": []string{"mysql", "postgres"},
		"name": "annual-report", "help": false})
}

// Ports: Console/ConsoleOptionParserTest::testParseOptionWithMultiplesDefaultSeparator, Console/ConsoleOptionParserTest::testParseOptionWithMultiplesCustomSeparator, Console/ConsoleOptionParserTest::testParseOptionWithMultiplesMixed
//
// A separator splits each occurrence of a multiple option; without one the
// value stays whole even when it contains commas.
func TestOptionParserMultipleSeparators(t *testing.T) {
	p := NewOptionParser("test", false).AddOption(OptionConfig{Name: "colors", Multiple: true,
		Choices: []string{"blue,red", "yellow,green"}})
	params, _ := parse(t, p, "--colors", "blue,red")
	wantParams(t, params, map[string]any{"colors": []string{"blue,red"}, "help": false})

	p = NewOptionParser("test", false).AddOption(OptionConfig{Name: "colors", Multiple: true,
		Choices: []string{"1st,choice", "2nd,choice", "3rd,choice"}, Separator: ";"})
	params, _ = parse(t, p, "--colors", "2nd,choice;3rd,choice")
	wantParams(t, params, map[string]any{"colors": []string{"2nd,choice", "3rd,choice"}, "help": false})

	p = NewOptionParser("test", false).AddOption(OptionConfig{Name: "colors", Multiple: true, Separator: ",",
		Choices: []string{"red", "blue", "green", "yellow", "purple"}})
	params, _ = parse(t, p, "--colors", "green,purple", "--colors", "red")
	wantParams(t, params, map[string]any{"colors": []string{"green", "purple", "red"}, "help": false})
}

// Ports: Console/ConsoleOptionParserTest::testOptionThatDoesNotExist, Console/ConsoleOptionParserTest::testShortOptionThatDoesNotExist, Console/ConsoleOptionParserTest::testOptionWithChoices
//
// A mistyped option is an error that suggests what was probably meant, and
// a value outside the choices is refused.
func TestOptionParserUnknownOptions(t *testing.T) {
	p := NewOptionParser("test", false).AddOption(OptionConfig{Name: "no-commit", Boolean: true})
	_, _, err := p.Parse([]string{"--he", "other"}, nil)
	var missing *MissingOptionError
	if !errors.As(err, &missing) || !errors.Is(err, ErrConsole) {
		t.Fatalf("error = %v, want a MissingOptionError", err)
	}
	want := "Unknown option `he`.\nDid you mean: `help`?\n\nOther valid choices:\n\n- help"
	if !strings.Contains(missing.FullMessage(), want) {
		t.Errorf("FullMessage() = %q", missing.FullMessage())
	}

	p = NewOptionParser("test", false).
		AddOption(OptionConfig{Name: "no-commit", Boolean: true, Short: "n"}).
		AddOption(OptionConfig{Name: "construct", Boolean: true}).
		AddOption(OptionConfig{Name: "clear", Boolean: true, Short: "c"})
	_, _, err = p.Parse([]string{"-f"}, nil)
	if !errors.As(err, &missing) || !strings.Contains(missing.FullMessage(), "Unknown short option `f`.") {
		t.Fatalf("error = %v", err)
	}
	// Short suggestions are ordered by option name: clear, help, no-commit.
	wantSuggestions := []string{"c (short for `--clear`)", "h (short for `--help`)", "n (short for `--no-commit`)"}
	if !reflect.DeepEqual(missing.Suggestions, wantSuggestions) {
		t.Errorf("Suggestions = %q", missing.Suggestions)
	}

	p = NewOptionParser("test", false).AddOption(OptionConfig{Name: "name", Choices: []string{"mark", "jose"}})
	params, _ := parse(t, p, "--name", "mark")
	wantParams(t, params, map[string]any{"name": "mark", "help": false})
	_, _, err = p.Parse([]string{"--name", "jimmy"}, nil)
	wantConsoleError(t, err, "`jimmy` is not a valid value for `--name`")
}

// Ports: Console/ConsoleOptionParserTest::testAddArgument, Console/ConsoleOptionParserTest::testAddArgumentWithDefault, Console/ConsoleOptionParserTest::testAddArgumentDuplicate, Console/ConsoleOptionParserTest::testAddArgumentObject, Console/ConsoleOptionParserTest::testAddArgumentDefaultObject, Console/ConsoleOptionParserTest::testAddArguments
//
// Arguments are defined in order, from configurations or ready definitions.
func TestOptionParserAddArguments(t *testing.T) {
	p := NewOptionParser("test", false)
	if p.AddArgument(ArgumentConfig{Name: "name", Help: "An argument", Default: "foo"}) != p {
		t.Fatal("AddArgument does not return the parser")
	}
	if got := p.Arguments()[0].DefaultValue(); got != "foo" {
		t.Errorf("DefaultValue() = %q", got)
	}

	p = NewOptionParser("test", false).
		AddArgument(ArgumentConfig{Name: "first", Help: "An argument", Choices: []string{"1", "2"}}).
		AddArgument(ArgumentConfig{Name: "second", Help: "An argument", Choices: []string{"1", "2"}})
	if got := p.ArgumentNames(); !reflect.DeepEqual(got, []string{"first", "second"}) {
		t.Errorf("ArgumentNames() = %v", got)
	}

	a, _ := NewInputArgument(ArgumentConfig{Name: "test"})
	p = NewOptionParser("test", false).AddInputArgument(a)
	if len(p.Arguments()) != 1 || p.Arguments()[0].Name() != "test" {
		t.Errorf("Arguments() = %v", p.Arguments())
	}
	a, _ = NewInputArgument(ArgumentConfig{Name: "test", Default: "foo"})
	p = NewOptionParser("test", false).AddInputArgument(a)
	if len(p.Arguments()) != 1 || p.Arguments()[0].DefaultValue() != "foo" {
		t.Errorf("Arguments() = %v", p.Arguments())
	}

	p = NewOptionParser("test", false)
	if p.AddArguments(ArgumentConfig{Name: "name", Help: "The name"}, ArgumentConfig{Name: "other", Help: "The other arg"}) != p {
		t.Fatal("AddArguments does not return the parser")
	}
	if len(p.Arguments()) != 2 {
		t.Errorf("Arguments() has %d entries", len(p.Arguments()))
	}
}

// Ports: Console/ConsoleOptionParserTest::testAddArgumentOutOfOrder, Console/ConsoleOptionParserTest::testPositionalArgOverwrite
//
// An argument can be placed at an explicit position, which replaces what is
// there.
func TestOptionParserArgumentPositions(t *testing.T) {
	p := NewOptionParser("test", false).
		AddArgumentAt(1, ArgumentConfig{Name: "name", Help: "first argument"}).
		AddArgumentAt(2, ArgumentConfig{Name: "bag", Help: "second argument"}).
		AddArgumentAt(0, ArgumentConfig{Name: "other", Help: "Zeroth argument"})
	if got := p.ArgumentNames(); !reflect.DeepEqual(got, []string{"other", "name", "bag"}) {
		t.Errorf("ArgumentNames() = %v", got)
	}

	p = NewOptionParser("test", false).
		AddArgument(ArgumentConfig{Name: "name", Help: "An argument"}).
		AddArgumentAt(0, ArgumentConfig{Name: "other"})
	if len(p.Arguments()) != 1 {
		t.Errorf("Arguments() = %v, want the first replaced", p.ArgumentNames())
	}
}

// Ports: Console/ConsoleOptionParserTest::testParseArgumentTooMany, Console/ConsoleOptionParserTest::testParseArgumentTooManyErrorMessage, Console/ConsoleOptionParserTest::testParseArgumentZero, Console/ConsoleOptionParserTest::testPositionalArgNotEnough
//
// A command that defines its arguments refuses extra ones and missing
// required ones; a command that defines none accepts any.
func TestOptionParserArgumentCounts(t *testing.T) {
	p := NewOptionParser("test", false).
		AddArgument(ArgumentConfig{Name: "name", Help: "An argument"}).
		AddArgument(ArgumentConfig{Name: "other"})
	_, args := parse(t, p, "one", "two")
	if !reflect.DeepEqual(args, []any{"one", "two"}) {
		t.Errorf("args = %v", args)
	}
	_, _, err := p.Parse([]string{"one", "two", "three"}, nil)
	wantConsoleError(t, err, "received too many arguments")

	p = NewOptionParser("test", false).AddArgument(ArgumentConfig{Name: "name", Help: "An argument"})
	_, _, err = p.Parse([]string{"one", "two", "three"}, nil)
	if !errors.Is(err, ErrConsole) || ErrorMessage(err) != "Received too many arguments. Got `2` (or more) but only `1` arguments are defined." {
		t.Errorf("too many arguments: err = %v (message %q)", err, ErrorMessage(err))
	}

	_, args = parse(t, NewOptionParser("test", false), "one", "two", "0", "after", "zero")
	if !reflect.DeepEqual(args, []any{"one", "two", "0", "after", "zero"}) {
		t.Errorf("args = %v", args)
	}

	p = NewOptionParser("test", false).
		AddArgument(ArgumentConfig{Name: "name", Required: true}).
		AddArgument(ArgumentConfig{Name: "other", Required: true})
	_, _, err = p.Parse([]string{"one"}, nil)
	if !errors.Is(err, ErrConsole) || ErrorMessage(err) != "Missing required argument. The `other` argument is required." {
		t.Errorf("missing required argument: err = %v (message %q)", err, ErrorMessage(err))
	}
}

// Ports: Console/ConsoleOptionParserTest::testParseArgumentWithSeparator, Console/ConsoleOptionParserTest::testPositionalArgWithChoices, Console/ConsoleOptionParserTest::testPositionalArgumentWithDefault
//
// Argument values are checked against their choices, split by their
// separator and defaulted when absent.
func TestOptionParserArgumentValues(t *testing.T) {
	p := NewOptionParser("test", false).AddArgument(ArgumentConfig{Name: "colors", Separator: ",",
		Choices: []string{"red", "blue", "green"}})
	_, args := parse(t, p, "blue,red")
	if !reflect.DeepEqual(args, []any{[]string{"blue", "red"}}) {
		t.Errorf("args = %#v", args)
	}

	p = NewOptionParser("test", false).
		AddArgument(ArgumentConfig{Name: "name", Choices: []string{"mark", "jose"}}).
		AddArgument(ArgumentConfig{Name: "alias", Choices: []string{"cowboy", "samurai"}}).
		AddArgument(ArgumentConfig{Name: "weapon", Choices: []string{"gun", "sword"}})
	_, args = parse(t, p, "mark", "samurai", "sword")
	if !reflect.DeepEqual(args, []any{"mark", "samurai", "sword"}) {
		t.Errorf("args = %v", args)
	}
	_, _, err := p.Parse([]string{"jose", "coder"}, nil)
	wantConsoleError(t, err, "`coder` is not a valid value for `alias`")

	p = NewOptionParser("test", false).AddArgument(ArgumentConfig{Name: "name", Help: "An argument", Default: "foo"})
	if _, args = parse(t, p, "bar"); !reflect.DeepEqual(args, []any{"bar"}) {
		t.Errorf("args = %v", args)
	}
	if _, args = parse(t, p); !reflect.DeepEqual(args, []any{"foo"}) {
		t.Errorf("args = %v", args)
	}
}

// Ports: Console/ConsoleOptionParserTest::testParseArgumentsDoubleDash, Console/ConsoleOptionParserTest::testParseArgumentsOptionsDoubleDash
//
// "--" lets a user pass arguments that look like options.
func TestOptionParserDoubleDash(t *testing.T) {
	_, args := parse(t, NewOptionParser("test", true), "one", "two", "--", "-h", "--help", "--test=value")
	if !reflect.DeepEqual(args, []any{"one", "two", "-h", "--help", "--test=value"}) {
		t.Errorf("args = %v", args)
	}

	p := NewOptionParser("test", false).AddOption(OptionConfig{Name: "test"})
	params, args := parse(t, p, "--test=value", "--", "--test")
	wantParams(t, params, map[string]any{"test": "value", "help": false})
	if !reflect.DeepEqual(args, []any{"--test"}) {
		t.Errorf("args = %v", args)
	}
	params, args = parse(t, p, "--", "--test")
	wantParams(t, params, map[string]any{"help": false})
	if !reflect.DeepEqual(args, []any{"--test"}) {
		t.Errorf("args = %v", args)
	}
}

// Ports: Console/ConsoleOptionParserTest::testHelpNoExceptionForRequiredArgumentsWhenGettingHelp, Console/ConsoleOptionParserTest::testHelpNoExceptionForRequiredOptionsWhenGettingHelp, Console/ConsoleOptionParserTest::testAddOptionWithPromptNoIo
//
// Asking for help must work even when the command line is otherwise
// incomplete; a prompt without a way to ask is an error, not a hang.
func TestOptionParserHelpAndPrompts(t *testing.T) {
	p := NewOptionParser("mycommand", false).
		AddOption(OptionConfig{Name: "test", Help: "A test option."}).
		AddArgument(ArgumentConfig{Name: "model", Help: "The model to make.", Required: true})
	if params, _ := parse(t, p, "--help"); params["help"] != true {
		t.Errorf("help = %v", params["help"])
	}
	p = NewOptionParser("mycommand", false).
		AddOption(OptionConfig{Name: "test", Help: "A test option."}).
		AddOption(OptionConfig{Name: "model", Help: "The model to make.", Required: true})
	if params, _ := parse(t, p, "--help"); params["help"] != true {
		t.Errorf("help = %v", params["help"])
	}

	p = NewOptionParser("test", false).AddOption(OptionConfig{Name: "color", Prompt: "What is your favorite?"})
	_, _, err := p.Parse(nil, nil)
	wantConsoleError(t, err, "cannot use interactive option prompts without a ConsoleIo instance")
}

// scriptedPrompter answers prompts from a list, recording the questions.
type scriptedPrompter struct {
	answers []string
	asked   []string
}

func (s *scriptedPrompter) Ask(prompt, _ string) (string, error) {
	s.asked = append(s.asked, prompt)
	a := s.answers[0]
	s.answers = s.answers[1:]
	return a, nil
}

func (s *scriptedPrompter) AskChoice(prompt string, choices []string, def string) (string, error) {
	s.asked = append(s.asked, prompt+" ("+strings.Join(choices, "/")+")")
	return s.Ask(prompt, def)
}

// An option with a prompt is asked for only when it was not given, with its
// choices when it has them.
func TestOptionParserPromptsThroughPrompter(t *testing.T) {
	p := NewOptionParser("test", false).AddOption(OptionConfig{Name: "color", Required: true,
		Prompt: "What is your favorite?", Choices: []string{"red", "green", "blue"}})
	io := &scriptedPrompter{answers: []string{"red"}}
	params, _, err := p.Parse(nil, io)
	if err != nil {
		t.Fatal(err)
	}
	wantParams(t, params, map[string]any{"color": "red", "help": false})
	if !reflect.DeepEqual(io.asked, []string{"What is your favorite? (red/green/blue)", "What is your favorite?"}) {
		t.Errorf("asked = %q", io.asked)
	}

	io = &scriptedPrompter{}
	params, _, err = p.Parse([]string{"--color", "blue"}, io)
	if err != nil || len(io.asked) != 0 {
		t.Fatalf("Parse = %v, asked %q", err, io.asked)
	}
	wantParams(t, params, map[string]any{"color": "blue", "help": false})
}

// Ports: Console/ConsoleOptionParserTest::testBuildFromArray, Console/ConsoleOptionParserTest::testToArray, Console/ConsoleOptionParserTest::testMerge
//
// Parsers can be built from data, read back as data, and merged, which is how
// a command extends the options it inherits.
func TestOptionParserSpecs(t *testing.T) {
	spec := ParserSpec{
		Command: "test",
		Arguments: []ArgumentConfig{
			{Name: "name", Help: "The name", Default: "foo"},
			{Name: "other", Help: "The other arg"},
		},
		Options: []OptionConfig{
			{Name: "name", Help: "The name"},
			{Name: "other", Help: "The other arg"},
		},
		Description: "description text",
		Epilog:      "epilog text",
	}
	p := BuildFromSpec(spec, true)
	if p.Description() != "description text" || p.Epilog() != "epilog text" {
		t.Errorf("texts = %q, %q", p.Description(), p.Epilog())
	}
	for _, name := range []string{"name", "other"} {
		if _, ok := p.Option(name); !ok {
			t.Errorf("option %q missing", name)
		}
	}
	if len(p.Arguments()) != 2 {
		t.Errorf("Arguments() = %v", p.ArgumentNames())
	}

	got := p.ToSpec()
	if got.Description != spec.Description || got.Epilog != spec.Epilog || !reflect.DeepEqual(got.Arguments, spec.Arguments) {
		t.Errorf("ToSpec() = %+v", got)
	}
	var names []string
	for _, o := range got.Options {
		names = append(names, o.Name)
	}
	if !reflect.DeepEqual(names, []string{"help", "name", "other", "quiet", "verbose"}) {
		t.Errorf("ToSpec() options = %v", names)
	}

	p = NewOptionParser("test", true).
		AddOption(OptionConfig{Name: "test", Short: "t", Boolean: true}).
		AddArgument(ArgumentConfig{Name: "one", Required: true, Choices: []string{"a", "b"}}).
		AddArgument(ArgumentConfig{Name: "two", Required: true})
	two := NewOptionParser("test", true).
		AddOption(OptionConfig{Name: "file", Short: "f", Boolean: true}).
		AddOption(OptionConfig{Name: "output", Short: "o", Boolean: true}).
		AddArgument(ArgumentConfig{Name: "one", Required: true, Choices: []string{"a", "b"}})
	merged := p.Merge(two.ToSpec()).ToSpec()
	names = nil
	for _, o := range merged.Options {
		names = append(names, o.Name)
	}
	if !reflect.DeepEqual(names, []string{"file", "help", "output", "quiet", "test", "verbose"}) {
		t.Errorf("merged options = %v", names)
	}
	if len(merged.Arguments) != 2 {
		t.Errorf("merged arguments = %v", merged.Arguments)
	}
}

// Parsing hostile command lines returns errors, never panics.
func TestOptionParserOddTokens(t *testing.T) {
	p := NewOptionParser("test", true).AddOption(OptionConfig{Name: "name"})
	for _, argv := range [][]string{{"-"}, {"--"}, {"---"}, {"--="}, {"--name="}, {"-\xff"}, {"--name", "-"}} {
		_, _, err := p.Parse(argv, nil)
		if err != nil && !errors.Is(err, ErrConsole) {
			t.Errorf("Parse(%q) = %v", argv, err)
		}
	}
}

// A negative number is a positional argument, so a command can take a
// signed quantity without "--" (`cake stock receive SKU -5`). CakePHP reads
// "-5" as the short option 5 and fails; gocake follows argparse and does
// so only when the parser defines a digit as a short option.
func TestOptionParserNegativeNumberArguments(t *testing.T) {
	p := NewOptionParser("test", false).
		AddArgument(ArgumentConfig{Name: "quantity", Required: true}).
		AddOption(OptionConfig{Name: "note", Short: "n"})
	for _, n := range []string{"-5", "-1.5", "-.5", "-10."} {
		params, args := parse(t, p, n, "-n", "-3")
		if !reflect.DeepEqual(args, []any{n}) {
			t.Fatalf("Parse(%q) arguments = %#v, want [%q]", n, args, n)
		}
		wantParams(t, params, map[string]any{"note": "-3", "help": false})
	}
	for _, token := range []string{"-5x", "-", "-x5"} {
		if _, _, err := p.Parse([]string{token}, nil); err == nil {
			t.Fatalf("Parse(%q) should read short options and fail", token)
		}
	}

	digits := NewOptionParser("test", false).
		AddArgument(ArgumentConfig{Name: "quantity"}).
		AddOption(OptionConfig{Name: "five", Short: "5", Boolean: true})
	params, args := parse(t, digits, "-5")
	if len(args) != 0 || params["five"] != true {
		t.Fatalf("with a digit short option, -5 is that option: params %#v, args %#v", params, args)
	}
}
