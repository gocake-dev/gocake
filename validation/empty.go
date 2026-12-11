package validation

import (
	"errors"
	"net/http"
	"reflect"
	"slices"
)

// PresenceField configures one field in a group with shared presence options.
type PresenceField struct {
	Name    string
	Options []Option
}

// RequirePresenceFields applies defaults to each field before its individual options.
func (v *Validator) RequirePresenceFields(fields []PresenceField, defaults ...Option) *Validator {
	for _, field := range fields {
		v.RequirePresence(field.Name, slices.Concat(defaults, field.Options)...)
	}
	return v
}

func (v *Validator) setEmpty(field string, flags int, allow bool, opts []Option) *Validator {
	o := collect(opts)
	when := o.when
	if !allow {
		if when == nil {
			when = Never
		} else if reflect.ValueOf(when).Pointer() != reflect.ValueOf(Always).Pointer() && reflect.ValueOf(when).Pointer() != reflect.ValueOf(Never).Pointer() {
			when = not(when)
		}
	}
	return v.AllowEmptyFor(field, flags, when, o.message)
}

func isEmpty(value any, flags int) bool {
	if value == nil {
		return true
	}
	if s, ok := value.(string); ok {
		return flags&EmptyString != 0 && s == ""
	}
	if err, ok := value.(error); ok {
		return flags&EmptyFile != 0 && errors.Is(err, http.ErrMissingFile)
	}
	if flags&(EmptyArray|EmptyDate|EmptyTime) == 0 || !IsArray(value) {
		return false
	}
	if reflect.ValueOf(value).Len() == 0 {
		return true
	}
	if flags&(EmptyDate|EmptyTime) == 0 {
		return false
	}
	// Only named component maps can supply the year or hour marker.
	rv := reflect.ValueOf(value)
	if rv.Kind() != reflect.Map {
		return false
	}
	var temporal bool
	for it := rv.MapRange(); it.Next(); {
		component := it.Value().Interface()
		if component == nil {
			continue
		}
		if component != "" {
			return false
		}
		key := it.Key().Interface()
		if key == "year" && flags&EmptyDate != 0 || key == "hour" && flags&EmptyTime != 0 {
			temporal = true
		}
	}
	return temporal
}

// AllowEmptyArray configures when the array field may be empty.
func (v *Validator) AllowEmptyArray(field string, opts ...Option) *Validator {
	return v.setEmpty(field, EmptyString|EmptyArray, true, opts)
}

// NotEmptyArray configures when the array field must not be empty.
func (v *Validator) NotEmptyArray(field string, opts ...Option) *Validator {
	return v.setEmpty(field, EmptyString|EmptyArray, false, opts)
}

// AllowEmptyFile configures when the file field may be empty.
func (v *Validator) AllowEmptyFile(field string, opts ...Option) *Validator {
	return v.setEmpty(field, EmptyFile, true, opts)
}

// NotEmptyFile configures when the file field must not be empty.
func (v *Validator) NotEmptyFile(field string, opts ...Option) *Validator {
	return v.setEmpty(field, EmptyFile, false, opts)
}

// AllowEmptyDate configures when the date field may be empty.
func (v *Validator) AllowEmptyDate(field string, opts ...Option) *Validator {
	return v.setEmpty(field, EmptyString|EmptyDate, true, opts)
}

// NotEmptyDate configures when the date field must not be empty.
func (v *Validator) NotEmptyDate(field string, opts ...Option) *Validator {
	return v.setEmpty(field, EmptyString|EmptyDate, false, opts)
}

// AllowEmptyTime configures when the time field may be empty.
func (v *Validator) AllowEmptyTime(field string, opts ...Option) *Validator {
	return v.setEmpty(field, EmptyString|EmptyTime, true, opts)
}

// NotEmptyTime configures when the time field must not be empty.
func (v *Validator) NotEmptyTime(field string, opts ...Option) *Validator {
	return v.setEmpty(field, EmptyString|EmptyTime, false, opts)
}

// AllowEmptyDateTime configures when the datetime field may be empty.
func (v *Validator) AllowEmptyDateTime(field string, opts ...Option) *Validator {
	return v.setEmpty(field, EmptyString|EmptyDate|EmptyTime, true, opts)
}

// NotEmptyDateTime configures when the datetime field must not be empty.
func (v *Validator) NotEmptyDateTime(field string, opts ...Option) *Validator {
	return v.setEmpty(field, EmptyString|EmptyDate|EmptyTime, false, opts)
}
