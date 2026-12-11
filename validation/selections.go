package validation

import (
	"math"
	"reflect"
	"regexp"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

// Range checks a number against two inclusive bounds. With either bound
// absent, CakePHP accepts any finite number.
func Range(check any, bounds ...float64) bool {
	n, ok := numberOf(check)
	if !ok {
		return false
	}
	f := n.float()
	if len(bounds) >= 2 {
		return f >= bounds[0] && f <= bounds[1]
	}
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

var naturalNumberRegexp = regexp.MustCompile(`^[1-9][0-9]*\n?\z`)

// NaturalNumber checks a positive integer written without a leading zero.
// Set allowZero to include zero itself.
func NaturalNumber(check any, allowZero ...bool) bool {
	s, ok := scalarString(check)
	if !ok {
		return false
	}
	if len(allowZero) != 0 && allowZero[0] && (s == "0" || s == "0\n") {
		return true
	}
	return naturalNumberRegexp.MatchString(s)
}

// InList compares the scalar text of the value with the text of each choice.
func InList[T any](check any, choices []T, caseInsensitive ...bool) bool {
	s, ok := scalarString(check)
	if !ok {
		return false
	}
	lower := len(caseInsensitive) != 0 && caseInsensitive[0]
	if lower {
		s = cases.Lower(language.Und).String(s)
	}
	for _, choice := range choices {
		other, valid := scalarString(choice)
		if !valid && any(choice) != nil {
			continue
		}
		if lower {
			other = cases.Lower(language.Und).String(other)
		}
		if s == other {
			return true
		}
	}
	return false
}

// MultipleOptions restricts which choices and how many selections are valid.
// Zero bounds and an empty In list impose no restriction.
type MultipleOptions struct {
	In              []any
	Min             int
	Max             int
	CaseInsensitive bool
}

// Multiple validates the nonempty values of a multiple-select field.
// Both numeric zero and the string "0" count as selections.
func Multiple(check any, options ...MultipleOptions) bool {
	var opt MultipleOptions
	if len(options) != 0 {
		opt = options[0]
	}
	values := reflect.ValueOf(check)
	selections := []any{check}
	switch values.Kind() {
	case reflect.Array, reflect.Slice:
		selections = make([]any, values.Len())
		for i := range selections {
			selections[i] = values.Index(i).Interface()
		}
	case reflect.Map:
		selections = make([]any, 0, values.Len())
		for iter := values.MapRange(); iter.Next(); {
			selections = append(selections, iter.Value().Interface())
		}
	default:
		if _, ok := scalarString(check); !ok {
			return false
		}
	}
	count := 0
	for _, val := range selections {
		v := reflect.ValueOf(val)
		switch v.Kind() {
		case reflect.Array, reflect.Slice, reflect.Map:
			if v.Len() == 0 {
				continue
			}
		}
		if isFalsy(val) && !isNumeric(val) {
			continue
		}
		count++
		if len(opt.In) > 0 && !opt.contains(val) {
			return false
		}
	}
	return count > 0 && (opt.Min == 0 || count >= opt.Min) && (opt.Max == 0 || count <= opt.Max)
}

func (opt MultipleOptions) contains(value any) bool {
	s, ok := scalarString(value)
	if !ok {
		return false
	}
	if opt.CaseInsensitive {
		s = cases.Lower(language.Und).String(s)
	}
	op := CompareSame
	if isNumeric(value) {
		op = CompareEqual
	}
	for _, choice := range opt.In {
		if opt.CaseInsensitive {
			other, ok := scalarString(choice)
			if !ok && choice != nil {
				continue
			}
			choice = cases.Lower(language.Und).String(other)
		}
		if Comparison(s, op, choice) {
			return true
		}
	}
	return false
}
