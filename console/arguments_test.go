package console

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// wantConsoleError fails unless err wraps ErrConsole and contains msg.
func wantConsoleError(t *testing.T, err error, msg string) {
	t.Helper()
	if !errors.Is(err, ErrConsole) {
		t.Fatalf("error = %v, want one wrapping ErrConsole", err)
	}
	if !strings.Contains(err.Error(), msg) {
		t.Fatalf("error = %q, want it to contain %q", err, msg)
	}
}

// Ports: Console/ArgumentsTest::testGetArguments, Console/ArgumentsTest::testGetArgumentAt, Console/ArgumentsTest::testHasArgumentAt
//
// Commands read positional arguments by position; a position past the end is
// absent, not an error, so optional arguments need no special handling.
func TestArgumentsByPosition(t *testing.T) {
	values := []any{"big", "brown", "bear"}
	args := NewArguments(values, nil, nil)
	if !reflect.DeepEqual(args.Arguments(), values) {
		t.Fatalf("Arguments() = %v", args.Arguments())
	}
	for i, want := range []string{"big", "brown", "bear", ""} {
		got, err := args.ArgumentAt(i)
		if err != nil || got != want {
			t.Errorf("ArgumentAt(%d) = %q, %v; want %q", i, got, err, want)
		}
	}
	for i, want := range map[int]bool{0: true, 1: true, 3: false, -1: false} {
		if got := args.HasArgumentAt(i); got != want {
			t.Errorf("HasArgumentAt(%d) = %v", i, got)
		}
	}
}

// Ports: Console/ArgumentsTest::testGetArgumentAtNotString, Console/ArgumentsTest::testGetArrayArgumentAt, Console/ArgumentsTest::testGetArrayArgumentAtNotArray
//
// A separated argument is a list; reading it with the wrong getter is an
// error that names the right one.
func TestArrayArgumentsByPosition(t *testing.T) {
	args := NewArguments([]any{[]string{"one", "two"}, []string{}}, nil, nil)
	_, err := args.ArgumentAt(0)
	wantConsoleError(t, err, "argument at index `0` is not of type `string`, use `ArrayArgumentAt()` instead")

	for i, want := range [][]string{{"one", "two"}, {}, nil} {
		got, err := args.ArrayArgumentAt(i)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("ArrayArgumentAt(%d) = %v, %v; want %v", i, got, err, want)
		}
	}

	_, err = NewArguments([]any{"one two"}, nil, nil).ArrayArgumentAt(0)
	wantConsoleError(t, err, "argument at index `0` is not of type `array`, use `ArgumentAt()` instead")
}

// Ports: Console/ArgumentsTest::testHasArgument, Console/ArgumentsTest::testGetArgument, Console/ArgumentsTest::testGetArgumentMissing, Console/ArgumentsTest::testGetArgumentInvalid, Console/ArgumentsTest::testGetArgumentNotString
//
// Arguments are read by the names the command defined; a name it did not
// define is a mistake in the command (often an option name) and is reported.
func TestArgumentsByName(t *testing.T) {
	names := []string{"size", "color", "species", "odd"}
	args := NewArguments([]any{"big", "brown", "bear"}, nil, names)
	for name, want := range map[string]bool{"size": true, "color": true, "odd": false, "undefined": false} {
		if got := args.HasArgument(name); got != want {
			t.Errorf("HasArgument(%q) = %v", name, got)
		}
	}
	for name, want := range map[string]string{"size": "big", "color": "brown", "odd": ""} {
		got, err := args.Argument(name)
		if err != nil || got != want {
			t.Errorf("Argument(%q) = %q, %v; want %q", name, got, err, want)
		}
	}

	empty := NewArguments(nil, nil, []string{"size", "color"})
	for _, name := range []string{"size", "color"} {
		if got, err := empty.Argument(name); err != nil || got != "" {
			t.Errorf("Argument(%q) without values = %q, %v", name, got, err)
		}
	}

	_, err := NewArguments(nil, nil, []string{"size"}).Argument("color")
	wantConsoleError(t, err, "argument `color` is not defined on this Command. Could this be an option maybe?")

	_, err = NewArguments([]any{[]string{"one", "two"}}, nil, []string{"types"}).Argument("types")
	wantConsoleError(t, err, "argument `types` is not of type `string`, use `ArrayArgument()` instead")
}

