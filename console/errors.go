// Package console is gocake's port of CakePHP's Console package: parsing a
// command line into arguments and options and, as it grows, commands, their
// input and output, and the runner that dispatches `cake <command>`.
package console

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrConsole is wrapped by every error caused by the command line a user
// typed: an unknown option, a missing argument, a value outside the choices.
// It is CakePHP's ConsoleException.
var ErrConsole = errors.New("console error")

// ErrInvalidDefinition is wrapped by the panics of OptionParser's Add methods
// when a command defines its arguments or options inconsistently (a short
// option used twice, a required argument after an optional one). Like the
// standard flag package redefining a flag, that is a programming error.
var ErrInvalidDefinition = errors.New("invalid console definition")

func consoleError(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrConsole}, args...)...)
}

// MissingOptionError reports an option the parser does not know, or a
// command the runner does not know, with the known names as suggestions. It
// wraps ErrConsole.
type MissingOptionError struct {
	// Message, when set, is the message shown instead of "Unknown option
	// `x`." (the runner's "Unknown command `cake x`. ...").
	Message string
	// Requested is the option as typed, without its dashes.
	Requested string
	// Short is true for an unknown short option (-x).
	Short bool
	// Suggestions are the valid options, in the parser's order.
	Suggestions []string
}

func (e *MissingOptionError) message() string {
	if e.Message != "" {
		return e.Message
	}
	if e.Short {
		return fmt.Sprintf("unknown short option `%s`", e.Requested)
	}
	return fmt.Sprintf("unknown option `%s`", e.Requested)
}

func (e *MissingOptionError) Error() string {
	return ErrConsole.Error() + ": " + e.message()
}

// Unwrap makes errors.Is(err, ErrConsole) hold.
func (e *MissingOptionError) Unwrap() error { return ErrConsole }

// FullMessage is the text shown to the person at the terminal: the error, the
// closest valid option, and the other options that are near enough to be
// what was meant.
func (e *MissingOptionError) FullMessage() string {
	out := e.text()
	if guess := closestItem(e.Requested, e.Suggestions); guess != "" {
		out += "\nDid you mean: `" + guess + "`?"
	}
	var good []string
	for _, option := range e.Suggestions {
		if levenshtein(option, e.Requested) < 8 {
			good = append(good, "- "+option)
		}
	}
	if len(good) > 0 {
		out += "\n\nOther valid choices:\n\n" + strings.Join(good, "\n")
	}
	return out
}

// text is the message as shown at the terminal: Message as it is, or the
// parser's message with a capital letter and a full stop.
func (e *MissingOptionError) text() string {
	if e.Message != "" {
		return e.Message
	}
	msg := e.message()
	return strings.ToUpper(msg[:1]) + msg[1:] + "."
}

// ErrorMessage returns err as CakePHP shows a ConsoleException's message to
// the person at the terminal: without the "console error: " prefix and with
// a capital first letter ("Missing required argument. ..."). An unknown
// option reads "Unknown option `x`.", without the suggestions FullMessage
// adds.
func ErrorMessage(err error) string {
	var msg string
	if missing, ok := errors.AsType[*MissingOptionError](err); ok {
		msg = missing.text()
	} else {
		msg = strings.TrimPrefix(err.Error(), ErrConsole.Error()+": ")
	}
	if msg == "" {
		return msg
	}
	r, size := utf8.DecodeRuneInString(msg)
	return string(unicode.ToUpper(r)) + msg[size:]
}

// closestItem returns the first item that starts with needle, or else the
// item nearest to it by edit distance if that distance is below 4.
func closestItem(needle string, haystack []string) string {
	for _, item := range haystack {
		if strings.HasPrefix(item, needle) {
			return item
		}
	}
	best, bestScore := "", 4
	for _, item := range haystack {
		if score := levenshtein(needle, item); score < bestScore {
			best, bestScore = item, score
		}
	}
	return best
}

// levenshtein is PHP's levenshtein(): the byte-wise edit distance with unit
// costs.
func levenshtein(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// sortedKeys returns the keys of m in ascending order.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
