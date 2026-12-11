package console_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/console"
)

// A collection filled at once holds every command given.
//
// Ports: Console/CommandCollectionTest::testConstructor
func TestCommandCollectionAddMany(t *testing.T) {
	c := console.NewCommandCollection().AddMany(map[string]console.Command{
		"sample": &demoCommand{},
		"routes": &emptyCommand{},
	})
	if !c.Has("routes") || !c.Has("sample") {
		t.Error("a command is missing")
	}
	if c.Len() != 2 {
		t.Errorf("Len() = %d", c.Len())
	}
	if got := c.Keys(); !reflect.DeepEqual(got, []string{"routes", "sample"}) {
		t.Errorf("Keys() = %q, want name order", got)
	}
}

// Get returns exactly the command that was added under the name.
//
// Ports: Console/CommandCollectionTest::testAdd, Console/CommandCollectionTest::testAddCommand, Console/CommandCollectionTest::testAddInstance, Console/CommandCollectionTest::testHas, Console/CommandCollectionTest::testGet
func TestCommandCollectionAdd(t *testing.T) {
	c := console.NewCommandCollection()
	routes := &emptyCommand{}
	demo := &demoCommand{}
	if c.Add("routes", routes) != c {
		t.Error("Add does not return the collection")
	}
	c.Add("ex", demo)
	if !c.Has("routes") || !c.Has("ex") {
		t.Error("Has() is false for an added command")
	}
	if got, err := c.Get("routes"); err != nil || got != routes {
		t.Errorf("Get(routes) = %v, %v", got, err)
	}
	if got, err := c.Get("ex"); err != nil || got != demo {
		t.Errorf("Get(ex) = %v, %v", got, err)
	}
}

// Adding a name twice keeps the later command, so an application can
// override a framework command.
//
// Ports: Console/CommandCollectionTest::testAddReplace
func TestCommandCollectionAddReplace(t *testing.T) {
	c := console.NewCommandCollection()
	sample := &demoCommand{}
	c.Add("routes", &emptyCommand{})
	if c.Add("routes", sample) != c {
		t.Error("Add does not return the collection")
	}
	if got, err := c.Get("routes"); err != nil || got != sample {
		t.Errorf("Get(routes) = %v, %v", got, err)
	}
	if c.Len() != 1 {
		t.Errorf("Len() = %d", c.Len())
	}
}

// Names are one to three words, because the runner matches at most three
// words of the command line against them.
//
// Ports: Console/CommandCollectionTest::testAddCommandInvalidName
func TestCommandCollectionAddInvalidName(t *testing.T) {
	for _, name := range []string{"", " spaced", "spaced ", "one two three four", "two  spaces", "tab\there", "nbsp here", "bad\xffutf8"} {
		mustPanicWith(t, console.ErrInvalidDefinition, "the command name `"+name+"` is invalid.", func() {
			console.NewCommandCollection().Add(name, &demoCommand{})
		})
	}
	for _, name := range []string{"one", "one two", "one two three", "migrations.migrate"} {
		if !console.NewCommandCollection().Add(name, &demoCommand{}).Has(name) {
			t.Errorf("valid name %q not added", name)
		}
	}
	mustPanicWith(t, console.ErrInvalidDefinition, "the command `nil` is nil", func() {
		console.NewCommandCollection().Add("nil", nil)
	})
}

// Removing is safe whether or not the command exists.
//
// Ports: Console/CommandCollectionTest::testRemove, Console/CommandCollectionTest::testRemoveUnknown
func TestCommandCollectionRemove(t *testing.T) {
	c := console.NewCommandCollection()
	c.Add("routes", &emptyCommand{}).Add("other", &emptyCommand{})
	if c.Remove("routes") != c {
		t.Error("Remove does not return the collection")
	}
	if c.Has("routes") {
		t.Error("routes was not removed")
	}
	if got := c.Keys(); !reflect.DeepEqual(got, []string{"other"}) {
		t.Errorf("Keys() = %q", got)
	}
	if c.Remove("nope") != c || c.Has("nope") || c.Len() != 1 {
		t.Error("removing an unknown command changed the collection")
	}
}

// Replace renames a command, or swaps it for another.
//
// Ports: Console/CommandCollectionTest::testReplace, Console/CommandCollectionTest::testReplaceInstance
func TestCommandCollectionReplace(t *testing.T) {
	c := console.NewCommandCollection()
	routes := &emptyCommand{}
	c.Add("routes", routes)
	c.Replace("routes", "routing", routes)
	if c.Has("routes") || !c.Has("routing") {
		t.Errorf("Keys() = %q", c.Keys())
	}
	if got, err := c.Get("routing"); err != nil || got != routes {
		t.Errorf("Get(routing) = %v, %v", got, err)
	}
}

// Replace checks the new name as Add does.
//
// Ports: Console/CommandCollectionTest::testReplaceCommandInvalidName
func TestCommandCollectionReplaceInvalidName(t *testing.T) {
	mustPanicWith(t, console.ErrInvalidDefinition, "the command name ` spaced` is invalid.", func() {
		console.NewCommandCollection().Replace("routes", " spaced", &emptyCommand{})
	})
}

// An unknown name typed at the terminal is an error, not a panic.
//
// Ports: Console/CommandCollectionTest::testGetInvalid
func TestCommandCollectionGetInvalid(t *testing.T) {
	_, err := console.NewCommandCollection().Get("invalid")
	if !errors.Is(err, console.ErrUnknownCommand) {
		t.Fatalf("Get(invalid) error = %v", err)
	}
	if want := "unknown command: the `invalid` is not a known command name"; err.Error() != want {
		t.Errorf("error = %q, want %q", err, want)
	}
}

// Iteration yields every command under its name, in the order added, which
// is the order help lists them.
//
// Ports: Console/CommandCollectionTest::testGetIterator, Console/CommandCollectionTest::testKeys
func TestCommandCollectionIteration(t *testing.T) {
	demo, sample, dang := &demoCommand{}, &demoCommand{}, &emptyCommand{}
	c := console.NewCommandCollection()
	c.Add("demo", demo).Add("demo sample", sample).Add("dang", dang)
	if got := c.Keys(); !reflect.DeepEqual(got, []string{"demo", "demo sample", "dang"}) {
		t.Errorf("Keys() = %q", got)
	}
	var names []string
	var commands []console.Command
	for name, cmd := range c.All() {
		names = append(names, name)
		commands = append(commands, cmd)
	}
	if !reflect.DeepEqual(names, c.Keys()) {
		t.Errorf("All() names = %q", names)
	}
	want := []console.Command{demo, sample, dang}
	if len(commands) != len(want) {
		t.Fatalf("All() yielded %d commands", len(commands))
	}
	for i := range want {
		if commands[i] != want[i] {
			t.Errorf("All() command %d is not the one added", i)
		}
	}
	for name := range c.All() {
		if name != "demo" {
			t.Errorf("break did not stop the iteration at %q", name)
		}
		break
	}
}
