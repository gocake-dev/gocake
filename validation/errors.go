package validation

import (
	"encoding/json"
	"strconv"
)

// RuleError is one failed rule of a field: the rule's name and its
// message. Rule is "" for a message that belongs to no named rule
// (CakePHP's list entries).
type RuleError struct {
	Rule    string
	Message string
	// Children holds the field or row errors of a nested validator.
	Children *FieldErrors
}

// FieldErrors are the failed rules of one field in the order they ran,
// CakePHP's [rule => message] array for a field.
type FieldErrors []RuleError

// Get returns the message of the rule called name.
func (f FieldErrors) Get(rule string) (string, bool) {
	for _, e := range f {
		if e.Rule == rule {
			return e.Message, true
		}
	}
	return "", false
}

// Messages returns the messages in order.
func (f FieldErrors) Messages() []string {
	out := make([]string, 0, len(f))
	for _, e := range f {
		if e.Children != nil {
			out = append(out, e.Children.Messages()...)
		} else {
			out = append(out, e.Message)
		}
	}
	return out
}

// MarshalJSON encodes the errors as CakePHP serializes a field's error
// array: an object of rule names to messages, in the order the rules
// ran. A message without a rule name is keyed by its position among
// such messages ("0", "1", ...), as a PHP list entry is.
func (f FieldErrors) MarshalJSON() ([]byte, error) {
	// A consecutive set of failing nested rows is a PHP list. Sparse
	// indexes and collections with a summary message remain keyed objects.
	list := len(f) > 0
	for i, e := range f {
		if e.Children == nil || e.Rule != strconv.Itoa(i) {
			list = false
			break
		}
	}
	if list {
		rows := make([]*FieldErrors, len(f))
		for i, e := range f {
			rows[i] = e.Children
		}
		return json.Marshal(rows)
	}
	buf := []byte{'{'}
	unnamed := 0
	for i, e := range f {
		if i > 0 {
			buf = append(buf, ',')
		}
		key := e.Rule
		if key == "" {
			key = strconv.Itoa(unnamed)
			unnamed++
		}
		k, err := json.Marshal(key)
		if err != nil {
			return nil, err
		}
		var value any = e.Message
		if e.Children != nil {
			value = e.Children
		}
		m, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		buf = append(append(append(buf, k...), ':'), m...)
	}
	return append(buf, '}'), nil
}

// Merge returns f with other merged in as PHP's `+=` of keyed messages
// does in Entity::setErrors: a named rule replaces the message of the
// rule with the same name, and every other message is appended.
func (f FieldErrors) Merge(other FieldErrors) FieldErrors {
	out := append(FieldErrors(nil), f...)
	for _, e := range other {
		replaced := false
		if e.Rule != "" {
			for i := range out {
				if out[i].Rule == e.Rule {
					out[i] = e
					replaced = true
					break
				}
			}
		}
		if !replaced {
			out = append(out, e)
		}
	}
	return out
}

// Errors are validation errors by field name.
type Errors map[string]FieldErrors

// Messages returns the first validation error message per field, suitable for
// structured JSON API error payloads.
func (e Errors) Messages() map[string]string {
	out := make(map[string]string, len(e))
	for field, fe := range e {
		if msgs := fe.Messages(); len(msgs) > 0 {
			out[field] = msgs[0]
		}
	}
	return out
}

// AllMessages returns all validation error messages per field in rule order.
func (e Errors) AllMessages() map[string][]string {
	out := make(map[string][]string, len(e))
	for field, fe := range e {
		if msgs := fe.Messages(); len(msgs) > 0 {
			out[field] = msgs
		}
	}
	return out
}
