package orm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/validation"
)

// Supported CustomFieldDef.Type values.
const (
	CustomFieldString  = "string"
	CustomFieldText    = "text"
	CustomFieldInt     = "int"
	CustomFieldDecimal = "decimal"
	CustomFieldBool    = "bool"
	CustomFieldDate    = "date"
	CustomFieldSelect  = "select"
)

// DefaultCustomFieldsColumn is the default JSON/JSONB column name managed by
// CustomFieldsBehavior.
const DefaultCustomFieldsColumn = "custom_fields"

// CustomFieldDef declares one custom attribute stored inside an entity's JSON
// custom_fields column.
type CustomFieldDef struct {
	Key       string
	Label     string
	Type      string // "string", "text", "int", "decimal", "bool", "date", "select"
	Required  bool
	Options   []string
	Default   any
	MaxLength int
}

// DisplayLabel returns d.Label when non-empty, otherwise a humanized form of d.Key.
func (d CustomFieldDef) DisplayLabel() string {
	if d.Label != "" {
		return d.Label
	}
	return utility.Humanize(d.Key, "_")
}

// EffectiveType returns d.Type when non-empty, defaulting to CustomFieldString.
func (d CustomFieldDef) EffectiveType() string {
	if d.Type == "" {
		return CustomFieldString
	}
	return d.Type
}

// CustomFieldRegistry stores custom field definitions grouped by table alias
// or table name so plugins and applications can register custom attributes
// without forking core entity structs or database tables. It is safe for
// concurrent use.
type CustomFieldRegistry struct {
	mu     sync.RWMutex
	fields map[string][]CustomFieldDef
}

// NewCustomFieldRegistry returns an empty CustomFieldRegistry.
func NewCustomFieldRegistry() *CustomFieldRegistry {
	return &CustomFieldRegistry{fields: map[string][]CustomFieldDef{}}
}

