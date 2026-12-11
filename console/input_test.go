package console

import (
	"reflect"
	"strings"
	"testing"
)

// Ports: Console/ConsoleInputArgumentTest::testProperties, Console/ConsoleInputArgumentTest::testNoSpaceInSeparator
//
// The definition is kept as given; a separator with a space could never
// appear inside one shell word, so it is refused.
func TestInputArgumentProperties(t *testing.T) {
	a, err := NewInputArgument(ArgumentConfig{Name: "color"})
	if err != nil || a.Name() != "color" {
		t.Fatalf("Name() = %q, %v", a.Name(), err)
	}
	a, _ = NewInputArgument(ArgumentConfig{Name: "qty", Default: "1"})
	if a.DefaultValue() != "1" {
		t.Errorf("DefaultValue() = %q", a.DefaultValue())
	}
	a, _ = NewInputArgument(ArgumentConfig{Name: "verbose", Required: true})
	if !a.IsRequired() {
		t.Error("IsRequired() = false")
	}
	for _, sep := range []string{";", `\"`} {
		a, _ = NewInputArgument(ArgumentConfig{Name: "color", Separator: sep})
		if a.Separator() != sep {
			t.Errorf("Separator() = %q, want %q", a.Separator(), sep)
		}
	}

	_, err = NewInputArgument(ArgumentConfig{Name: "colors", Choices: []string{"red", "blue"}, Default: "red", Separator: " "})
	wantConsoleError(t, err, "the argument separator must not contain spaces for `colors`")
}

// Ports: Console/ConsoleInputArgumentTest::testHelp, Console/ConsoleInputArgumentTest::testUsage, Console/ConsoleInputArgumentTest::testUsageRequired
//
// Help and usage lines tell the user what a command accepts.
func TestInputArgumentHelpAndUsage(t *testing.T) {
	a, _ := NewInputArgument(ArgumentConfig{Name: "colors", Help: "help message", Required: true,
		Choices: []string{"red", "blue"}, Default: "red", Separator: ";"})
	out := a.Help(72)
	if !strings.HasPrefix(out, "colors ") {
		t.Errorf("Help = %q", out)
	}
	for _, part := range []string{" help message ", " <comment>(choices: red|blue)</comment>",
		` <comment>default: "red"</comment>`, ` <comment>(separator: ";")</comment>`} {
		if !strings.Contains(out, part) {
			t.Errorf("Help = %q, want it to contain %q", out, part)
		}
	}

	a, _ = NewInputArgument(ArgumentConfig{Name: "color", Choices: []string{"red", "blue"}, Default: "red"})
	if got := a.Usage(); got != "[<red|blue>]" {
		t.Errorf("Usage() = %q", got)
	}
	a, _ = NewInputArgument(ArgumentConfig{Name: "color", Required: true, Choices: []string{"red", "blue"}, Default: "red"})
	if got := a.Usage(); got != "<red|blue>" {
		t.Errorf("Usage() required = %q", got)
	}
}

// Ports: Console/ConsoleInputArgumentTest::testValidChoiceEmpty, Console/ConsoleInputArgumentTest::testValidChoiceFail, Console/ConsoleInputArgumentTest::testValidChoiceSuccess, Console/ConsoleInputArgumentTest::testValidChoiceSeparatorSuccess, Console/ConsoleInputArgumentTest::testValidChoiceSeparatorFail
//
// Choices protect a command from values it cannot handle; with a separator
// every part is checked, without one the whole value must be a choice.
func TestInputArgumentValidChoice(t *testing.T) {
	a, _ := NewInputArgument(ArgumentConfig{Name: "color"})
	if err := a.ValidChoice("yellow"); err != nil {
		t.Errorf("no choices: %v", err)
	}
	a, _ = NewInputArgument(ArgumentConfig{Name: "color", Choices: []string{"red", "blue"}})
	if err := a.ValidChoice("red"); err != nil {
		t.Errorf("red: %v", err)
	}
	wantConsoleError(t, a.ValidChoice("yellow"), "`yellow` is not a valid value for `color`. Please use one of `red|blue`")

	cases := []struct {
		choices   []string
		separator string
		value     string
		ok        bool
	}{
		{[]string{"red", "blue", "green"}, "", "blue", true},
		{[]string{"blue,red", "green,yellow"}, "", "blue,red", true},
		{[]string{"red", "blue", "green"}, ";", "blue;red", true},
		{[]string{"red", "blue", "green"}, "", "blue,yellow", false},
		{[]string{"red", "blue", "green"}, ";", "blue;yellow", false},
	}
	for _, c := range cases {
		a, _ := NewInputArgument(ArgumentConfig{Name: "colors", Choices: c.choices, Separator: c.separator})
		if err := a.ValidChoice(c.value); (err == nil) != c.ok {
			t.Errorf("ValidChoice(%q) with %v/%q = %v", c.value, c.choices, c.separator, err)
		}
	}
}

