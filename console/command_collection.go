package console

import (
	"errors"
	"fmt"
	"iter"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrUnknownCommand is wrapped by the error of CommandCollection.Get for a
// name the collection does not hold.
var ErrUnknownCommand = errors.New("unknown command")

// CommandCollection maps command names ("routes", "migrations migrate") to
// commands, in the order they were added. An application fills one with its
// commands and the runner dispatches to them. It ports CakePHP's
// CommandCollection; it is not safe for concurrent use.
type CommandCollection struct {
	names    []string
	commands map[string]Command
}

// NewCommandCollection returns an empty collection.
func NewCommandCollection() *CommandCollection {
	return &CommandCollection{commands: map[string]Command{}}
}

// Add maps name to cmd, replacing a command of the same name, and returns
// the collection. A name is one to three words separated by single spaces.
// An invalid name or a nil command is a programming error and panics with
// ErrInvalidDefinition.
func (c *CommandCollection) Add(name string, cmd Command) *CommandCollection {
	if cmd == nil {
		panic(fmt.Errorf("%w: the command `%s` is nil", ErrInvalidDefinition, name))
	}
	if !validCommandName(name) {
		panic(fmt.Errorf("%w: the command name `%s` is invalid. Names can only be a maximum of three words",
			ErrInvalidDefinition, name))
	}
	if _, ok := c.commands[name]; !ok {
		c.names = append(c.names, name)
	}
	c.commands[name] = cmd
	return c
}

// AddMany adds each command of commands under its name, in name order (a Go
// map has no order of its own).
func (c *CommandCollection) AddMany(commands map[string]Command) *CommandCollection {
	for _, name := range sortedKeys(commands) {
		c.Add(name, commands[name])
	}
	return c
}

// Remove removes the command called name, if there is one.
func (c *CommandCollection) Remove(name string) *CommandCollection {
	if _, ok := c.commands[name]; ok {
		delete(c.commands, name)
		c.names = slices.DeleteFunc(c.names, func(n string) bool { return n == name })
	}
	return c
}

// Replace removes the command called oldName and adds cmd as newName.
func (c *CommandCollection) Replace(oldName, newName string, cmd Command) *CommandCollection {
	return c.Remove(oldName).Add(newName, cmd)
}

// Has reports whether the collection holds a command called name.
func (c *CommandCollection) Has(name string) bool {
	_, ok := c.commands[name]
	return ok
}

// Get returns the command called name, or an error wrapping
// ErrUnknownCommand.
func (c *CommandCollection) Get(name string) (Command, error) {
	cmd, ok := c.commands[name]
	if !ok {
		return nil, fmt.Errorf("%w: the `%s` is not a known command name", ErrUnknownCommand, name)
	}
	return cmd, nil
}

// All yields the names and commands in the order they were added.
func (c *CommandCollection) All() iter.Seq2[string, Command] {
	return func(yield func(string, Command) bool) {
		for _, name := range c.names {
			if !yield(name, c.commands[name]) {
				return
			}
		}
	}
}

// Len returns the number of commands.
func (c *CommandCollection) Len() int { return len(c.names) }

// Keys returns the command names in the order they were added.
func (c *CommandCollection) Keys() []string { return slices.Clone(c.names) }

// validCommandName reports whether name is one to three words, each of one
// or more characters that are not white space, separated by single spaces.
// It is CakePHP's /^[^\s]+(?:(?: [^\s]+){1,2})?$/ui: with the u modifier
// PCRE's \s is Unicode white space, and invalid UTF-8 never matches.
func validCommandName(name string) bool {
	if !utf8.ValidString(name) {
		return false
	}
	words := strings.Split(name, " ")
	if len(words) > 3 {
		return false
	}
	for _, word := range words {
		if word == "" || strings.IndexFunc(word, unicode.IsSpace) >= 0 {
			return false
		}
	}
	return true
}