// Register adds or updates custom field definitions for scope (typically a
// table alias like "Leads" or table name like "leads") and returns r for
// chaining. Re-registering an existing Key updates that definition in place.
func (r *CustomFieldRegistry) Register(scope string, defs ...CustomFieldDef) *CustomFieldRegistry {
	if r == nil || scope == "" || len(defs) == 0 {
		return r
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fields == nil {
		r.fields = map[string][]CustomFieldDef{}
	}
	list := r.fields[scope]
	for _, def := range defs {
		if def.Key == "" {
			continue
		}
		cp := def
		cp.Options = slices.Clone(def.Options)
		idx := slices.IndexFunc(list, func(existing CustomFieldDef) bool {
			return existing.Key == cp.Key
		})
		if idx >= 0 {
			list[idx] = cp
		} else {
			list = append(list, cp)
		}
	}
	r.fields[scope] = list
	return r
}

// Fields returns a copy of all custom field definitions registered for scope.
func (r *CustomFieldRegistry) Fields(scope string) []CustomFieldDef {
	if r == nil || scope == "" {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	src := r.fields[scope]
	if len(src) == 0 {
		return nil
	}
	out := make([]CustomFieldDef, len(src))
	for i, d := range src {
		d.Options = slices.Clone(d.Options)
		out[i] = d
	}
	return out
}

// Field looks up one custom field definition by scope and key.
func (r *CustomFieldRegistry) Field(scope, key string) (CustomFieldDef, bool) {
	if r == nil || scope == "" || key == "" {
		return CustomFieldDef{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, d := range r.fields[scope] {
		if d.Key == key {
			d.Options = slices.Clone(d.Options)
			return d, true
		}
	}
	return CustomFieldDef{}, false
}

// Remove deletes the custom field with key from scope and returns r.
func (r *CustomFieldRegistry) Remove(scope, key string) *CustomFieldRegistry {
	if r == nil || scope == "" || key == "" {
		return r
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	list := r.fields[scope]
	idx := slices.IndexFunc(list, func(d CustomFieldDef) bool { return d.Key == key })
	if idx >= 0 {
		r.fields[scope] = append(list[:idx], list[idx+1:]...)
	}
	return r
}

// CustomFieldsBehavior validates, coerces, applies defaults to, and normalizes
// a JSON/JSONB custom_fields column on Model.beforeSave. Field-level errors are
// attached to the entity under "<column>.<key>" (for example
// "custom_fields.industry") so HTML forms and JSON APIs surface them cleanly.
type CustomFieldsBehavior struct {
	// Column is the entity/table JSON column name (default "custom_fields").
	Column string
	// Fields are static custom field definitions attached directly to this behavior.
	Fields []CustomFieldDef
	// Registry optionally supplies custom fields by table alias or table name.
	Registry *CustomFieldRegistry
	// FieldsFunc optionally resolves custom field definitions dynamically (for
	// example, per-tenant database-defined fields).
	FieldsFunc func(ctx context.Context) ([]CustomFieldDef, error)
	// AllowUnknown keeps keys not listed in the active definitions. When false
	// (default), unknown keys are rejected with a validation error unless
	// StripUnknown is true.
	AllowUnknown bool
	// StripUnknown silently removes unknown keys when AllowUnknown is false
	// instead of rejecting them with a validation error.
	StripUnknown bool

	table AnyTable
}

// ColumnName returns the configured JSON column name (defaulting to
// DefaultCustomFieldsColumn).
func (b *CustomFieldsBehavior) ColumnName() string {
	if b != nil && b.Column != "" {
		return b.Column
	}
	return DefaultCustomFieldsColumn
}

// InitializeBehavior records the table this behavior is attached to.
func (b *CustomFieldsBehavior) InitializeBehavior(table AnyTable) error {
	b.table = table
	return nil
}

// Definitions returns the merged custom field definitions from Fields,
// Registry (checked by table alias then table name), and FieldsFunc.
func (b *CustomFieldsBehavior) Definitions(ctx context.Context) ([]CustomFieldDef, error) {
	if b == nil {
		return nil, nil
	}
	var merged []CustomFieldDef
	add := func(defs []CustomFieldDef) {
		for _, d := range defs {
			if d.Key == "" {
				continue
			}
			cp := d
			cp.Options = slices.Clone(d.Options)
			idx := slices.IndexFunc(merged, func(existing CustomFieldDef) bool {
				return existing.Key == cp.Key
			})
			if idx >= 0 {
				merged[idx] = cp
			} else {
				merged = append(merged, cp)
			}
		}
	}

	add(b.Fields)
	if b.Registry != nil && b.table != nil {
		if defs := b.Registry.Fields(b.table.Alias()); len(defs) > 0 {
			add(defs)
		}
		if tn := b.table.TableName(); tn != "" && tn != b.table.Alias() {
			if defs := b.Registry.Fields(tn); len(defs) > 0 {
				add(defs)
			}
		}
	}
	if b.FieldsFunc != nil {
		defs, err := b.FieldsFunc(ctx)
		if err != nil {
			return nil, err
		}
		add(defs)
	}
	return merged, nil
}

// BeforeSave validates and normalizes the entity's custom fields column before
// persistence. Validation errors are attached to entity under
// "<column>.<key>" and stop the save so Table.Save returns (false, nil).
func (b *CustomFieldsBehavior) BeforeSave(ctx context.Context, ev *event.Event, entity any, isNew bool) error {
	errs, err := b.ValidateAndNormalize(ctx, entity, isNew)
	if err != nil {
		return err
	}
	if len(errs) > 0 {
		if h, ok := entity.(ErrorHolder); ok {
			h.SetErrors(errs, false)
		}
		ev.SetResult(false)
		ev.StopPropagation()
	}
	return nil
}

// ValidateAndNormalize parses entity's custom fields column, applies defaults
// for new entities, validates and coerces registered fields, handles unknown
// keys, and writes the normalized JSON back onto entity when valid.
func (b *CustomFieldsBehavior) ValidateAndNormalize(ctx context.Context, entity any, isNew bool) (validation.Errors, error) {
	col := b.ColumnName()
	rawVal, ok := ColumnValue(entity, col)
	if !ok {
		return nil, nil
	}
	defs, err := b.Definitions(ctx)
	if err != nil {
		return nil, err
	}

	rawBytes, err := extractCustomFieldJSON(rawVal)
	if err != nil {
		return validation.Errors{
			col: {{Rule: "json", Message: "Custom fields must be a valid JSON object."}},
		}, nil
	}

	input := map[string]any{}
	if len(rawBytes) > 0 {
		dec := json.NewDecoder(bytes.NewReader(rawBytes))
		dec.UseNumber()
		if err := dec.Decode(&input); err != nil || input == nil {
			return validation.Errors{
				col: {{Rule: "json", Message: "Custom fields must be a valid JSON object."}},
			}, nil
		}
	}

	errs := validation.Errors{}
	addErr := func(field, rule, msg string) {
		errs[field] = append(errs[field], validation.RuleError{Rule: rule, Message: msg})
	}

	normalized := make(map[string]any, len(defs))
	known := make(map[string]CustomFieldDef, len(defs))
	for _, def := range defs {
		known[def.Key] = def
		fieldPath := col + "." + def.Key

		val, present := input[def.Key]
		if !present || isEmptyCustomFieldValue(val) {
			if isNew && def.Default != nil {
				val = def.Default
			} else if def.Required {
				addErr(fieldPath, "required", fmt.Sprintf("%s is required.", def.DisplayLabel()))
				continue
			} else {
				continue
			}
		}

		coerced, rule, msg := coerceCustomFieldValue(def, val)
		if rule != "" {
			addErr(fieldPath, rule, msg)
			continue
		}
		normalized[def.Key] = coerced
	}

	for key, val := range input {
		if _, isKnown := known[key]; isKnown {
			continue
		}
		if b.AllowUnknown {
			normalized[key] = val
		} else if !b.StripUnknown {
			addErr(col+"."+key, "unknown", fmt.Sprintf("Unknown custom field %q.", key))
		}
	}

	if len(errs) > 0 {
		return errs, nil
	}

	if len(normalized) == 0 && len(rawBytes) == 0 {
		return nil, nil
	}
	encoded, err := json.Marshal(normalized)
	if err != nil {
		return nil, fmt.Errorf("orm: marshal %s: %w", col, err)
	}
	if err := SetColumnValue(entity, col, json.RawMessage(encoded)); err != nil {
		return nil, err
	}
	return nil, nil
}

// ParseCustomFields decodes an entity's JSON custom_fields column value into a
// map[string]any (returning an empty map for nil or empty JSON).
func ParseCustomFields(raw any) (map[string]any, error) {
	b, err := extractCustomFieldJSON(raw)
	if err != nil {
		return nil, err
	}
	if len(b) == 0 {
		return map[string]any{}, nil
	}
	var out map[string]any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

func extractCustomFieldJSON(raw any) ([]byte, error) {
	switch v := raw.(type) {
	case nil:
		return nil, nil
	case json.RawMessage:
		return bytes.TrimSpace(v), nil
	case *json.RawMessage:
		if v == nil {
			return nil, nil
		}
		return bytes.TrimSpace(*v), nil
	case []byte:
		return bytes.TrimSpace(v), nil
	case string:
		return bytes.TrimSpace([]byte(v)), nil
	case *string:
		if v == nil {
			return nil, nil
		}
		return bytes.TrimSpace([]byte(*v)), nil
	default:
		return nil, fmt.Errorf("unsupported custom fields column type %T", raw)
	}
}

func isEmptyCustomFieldValue(v any) bool {
	if v == nil {
		return true
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s) == ""
	}
	return false
}

func coerceCustomFieldValue(def CustomFieldDef, raw any) (any, string, string) {
	label := def.DisplayLabel()
	switch def.EffectiveType() {
	case CustomFieldString, CustomFieldText:
		s, ok := customFieldAsString(raw)
		if !ok {
			return nil, "type", fmt.Sprintf("%s must be a string.", label)
		}
		if def.Required && strings.TrimSpace(s) == "" {
			return nil, "required", fmt.Sprintf("%s is required.", label)
		}
		if def.MaxLength > 0 && utf8.RuneCountInString(s) > def.MaxLength {
			return nil, "maxLength", fmt.Sprintf("%s must be at most %d characters.", label, def.MaxLength)
		}
		return s, "", ""

	case CustomFieldInt:
		n, ok := customFieldAsInt(raw)
		if !ok {
			return nil, "integer", fmt.Sprintf("%s must be an integer.", label)
		}
		return n, "", ""

	case CustomFieldDecimal:
		num, ok := customFieldAsDecimal(raw)
		if !ok {
			return nil, "decimal", fmt.Sprintf("%s must be a decimal number.", label)
		}
		return num, "", ""

	case CustomFieldBool:
		b, ok := customFieldAsBool(raw)
		if !ok {
			return nil, "boolean", fmt.Sprintf("%s must be a boolean.", label)
		}
		return b, "", ""

	case CustomFieldDate:
		s, ok := customFieldAsString(raw)
		if !ok {
			return nil, "date", fmt.Sprintf("%s must be a date (YYYY-MM-DD).", label)
		}
		s = strings.TrimSpace(s)
		t, err := time.Parse("2006-01-02", s)
		if err != nil {
			return nil, "date", fmt.Sprintf("%s must be a valid date (YYYY-MM-DD).", label)
		}
		return t.Format("2006-01-02"), "", ""

	case CustomFieldSelect:
		s, ok := customFieldAsString(raw)
		if !ok {
			return nil, "inList", fmt.Sprintf("%s must be one of the allowed options.", label)
		}
		if !slices.Contains(def.Options, s) {
			return nil, "inList", fmt.Sprintf("%s must be one of the allowed options.", label)
		}
		return s, "", ""

	default:
		return nil, "type", fmt.Sprintf("Unsupported custom field type %q for %s.", def.Type, label)
	}
}

func customFieldAsString(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case json.Number:
		return x.String(), true
	default:
		return "", false
	}
}

func customFieldAsInt(v any) (int64, bool) {
	switch x := v.(type) {
	case int:
		return int64(x), true
	case int8:
		return int64(x), true
	case int16:
		return int64(x), true
	case int32:
		return int64(x), true
	case int64:
		return x, true
	case uint:
		if uint64(x) > math.MaxInt64 {
			return 0, false
		}
		return int64(x), true
	case uint64:
		if x > math.MaxInt64 {
			return 0, false
		}
		return int64(x), true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Trunc(x) != x || x < math.MinInt64 || x > math.MaxInt64 {
			return 0, false
		}
		return int64(x), true
	case json.Number:
		s := strings.TrimSpace(x.String())
		n, err := strconv.ParseInt(s, 10, 64)
		return n, err == nil
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, false
		}
		n, err := strconv.ParseInt(s, 10, 64)
		return n, err == nil
	default:
		return 0, false
	}
}

func customFieldAsDecimal(v any) (json.Number, bool) {
	switch x := v.(type) {
	case int:
		return json.Number(strconv.Itoa(x)), true
	case int64:
		return json.Number(strconv.FormatInt(x, 10)), true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return "", false
		}
		return json.Number(strconv.FormatFloat(x, 'f', -1, 64)), true
	case float32:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return "", false
		}
		return json.Number(strconv.FormatFloat(f, 'f', -1, 32)), true
	case json.Number:
		s := strings.TrimSpace(x.String())
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return "", false
		}
		return json.Number(s), true
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return "", false
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return "", false
		}
		return json.Number(s), true
	default:
		return "", false
	}
}

func customFieldAsBool(v any) (bool, bool) {
	switch x := v.(type) {
	case bool:
		return x, true
	case int:
		if x == 1 {
			return true, true
		}
		if x == 0 {
			return false, true
		}
		return false, false
	case int64:
		if x == 1 {
			return true, true
		}
		if x == 0 {
			return false, true
		}
		return false, false
	case float64:
		if x == 1 {
			return true, true
		}
		if x == 0 {
			return false, true
		}
		return false, false
	case json.Number:
		switch strings.TrimSpace(x.String()) {
		case "1":
			return true, true
		case "0":
			return false, true
		default:
			return false, false
		}
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "true", "1", "yes", "on":
			return true, true
		case "false", "0", "no", "off":
			return false, true
		default:
			return false, false
		}
	default:
		return false, false
	}
}