// Ports: Console/ConsoleInputOptionTest::testProperties
//
// The definition is kept as given; a boolean option's default is a bool.
func TestInputOptionProperties(t *testing.T) {
	mk := func(cfg OptionConfig) *InputOption {
		t.Helper()
		o, err := NewInputOption(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	if o := mk(OptionConfig{Name: "color"}); o.Name() != "color" {
		t.Errorf("Name() = %q", o.Name())
	}
	if o := mk(OptionConfig{Name: "color", Short: "c"}); o.Short() != "c" {
		t.Errorf("Short() = %q", o.Short())
	}
	if o := mk(OptionConfig{Name: "qty", Default: "1"}); o.DefaultValue() != "1" {
		t.Errorf("DefaultValue() = %q", o.DefaultValue())
	}
	if o := mk(OptionConfig{Name: "verbose", Boolean: true, Default: "1"}); !o.BooleanDefault() {
		t.Error("BooleanDefault() = false")
	}
	if o := mk(OptionConfig{Name: "verbose", Required: true}); !o.IsRequired() {
		t.Error("IsRequired() = false")
	}
	if o := mk(OptionConfig{Name: "verbose", Boolean: true}); !o.IsBoolean() {
		t.Error("IsBoolean() = false")
	}
	if o := mk(OptionConfig{Name: "verbose", Multiple: true}); !o.AcceptsMultiple() {
		t.Error("AcceptsMultiple() = false")
	}
	if o := mk(OptionConfig{Name: "color", Choices: []string{"red", "blue"}, Multiple: true}); !reflect.DeepEqual(o.Choices(), []string{"red", "blue"}) {
		t.Errorf("Choices() = %v", o.Choices())
	}
	if o := mk(OptionConfig{Name: "color", Prompt: "color ?"}); o.Prompt() != "color ?" {
		t.Errorf("Prompt() = %q", o.Prompt())
	}
	for _, sep := range []string{";", `\"`} {
		if o := mk(OptionConfig{Name: "color", Separator: sep}); o.Separator() != sep {
			t.Errorf("Separator() = %q", o.Separator())
		}
	}
}

// Ports: Console/ConsoleInputOptionTest::testNoSpaceInSeparator, Console/ConsoleInputOptionTest::testShortOptionTooLong, Console/ConsoleInputOptionTest::testSetDefaultAndPrompt
//
// Definitions that could never parse as intended are refused when they are
// made, not when a user runs the command.
func TestInputOptionInvalid(t *testing.T) {
	_, err := NewInputOption(OptionConfig{Name: "colors", Short: "c", Default: "red",
		Choices: []string{"red", "blue"}, Multiple: true, Separator: "; "})
	wantConsoleError(t, err, "the option separator must not contain spaces for `colors`")

	_, err = NewInputOption(OptionConfig{Name: "color", Short: "col"})
	wantConsoleError(t, err, "short option `col` is invalid, short options must be one letter")

	_, err = NewInputOption(OptionConfig{Name: "color", Default: "red", Prompt: "color ?"})
	wantConsoleError(t, err, "you cannot set both `prompt` and `default` options. Use either a static `default` or interactive `prompt`")
}

// Ports: Console/ConsoleInputOptionTest::testHelp, Console/ConsoleInputOptionTest::testUsage, Console/ConsoleInputOptionTest::testUsageRequired
//
// Help and usage lines tell the user what an option accepts.
func TestInputOptionHelpAndUsage(t *testing.T) {
	o, _ := NewInputOption(OptionConfig{Name: "color", Short: "c", Help: "help message", Default: "red",
		Choices: []string{"red", "blue"}, Multiple: true, Required: true, Separator: ";"})
	out := o.Help(72)
	if !strings.HasPrefix(out, "--color, -c ") {
		t.Errorf("Help = %q", out)
	}
	for _, part := range []string{" help message <comment>(default: red)</comment>",
		" <comment>(choices: red|blue)</comment>", " <comment>(separator: `;`)</comment>"} {
		if !strings.Contains(out, part) {
			t.Errorf("Help = %q, want it to contain %q", out, part)
		}
	}
	if !strings.HasSuffix(out, " <comment>(required)</comment>") {
		t.Errorf("Help = %q", out)
	}

	o, _ = NewInputOption(OptionConfig{Name: "color", Default: "red", Choices: []string{"red", "blue"}})
	if got := o.Usage(); got != "[--color red|blue]" {
		t.Errorf("Usage() = %q", got)
	}
	o, _ = NewInputOption(OptionConfig{Name: "color", Required: true})
	if got := o.Usage(); got != "--color" {
		t.Errorf("Usage() required = %q", got)
	}
}

// Ports: Console/ConsoleInputOptionTest::testValidChoiceEmpty, Console/ConsoleInputOptionTest::testValidChoiceFail, Console/ConsoleInputOptionTest::testValidChoiceSuccess, Console/ConsoleInputOptionTest::testValidChoiceSeparatorSuccess, Console/ConsoleInputOptionTest::testValidChoiceSeparatorFail
//
// Option values are checked against the choices, part by part when there is
// a separator; a boolean option compares as booleans, so "true;false" is two
// true values.
func TestInputOptionValidChoice(t *testing.T) {
	o, _ := NewInputOption(OptionConfig{Name: "color"})
	if err := o.ValidChoice("yellow"); err != nil {
		t.Errorf("no choices: %v", err)
	}
	o, _ = NewInputOption(OptionConfig{Name: "color", Choices: []string{"red", "blue"}})
	if err := o.ValidChoice("red"); err != nil {
		t.Errorf("red: %v", err)
	}
	wantConsoleError(t, o.ValidChoice("yellow"), "`yellow` is not a valid value for `--color`. Please use one of `red|blue`")

	// The PHP fail case with integer choices [1, 0] relies on PHP's strict
	// int/string comparison; gocake's choices are strings.
	cases := []struct {
		choices   []string
		separator string
		boolean   bool
		value     string
		ok        bool
	}{
		{[]string{"red", "blue", "green"}, "", false, "blue", true},
		{[]string{"blue,red", "green,yellow"}, "", false, "blue,red", true},
		{[]string{"red", "blue", "green"}, ";", false, "blue;red", true},
		{[]string{"0", "1"}, ";", true, "1;0", true},
		{[]string{"0", "1"}, ";", true, "true;false", true},
		{[]string{"red", "blue", "green"}, "", false, "blue,yellow", false},
		{[]string{"red", "blue", "green"}, ";", false, "blue;yellow", false},
		{[]string{"1"}, ";", true, "1;0", false},
	}
	for _, c := range cases {
		o, err := NewInputOption(OptionConfig{Name: "colors", Boolean: c.boolean, Choices: c.choices,
			Multiple: true, Separator: c.separator})
		if err != nil {
			t.Fatal(err)
		}
		if err := o.ValidChoice(c.value); (err == nil) != c.ok {
			t.Errorf("ValidChoice(%q) with %v/%q = %v", c.value, c.choices, c.separator, err)
		}
	}
}
