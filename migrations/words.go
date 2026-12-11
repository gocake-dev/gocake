package migrations

import (
	"fmt"
	"regexp"
	"strings"
)

// The adapters write a column's character set, collation and identity mode
// and an index's column directions into DDL as bare words, as the plugin
// does. The plugin takes any string there; gocake refuses a value that is
// not such a word before any SQL is built (specs/migrations.md, "Where
// gocake differs").
var (
	// encodingWord is a MySQL character set name (utf8mb4, latin1).
	encodingWord = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
	// collationWord also admits the dots, hyphens and @ of PostgreSQL and
	// ICU collation names (en_US.utf8, und-x-icu, de_DE@euro).
	collationWord = regexp.MustCompile(`^[A-Za-z0-9_.@-]+$`)
	// directionWords is an index column's sort direction, with
	// PostgreSQL's NULLS FIRST/LAST (the plugin's tests use ASC NULLS FIRST).
	directionWords = regexp.MustCompile(`(?i)^(?:ASC|DESC|(?:(?:ASC|DESC) )?NULLS (?:FIRST|LAST))$`)
)

// validate checks the column's words that reach DDL unquoted.
func (c *Column) validate() error {
	if c.encoding != "" && !encodingWord.MatchString(c.encoding) {
		return fmt.Errorf("%w: column %q: invalid encoding %q", ErrInvalidArgument, c.name, c.encoding)
	}
	if c.collation != "" && !collationWord.MatchString(c.collation) {
		return fmt.Errorf("%w: column %q: invalid collation %q", ErrInvalidArgument, c.name, c.collation)
	}
	switch strings.ToUpper(c.generated) {
	case "", GeneratedAlways, GeneratedByDefault:
	default:
		return fmt.Errorf("%w: column %q: generated must be %q or %q, got %q",
			ErrInvalidArgument, c.name, GeneratedAlways, GeneratedByDefault, c.generated)
	}
	return nil
}

// validate checks the index's column directions, which reach DDL unquoted.
func (i *Index) validate() error {
	for column, direction := range i.order {
		if direction != "" && !directionWords.MatchString(direction) {
			return fmt.Errorf("%w: index on %q: column %q has order %q, want ASC or DESC (and NULLS FIRST or LAST)",
				ErrInvalidArgument, i.columns, column, direction)
		}
	}
	return nil
}