// Ports: Console/ArgumentsTest::testGetArrayArgument, Console/ArgumentsTest::testGetArrayArgumentInvalid, Console/ArgumentsTest::testGetArrayArgumentInvalidType
//
// List arguments by name follow the same rules as string arguments.
func TestArrayArgumentsByName(t *testing.T) {
	args := NewArguments([]any{[]string{"one", "two", "three"}}, nil, []string{"types", "odd"})
	got, err := args.ArrayArgument("types")
	if err != nil || !reflect.DeepEqual(got, []string{"one", "two", "three"}) {
		t.Fatalf("ArrayArgument(types) = %v, %v", got, err)
	}
	if got, err := args.ArrayArgument("odd"); err != nil || got != nil {
		t.Fatalf("ArrayArgument(odd) = %v, %v", got, err)
	}

	_, err = NewArguments([]any{"XS"}, nil, []string{"size"}).ArrayArgument("colors")
	wantConsoleError(t, err, "argument `colors` is not defined on this Command. Could this be an option maybe?")

	_, err = NewArguments([]any{"one type"}, nil, []string{"types"}).ArrayArgument("types")
	wantConsoleError(t, err, "argument `types` is not of type `array`, use `Argument()` instead")
}

// Ports: Console/ArgumentsTest::testGetOptions, Console/ArgumentsTest::testHasOption, Console/ArgumentsTest::testGetOption, Console/ArgumentsTest::testGetOptionInvalidType
//
// An option that was given with an empty or false value still counts as
// present; only an undefined one is absent.
func TestOptions(t *testing.T) {
	options := map[string]any{"verbose": true, "off": false, "zero": "0", "empty": ""}
	args := NewArguments(nil, options, nil)
	if !reflect.DeepEqual(args.Options(), options) {
		t.Fatalf("Options() = %v", args.Options())
	}
	for _, name := range []string{"verbose", "off", "empty", "zero"} {
		if !args.HasOption(name) {
			t.Errorf("HasOption(%q) = false", name)
		}
	}
	if args.HasOption("undef") {
		t.Error("HasOption(undef) = true")
	}
	// gocake reads boolean options with BooleanOption (see specs/console.md).
	if v, err := args.BooleanOption("verbose"); err != nil || !v {
		t.Errorf("BooleanOption(verbose) = %v, %v", v, err)
	}
	if v, err := args.BooleanOption("off"); err != nil || v {
		t.Errorf("BooleanOption(off) = %v, %v", v, err)
	}
	for name, want := range map[string]string{"empty": "", "zero": "0", "undef": ""} {
		if got, err := args.Option(name); err != nil || got != want {
			t.Errorf("Option(%q) = %q, %v", name, got, err)
		}
	}
	_, err := args.Option("verbose")
	wantConsoleError(t, err, "option `verbose` is not of type `string`, use `BooleanOption()` instead")

	_, err = NewArguments(nil, map[string]any{"list": []string{"1", "2"}}, nil).Option("list")
	wantConsoleError(t, err, "cannot get multiple values for option `list`, use `ArrayOption()` instead")
}

// Ports: Console/ArgumentsTest::testGetBooleanOption, Console/ArgumentsTest::testGetOptionBooleanInvalidType, Console/ArgumentsTest::testGetArrayOption, Console/ArgumentsTest::testGetArrayOptionInvalidType
//
// Typed option getters refuse a value of the wrong kind instead of guessing.
func TestTypedOptions(t *testing.T) {
	args := NewArguments(nil, map[string]any{
		"verbose":    true,
		"list":       []string{"1", "2"},
		"types":      []string{"one", "two", "three"},
		"connection": "test",
	}, nil)
	if v, err := args.BooleanOption("verbose"); err != nil || !v {
		t.Errorf("BooleanOption(verbose) = %v, %v", v, err)
	}
	if v, err := args.BooleanOption("missing"); err != nil || v {
		t.Errorf("BooleanOption(missing) = %v, %v", v, err)
	}
	_, err := args.BooleanOption("list")
	wantConsoleError(t, err, "option `list` is not of type `bool`")

	if v, err := args.ArrayOption("types"); err != nil || !reflect.DeepEqual(v, []string{"one", "two", "three"}) {
		t.Errorf("ArrayOption(types) = %v, %v", v, err)
	}
	if v, err := args.ArrayOption("missing"); err != nil || v != nil {
		t.Errorf("ArrayOption(missing) = %v, %v", v, err)
	}
	_, err = args.ArrayOption("connection")
	wantConsoleError(t, err, "option `connection` is not of type `array`")
}
