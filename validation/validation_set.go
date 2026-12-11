package validation

import (
	"fmt"
	"iter"
	"slices"
)

// namedRule is a rule with its name, kept in the order it was added.
type namedRule struct {
	name string
	rule *Rule
}

// ValidationSet is the rules of one field together with whether the
// field must be present and may be empty, CakePHP's ValidationSet. Rules
// run in the order they were added.
type ValidationSet struct {
	rules           []namedRule
	presenceRequire When
	emptyAllowed    When
}

// NewValidationSet returns an empty set: the field is not required and
// may not be empty.
func NewValidationSet() *ValidationSet {
	return &ValidationSet{presenceRequire: Never, emptyAllowed: Never}
}

// PresenceRequired returns when the field must be present in the data.
func (s *ValidationSet) PresenceRequired() When { return s.presenceRequire }

// RequirePresence sets when the field must be present; nil is Never.
func (s *ValidationSet) RequirePresence(w When) *ValidationSet {
	if w == nil {
		w = Never
	}
	s.presenceRequire = w
	return s
}

// EmptyAllowed returns when the field may be empty.
func (s *ValidationSet) EmptyAllowed() When { return s.emptyAllowed }

// AllowEmpty sets when the field may be empty; nil is Never.
func (s *ValidationSet) AllowEmpty(w When) *ValidationSet {
	if w == nil {
		w = Never
	}
	s.emptyAllowed = w
	return s
}

// Rule returns the rule called name, or nil.
func (s *ValidationSet) Rule(name string) *Rule {
	if i := s.index(name); i >= 0 {
		return s.rules[i].rule
	}
	return nil
}

// Has reports whether the set has a rule called name.
func (s *ValidationSet) Has(name string) bool { return s.index(name) >= 0 }

// Names returns the names of the rules in order.
func (s *ValidationSet) Names() []string {
	out := make([]string, len(s.rules))
	for i, r := range s.rules {
		out[i] = r.name
	}
	return out
}

// All iterates over the rules in order, by name.
func (s *ValidationSet) All() iter.Seq2[string, *Rule] {
	return func(yield func(string, *Rule) bool) {
		for _, r := range s.rules {
			if !yield(r.name, r.rule) {
				return
			}
		}
	}
}

// Len returns the number of rules.
func (s *ValidationSet) Len() int { return len(s.rules) }

// Add appends a rule called name. A second rule with the same name, or a
// rule without a function, is a programming error and panics, as
// CakePHP's "A validation rule with the name `x` already exists" does.
func (s *ValidationSet) Add(name string, rule Rule) *ValidationSet {
	if rule.Func == nil && rule.nested == nil {
		panic(fmt.Sprintf("validation: rule %q has no function", name))
	}
	if s.Has(name) {
		panic(fmt.Sprintf("validation: a validation rule with the name `%s` already exists", name))
	}
	s.rules = append(s.rules, namedRule{name: name, rule: &rule})
	return s
}

// Remove removes the rule called name, if there is one.
func (s *ValidationSet) Remove(name string) *ValidationSet {
	if i := s.index(name); i >= 0 {
		s.rules = slices.Delete(s.rules, i, i+1)
	}
	return s
}

func (s *ValidationSet) index(name string) int {
	return slices.IndexFunc(s.rules, func(r namedRule) bool { return r.name == name })
}
