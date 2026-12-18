package orm

import (
	"cmp"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/validation"
)

// PersistenceFailedError is returned by the *OrFail methods and
// FindOrCreate when an entity could not be saved or deleted, CakePHP's
// PersistenceFailedException. Entity is the entity concerned (for
// SaveManyOrFail/DeleteManyOrFail the first one that failed) and Operation
// is one of "save", "saveMany", "delete", "deleteMany" or "findOrCreate".
type PersistenceFailedError struct {
	Entity    any
	Operation string
	// found lists the entity's errors when the error was made, flattened
	// as Hash::flatten does them ("field.rule: \"message\"").
	found []string
}

// AfterCommitError wraps an error returned by a Model.afterSaveCommit or
// Model.afterDeleteCommit listener. The write has already committed, so
// Save, SaveMany, Delete, DeleteMany and FindOrCreate return it alongside
// true (or the entity); callers can tell it apart from a failed write with
// errors.As.
type AfterCommitError struct {
	Event string
	Err   error
}

func (e *AfterCommitError) Error() string { return e.Err.Error() }

func (e *AfterCommitError) Unwrap() error { return e.Err }

func wrapAfterCommit(eventName string, err error) error {
	if err == nil {
		return nil
	}
	return &AfterCommitError{Event: eventName, Err: err}
}

// newPersistenceFailedError is PersistenceFailedException's constructor
// with an array message: it records the errors entity has now, its
// associated entities' included (ErrorsOf).
func newPersistenceFailedError(entity any, operation string) *PersistenceFailedError {
	var found []string
	ErrorsOf(entity).flatten("", &found)
	return &PersistenceFailedError{Entity: entity, Operation: operation, found: found}
}

// Error is CakePHP's message, "Entity <operation> failure.", lower-cased
// as gocake's errors are, followed by the entity's errors when it had
// any:
//
//	entity save failure: found the following errors (name.0: "Required", articles.0.title.0: "Bad value")
func (e *PersistenceFailedError) Error() string {
	msg := "entity " + e.Operation + " failure"
	if len(e.found) > 0 {
		msg += ": found the following errors (" + strings.Join(e.found, ", ") + ")"
	}
	return msg
}

// ValidationErrors returns the top-level field validation and application-rule
// errors recorded on e.Entity, or nil if e.Entity has none.
func (e *PersistenceFailedError) ValidationErrors() validation.Errors {
	if e == nil || e.Entity == nil {
		return nil
	}
	if tracker, ok := e.Entity.(interface{ Errors() validation.Errors }); ok {
		return tracker.Errors()
	}
	return nil
}

// StatusCode makes an unhandled save failure a client error when the
// entity has validation errors: 422 Unprocessable Entity, which the JSON
// error renderer answers with the field errors. A failure without them
// (a listener that stopped the save) stays a server error.
func (e *PersistenceFailedError) StatusCode() int {
	if len(e.ValidationErrors()) > 0 {
		return http.StatusUnprocessableEntity
	}
	return http.StatusInternalServerError
}

// HasRule reports whether field on e.Entity failed the named validation or
// application rule (for example HasRule("email", "_isUnique")).
func (e *PersistenceFailedError) HasRule(field, rule string) bool {
	errs := e.ValidationErrors()
	if errs == nil {
		return false
	}
	_, ok := errs[field].Get(rule)
	return ok
}

// flatten appends the errors as Hash::flatten writes Entity::getErrors:
// one `path: "message"` entry per message, the path joining field,
// property, index and rule names with dots (a message without a rule
// name is keyed by its position among those). Go maps have no order, so
// the entity's own fields come first, sorted by name, then its
// associations, sorted, list indexes in numeric order.
func (e EntityErrors) flatten(prefix string, out *[]string) {
	for _, field := range slices.Sorted(maps.Keys(e.Fields)) {
		flattenFieldErrors(prefix+field+".", e.Fields[field], out)
	}
	for _, name := range slices.SortedFunc(maps.Keys(e.Associated), compareKeys) {
		e.Associated[name].flatten(prefix+name+".", out)
	}
}

// flattenFieldErrors appends the messages of one field's errors, those of
// a nested validator under their rule's key.
func flattenFieldErrors(prefix string, errs validation.FieldErrors, out *[]string) {
	unnamed := 0
	for _, re := range errs {
		key := re.Rule
		if key == "" {
			key = strconv.Itoa(unnamed)
			unnamed++
		}
		if re.Children != nil {
			flattenFieldErrors(prefix+key+".", *re.Children, out)
			continue
		}
		*out = append(*out, prefix+key+`: "`+re.Message+`"`)
	}
}

// compareKeys orders property names and list indexes: indexes by number,
// names by text.
func compareKeys(a, b string) int {
	ai, aerr := strconv.Atoi(a)
	bi, berr := strconv.Atoi(b)
	if aerr == nil && berr == nil {
		return cmp.Compare(ai, bi)
	}
	return strings.Compare(a, b)
}
