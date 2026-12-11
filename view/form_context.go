package view

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/form"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/utility/cakehash"
	"github.com/gocake-dev/gocake/validation"
)

// ValidContextAttributes are the schema attribute keys returned by
// FormContextInterface.Attributes, matching ContextInterface::VALID_ATTRIBUTES.
var ValidContextAttributes = []string{"length", "precision", "comment", "null", "default"}

// ValOptions configures FormContextInterface.Val.
type ValOptions struct {
	Default       any
	HasDefault    bool
	SchemaDefault *bool
}

func (o ValOptions) useSchemaDefault() bool {
	if o.SchemaDefault == nil {
		return true
	}
	return *o.SchemaDefault
}

// FormContextInterface is CakePHP's View\Form\ContextInterface, allowing
// FormHelper and widgets to read metadata, values, requiredness, max length,
// and validation errors from entities, modelless forms, arrays, or nil.
type FormContextInterface interface {
	PrimaryKey() []string
	IsPrimaryKey(field string) bool
	IsCreate() bool
	Val(field string, opts ...ValOptions) any
	IsRequired(field string) *bool
	RequiredMessage(field string) string
	MaxLength(field string) *int
	FieldNames() []string
	Type(field string) string
	Attributes(field string) map[string]any
	HasError(field string) bool
	Error(field string) []string
}

// NullContext is CakePHP's View\Form\NullContext: a no-op context used when
// FormHelper.Create is given nil.
type NullContext struct{}

// NewNullContext returns a NullContext.
func NewNullContext() *NullContext { return &NullContext{} }

func (*NullContext) PrimaryKey() []string             { return []string{} }
func (*NullContext) IsPrimaryKey(string) bool         { return false }
func (*NullContext) IsCreate() bool                   { return true }
func (*NullContext) Val(string, ...ValOptions) any    { return nil }
func (*NullContext) IsRequired(string) *bool          { return nil }
func (*NullContext) RequiredMessage(string) string    { return "" }
func (*NullContext) MaxLength(string) *int            { return nil }
func (*NullContext) FieldNames() []string             { return []string{} }
func (*NullContext) Type(string) string               { return "" }
func (*NullContext) Attributes(string) map[string]any { return map[string]any{} }
func (*NullContext) HasError(string) bool             { return false }
func (*NullContext) Error(string) []string            { return []string{} }

var _ FormContextInterface = (*NullContext)(nil)

// ArrayContext is CakePHP's View\Form\ArrayContext: a map-backed form context
// with keys "data", "schema", "required", "defaults", and "errors".
type ArrayContext struct {
	data     map[string]any
	schema   map[string]any
	required map[string]any
	defaults map[string]any
	errors   map[string]any
}

var reNumericNesting = regexp.MustCompile(`\.\d*\.`)

func stripNumericNesting(field string) string {
	return reNumericNesting.ReplaceAllString(field, ".")
}

// NewArrayContext constructs an ArrayContext from contextMap.
func NewArrayContext(contextMap map[string]any) *ArrayContext {
	ac := &ArrayContext{
		data:     map[string]any{},
		schema:   map[string]any{},
		required: map[string]any{},
		defaults: map[string]any{},
		errors:   map[string]any{},
	}
	if contextMap == nil {
		return ac
	}
	if m, ok := contextMap["data"].(map[string]any); ok {
		ac.data = m
	}
	if m, ok := contextMap["schema"].(map[string]any); ok {
		ac.schema = m
	}
	if m, ok := contextMap["required"].(map[string]any); ok {
		ac.required = m
	}
	if m, ok := contextMap["defaults"].(map[string]any); ok {
		ac.defaults = m
	}
	if m, ok := contextMap["errors"].(map[string]any); ok {
		ac.errors = m
	}
	return ac
}

// PrimaryKey returns the primary key column names defined under
// schema._constraints.
func (c *ArrayContext) PrimaryKey() []string {
	constraints, ok := c.schema["_constraints"].(map[string]any)
	if !ok {
		return []string{}
	}
	for _, raw := range constraints {
		cm, ok := raw.(map[string]any)
		if !ok || cm["type"] != "primary" {
			continue
		}
		switch cols := cm["columns"].(type) {
		case []string:
			return slices.Clone(cols)
		case string:
			return []string{cols}
		case []any:
			out := make([]string, 0, len(cols))
			for _, x := range cols {
				out = append(out, fmt.Sprint(x))
			}
			return out
		}
	}
	return []string{}
}

// IsPrimaryKey reports whether field is in PrimaryKey().
func (c *ArrayContext) IsPrimaryKey(field string) bool {
	return slices.Contains(c.PrimaryKey(), field)
}

// IsCreate returns false if any primary key column has a non-empty value in
// defaults, otherwise true.
func (c *ArrayContext) IsCreate() bool {
	for _, col := range c.PrimaryKey() {
		if v, ok := c.defaults[col]; ok && !isEmptyVal(v) {
			return false
		}
	}
	return true
}

func isEmptyVal(v any) bool {
	if v == nil {
		return true
	}
	switch x := v.(type) {
	case string:
		return x == "" || x == "0"
	case bool:
		return !x
	case int:
		return x == 0
	case int64:
		return x == 0
	case float64:
		return x == 0
	}
	return reflect.ValueOf(v).IsZero()
}

// Val returns the value for field from data, then explicit default, then
// defaults (if schemaDefault is enabled).
func (c *ArrayContext) Val(field string, opts ...ValOptions) any {
	var o ValOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	if cakehash.Check(c.data, field) {
		return cakehash.Get(c.data, field, nil)
	}
	if (o.HasDefault && o.Default != nil) || !o.useSchemaDefault() {
		return o.Default
	}
	if len(c.defaults) == 0 {
		return nil
	}
	if cakehash.Check(c.defaults, field) {
		return cakehash.Get(c.defaults, field, nil)
	}
	return cakehash.Get(c.defaults, stripNumericNesting(field), nil)
}

// IsRequired reports whether field is marked required in the required map.
func (c *ArrayContext) IsRequired(field string) *bool {
	if len(c.required) == 0 {
		return nil
	}
	var raw any
	found := false
	if cakehash.Check(c.required, field) {
		raw = cakehash.Get(c.required, field, nil)
		found = true
	} else if stripped := stripNumericNesting(field); cakehash.Check(c.required, stripped) {
		raw = cakehash.Get(c.required, stripped, nil)
		found = true
	}
	if !found || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case bool:
		return &v
	case string:
		t := v != ""
		return &t
	default:
		t := !isEmptyVal(v)
		return &t
	}
}

// RequiredMessage returns the custom or default required error message.
func (c *ArrayContext) RequiredMessage(field string) string {
	if len(c.required) == 0 {
		return ""
	}
	var raw any
	if cakehash.Check(c.required, field) {
		raw = cakehash.Get(c.required, field, nil)
	} else if stripped := stripNumericNesting(field); cakehash.Check(c.required, stripped) {
		raw = cakehash.Get(c.required, stripped, nil)
	}
	switch v := raw.(type) {
	case bool:
		if v {
			return "This field cannot be left empty"
		}
		return ""
	case string:
		return v
	default:
		return ""
	}
}

// MaxLength returns schema[field]["length"] if present.
func (c *ArrayContext) MaxLength(field string) *int {
	if len(c.schema) == 0 {
		return nil
	}
	v := cakehash.Get(c.schema, field+".length", nil)
	if n, ok := toIntPtr(v); ok {
		return n
	}
	return nil
}

func toIntPtr(v any) (*int, bool) {
	switch x := v.(type) {
	case int:
		return &x, true
	case int64:
		n := int(x)
		return &n, true
	case float64:
		n := int(x)
		return &n, true
	}
	return nil, false
}

// FieldNames returns the top-level field names of schema (excluding
// _constraints and _indexes), sorted.
func (c *ArrayContext) FieldNames() []string {
	var out []string
	for k := range c.schema {
		if k == "_constraints" || k == "_indexes" {
			continue
		}
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func (c *ArrayContext) fieldSchema(field string) map[string]any {
	if len(c.schema) == 0 {
		return nil
	}
	if m, ok := cakehash.Get(c.schema, field, nil).(map[string]any); ok {
		return m
	}
	if m, ok := cakehash.Get(c.schema, stripNumericNesting(field), nil).(map[string]any); ok {
		return m
	}
	return nil
}

// Type returns the abstract field type from schema.
func (c *ArrayContext) Type(field string) string {
	fs := c.fieldSchema(field)
	if fs == nil {
		return ""
	}
	t, _ := fs["type"].(string)
	return t
}

// Attributes returns the whitelisted schema attributes for field.
func (c *ArrayContext) Attributes(field string) map[string]any {
	fs := c.fieldSchema(field)
	if fs == nil {
		return map[string]any{}
	}
	out := map[string]any{}
	for _, k := range ValidContextAttributes {
		if v, ok := fs[k]; ok {
			out[k] = v
		}
	}
	return out
}

// HasError reports whether errors has an entry for field.
func (c *ArrayContext) HasError(field string) bool {
	if len(c.errors) == 0 {
		return false
	}
	return cakehash.Check(c.errors, field)
}

// Error returns the error messages for field.
func (c *ArrayContext) Error(field string) []string {
	if len(c.errors) == 0 {
		return []string{}
	}
	raw := cakehash.Get(c.errors, field, nil)
	return flattenErrorStrings(raw)
}

func flattenErrorStrings(v any) []string {
	switch x := v.(type) {
	case nil:
		return []string{}
	case string:
		return []string{x}
	case []string:
		return slices.Clone(x)
	case []any:
		var out []string
		for _, item := range x {
			out = append(out, flattenErrorStrings(item)...)
		}
		return out
	case map[string]string:
		var out []string
		for _, k := range slices.Sorted(maps.Keys(x)) {
			out = append(out, x[k])
		}
		return out
	case map[string]any:
		var out []string
		for _, k := range slices.Sorted(maps.Keys(x)) {
			out = append(out, flattenErrorStrings(x[k])...)
		}
		return out
	case validation.FieldErrors:
		return x.Messages()
	default:
		return []string{fmt.Sprint(x)}
	}
}

var _ FormContextInterface = (*ArrayContext)(nil)

// FormContext wraps a modelless *form.Form for FormHelper, porting
// CakePHP's View\Form\FormContext.
type FormContext struct {
	form      *form.Form
	validator string
}

// NewFormContext creates a FormContext backed by f with an optional validator
// name (defaults to form.DefaultValidator).
func NewFormContext(f *form.Form, validator ...string) *FormContext {
	v := ""
	if len(validator) > 0 {
		v = validator[0]
	}
	return &FormContext{form: f, validator: v}
}

// Form returns the underlying *form.Form.
func (c *FormContext) Form() *form.Form { return c.form }

func (c *FormContext) PrimaryKey() []string     { return []string{} }
func (c *FormContext) IsPrimaryKey(string) bool { return false }
func (c *FormContext) IsCreate() bool           { return true }

// Val reads the value from Form.Value(field), falling back to explicit default
// or schema default (when schemaDefault is true).
func (c *FormContext) Val(field string, opts ...ValOptions) any {
	var o ValOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	if c.form != nil {
		if val := c.form.Value(field); val != nil {
			return val
		}
	}
	if (o.HasDefault && o.Default != nil) || !o.useSchemaDefault() {
		return o.Default
	}
	if c.form == nil {
		return nil
	}
	f := c.form.Schema().Field(field)
	if f == nil {
		return nil
	}
	return f["default"]
}

func (c *FormContext) getValidator() *validation.Validator {
	if c.form == nil {
		return nil
	}
	v, err := c.form.Validator(context.Background(), c.validator)
	if err != nil {
		return nil
	}
	return v
}

// IsRequired checks the form's validator for field.
func (c *FormContext) IsRequired(field string) *bool {
	v := c.getValidator()
	if v == nil || !v.HasField(field) {
		return nil
	}
	if c.Type(field) != "boolean" {
		req := !v.IsEmptyAllowed(field, c.IsCreate())
		return &req
	}
	f := false
	return &f
}

// RequiredMessage returns the validator's not-empty message for field.
func (c *FormContext) RequiredMessage(field string) string {
	v := c.getValidator()
	if v == nil {
		return ""
	}
	parts := strings.Split(field, ".")
	last := parts[len(parts)-1]
	if !v.HasField(last) {
		return ""
	}
	if !v.IsEmptyAllowed(last, c.IsCreate()) {
		return v.NotEmptyMessage(last)
	}
	return ""
}

// MaxLength checks the validator's maxLength rule first, then Schema().Field(field)["length"].
func (c *FormContext) MaxLength(field string) *int {
	if v := c.getValidator(); v != nil && v.HasField(field) {
		if n, ok := validatorMaxLength(v, field); ok {
			return &n
		}
	}
	attrs := c.Attributes(field)
	if n, ok := toIntPtr(attrs["length"]); ok && *n > 0 {
		return n
	}
	return nil
}

var reMaxLenMsg = regexp.MustCompile("at most `(\\d+)` characters long")

func validatorMaxLength(v *validation.Validator, field string) (int, bool) {
	if v == nil || !v.HasField(field) {
		return 0, false
	}
	set := v.Field(field)
	for _, rule := range set.All() {
		if rule.Kind != "maxLength" {
			continue
		}
		if m := reMaxLenMsg.FindStringSubmatch(rule.Message); m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil {
				return n, true
			}
		}
		if rule.Func != nil {
			// Binary search for custom-message maxLength rules (bounded at 65536).
			ctx := &validation.Context{Field: field, NewRecord: true}
			lo, hi := 0, 65536
			if ok, _ := rule.Func(strings.Repeat("a", hi), ctx); ok {
				return 0, false
			}
			for lo < hi {
				mid := (lo + hi + 1) / 2
				if ok, _ := rule.Func(strings.Repeat("a", mid), ctx); ok {
					lo = mid
				} else {
					hi = mid - 1
				}
			}
			return lo, true
		}
	}
	return 0, false
}

// FieldNames returns the schema's declared field names.
func (c *FormContext) FieldNames() []string {
	if c.form == nil {
		return []string{}
	}
	return c.form.Schema().Fields()
}

// Type returns the field's schema type.
func (c *FormContext) Type(field string) string {
	if c.form == nil {
		return ""
	}
	t, _ := c.form.Schema().FieldType(field)
	return t
}

// Attributes returns the whitelisted schema attributes for field.
func (c *FormContext) Attributes(field string) map[string]any {
	if c.form == nil {
		return map[string]any{}
	}
	raw := c.form.Schema().Field(field)
	if raw == nil {
		return map[string]any{}
	}
	out := map[string]any{}
	for _, k := range ValidContextAttributes {
		if v, ok := raw[k]; ok {
			out[k] = v
		}
	}
	return out
}

// HasError reports whether Form has validation errors for field.
func (c *FormContext) HasError(field string) bool {
	return len(c.Error(field)) > 0
}

// Error returns the error messages for field from Form.Error.
func (c *FormContext) Error(field string) []string {
	if c.form == nil {
		return []string{}
	}
	errs := c.form.Error(field)
	if len(errs) == 0 {
		return []string{}
	}
	return errs.Messages()
}

var _ FormContextInterface = (*FormContext)(nil)

// TableMeta is the minimal table metadata interface satisfied by any
// *orm.Table[E] for EntityContext.
type TableMeta interface {
	PrimaryKey() []string
}

// EntityContextOptions configures an explicit EntityContext with optional
// ORM Table, Schema, Validator, and PrimaryKey metadata.
type EntityContextOptions struct {
	Entity     any
	Table      TableMeta
	Schema     *schema.TableSchema
	Validator  *validation.Validator
	PrimaryKey []string
	// Associated allows supplying per-association schema/validator metadata
	// when a full ORM table locator is not attached.
	Associated map[string]*EntityContextOptions
}

// EntityContext implements FormContextInterface over ORM entities (or slices
// of entities), porting CakePHP's View\Form\EntityContext.
type EntityContext struct {
	entity     any
	table      TableMeta
	schema     *schema.TableSchema
	validator  *validation.Validator
	primaryKey []string
	associated map[string]*EntityContextOptions
}

// NewEntityContext constructs an EntityContext from an entity or
// EntityContextOptions.
func NewEntityContext(entity any, opts ...EntityContextOptions) *EntityContext {
	ec := &EntityContext{entity: entity}
	if len(opts) > 0 {
		o := opts[0]
		if o.Entity != nil {
			ec.entity = o.Entity
		}
		ec.table = o.Table
		ec.schema = o.Schema
		ec.validator = o.Validator
		ec.primaryKey = slices.Clone(o.PrimaryKey)
		ec.associated = o.Associated
	}
	return ec
}

// Entity returns the root entity (or slice of entities).
func (c *EntityContext) Entity() any { return c.entity }

// PrimaryKey returns the primary key column(s) of this context.
func (c *EntityContext) PrimaryKey() []string {
	if len(c.primaryKey) > 0 {
		return slices.Clone(c.primaryKey)
	}
	if c.schema != nil {
		if pk := c.schema.PrimaryKey(); len(pk) > 0 {
			return pk
		}
	}
	if c.table != nil {
		if pk := c.table.PrimaryKey(); len(pk) > 0 {
			return pk
		}
	}
	if !isNil(c.entity) {
		return []string{"id"}
	}
	return []string{}
}

// IsPrimaryKey reports whether field is a primary key column.
func (c *EntityContext) IsPrimaryKey(field string) bool {
	if isNil(c.entity) && c.table == nil && c.schema == nil {
		return false
	}
	pk := c.PrimaryKey()
	if slices.Contains(pk, field) {
		return true
	}
	last := field[strings.LastIndexByte(field, '.')+1:]
	return slices.Contains(pk, last)
}

// IsCreate reports whether the root entity is new (unpersisted).
func (c *EntityContext) IsCreate() bool {
	if isNil(c.entity) {
		return true
	}
	if e, ok := c.entity.(interface{ IsNew() bool }); ok {
		return e.IsNew()
	}
	if isList(c.entity) {
		return true
	}
	for _, pk := range c.PrimaryKey() {
		v, ok := orm.ColumnValue(c.entity, pk)
		if ok && v != nil && !reflect.ValueOf(v).IsZero() {
			return false
		}
	}
	return true
}

// Val reads field from the entity graph, falling back to explicit default or
// schema default on create when schemaDefault is true.
func (c *EntityContext) Val(field string, opts ...ValOptions) any {
	var o ValOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	if v, ok := contextValue(c.entity, field); ok {
		return v
	}
	if (o.HasDefault && o.Default != nil) || !o.useSchemaDefault() {
		return o.Default
	}
	if c.IsCreate() {
		if col, ok := c.resolveColumn(field); ok && col.Default != nil {
			return col.Default
		}
	}
	return nil
}

func (c *EntityContext) resolveSub(field string) (*schema.TableSchema, *validation.Validator, string) {
	parts := strings.Split(field, ".")
	if len(parts) > 1 && parts[0] == rootName(c.entity) {
		parts = parts[1:]
	}
	curSchema := c.schema
	curVal := c.validator
	curAssoc := c.associated
	for i := 0; i < len(parts)-1; i++ {
		seg := parts[i]
		if _, err := strconv.Atoi(seg); err == nil {
			continue
		}
		if curAssoc != nil {
			if sub, ok := curAssoc[seg]; ok && sub != nil {
				curSchema = sub.Schema
				curVal = sub.Validator
				curAssoc = sub.Associated
				continue
			}
		}
		return nil, nil, parts[len(parts)-1]
	}
	return curSchema, curVal, parts[len(parts)-1]
}

func (c *EntityContext) resolveColumn(field string) (schema.Column, bool) {
	sch, _, colName := c.resolveSub(field)
	if sch == nil {
		return schema.Column{}, false
	}
	col, err := sch.Column(colName)
	if err != nil {
		return schema.Column{}, false
	}
	return col, true
}

// IsRequired checks the validator for field's requiredness.
func (c *EntityContext) IsRequired(field string) *bool {
	_, val, colName := c.resolveSub(field)
	if val == nil || !val.HasField(colName) {
		return nil
	}
	if c.Type(field) != "boolean" {
		req := !val.IsEmptyAllowed(colName, c.IsCreate())
		return &req
	}
	f := false
	return &f
}

// RequiredMessage returns the validator's not-empty message for field.
func (c *EntityContext) RequiredMessage(field string) string {
	_, val, colName := c.resolveSub(field)
	if val == nil || !val.HasField(colName) {
		return ""
	}
	if !val.IsEmptyAllowed(colName, c.IsCreate()) {
		return val.NotEmptyMessage(colName)
	}
	return ""
}

// MaxLength checks the validator's maxLength rule, then schema column length.
func (c *EntityContext) MaxLength(field string) *int {
	_, val, colName := c.resolveSub(field)
	if n, ok := validatorMaxLength(val, colName); ok {
		return &n
	}
	if col, ok := c.resolveColumn(field); ok && col.Length != nil && *col.Length > 0 {
		n := *col.Length
		return &n
	}
	return nil
}

// FieldNames returns the schema's column names, or the struct's column names.
func (c *EntityContext) FieldNames() []string {
	if c.schema != nil {
		return c.schema.Columns()
	}
	if isNil(c.entity) {
		return []string{}
	}
	rv := reflect.ValueOf(c.entity)
	for rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return []string{}
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return []string{}
	}
	rt := rv.Type()
	var out []string
	for i := range rt.NumField() {
		f := rt.Field(i)
		if !f.IsExported() || f.Anonymous {
			continue
		}
		if col := f.Tag.Get("orm"); col != "" && col != "-" {
			out = append(out, col)
		} else if db := f.Tag.Get("db"); db != "" && db != "-" {
			out = append(out, db)
		}
	}
	return out
}

// Type returns the schema column type for field (or "boolean" for Go bool
// fields on plain structs without a schema, preserving existing behavior).
func (c *EntityContext) Type(field string) string {
	if col, ok := c.resolveColumn(field); ok {
		return col.Type
	}
	if !isNil(c.entity) {
		parts := strings.Split(field, ".")
		if holder, ok := pathEntity(c.entity, parts); ok {
			if t, ok := orm.ColumnType(holder, parts[len(parts)-1]); ok && t.Kind() == reflect.Bool {
				return "boolean"
			}
		}
	}
	return ""
}

// Attributes returns the whitelisted schema attributes for field.
func (c *EntityContext) Attributes(field string) map[string]any {
	col, ok := c.resolveColumn(field)
	if !ok {
		return map[string]any{}
	}
	out := map[string]any{}
	if col.Length != nil {
		out["length"] = *col.Length
	}
	if col.Precision != nil {
		out["precision"] = *col.Precision
	}
	if col.Comment != "" {
		out["comment"] = col.Comment
	}
	if col.Null != nil {
		out["null"] = *col.Null
	}
	if col.Default != nil {
		out["default"] = col.Default
	}
	return out
}

// HasError reports whether the entity graph has errors for field.
func (c *EntityContext) HasError(field string) bool {
	return len(c.Error(field)) > 0
}

// Error returns the error messages for field from the entity graph.
func (c *EntityContext) Error(field string) []string {
	return contextErrors(c.entity, strings.TrimSuffix(field, "._ids")).Messages()
}

var _ FormContextInterface = (*EntityContext)(nil)

// ContextProviderFunc inspects req and data and returns a FormContextInterface
// if it handles data["entity"], or nil to let the next provider try.
type ContextProviderFunc func(req *cakehttp.ServerRequest, data map[string]any) FormContextInterface

type namedContextProvider struct {
	typ   string
	check ContextProviderFunc
}

// ContextFactory resolves a FormContextInterface from arbitrary form inputs,
// porting CakePHP's View\Form\ContextFactory.
type ContextFactory struct {
	providers []namedContextProvider
}

// NewContextFactory creates an empty ContextFactory.
func NewContextFactory() *ContextFactory {
	return &ContextFactory{}
}

// NewDefaultContextFactory creates a ContextFactory with CakePHP's built-in
// providers ("null", "array", "form", "orm") plus any extra providers.
func NewDefaultContextFactory(extra ...namedContextProvider) *ContextFactory {
	f := &ContextFactory{}
	// Added in reverse precedence because AddProvider prepends:
	// order checked will be: extra -> orm -> form -> array -> null
	// Wait: in CakePHP createWithDefaults puts orm, form, array, null in order,
	// and constructor calls addProvider on each, which prepends so null is checked
	// first, then array, then form, then orm! And any user addProvider goes before all.
	f.AddProvider("orm", func(_ *cakehttp.ServerRequest, data map[string]any) FormContextInterface {
		ent := data["entity"]
		if ctx, ok := ent.(FormContextInterface); ok {
			return ctx
		}
		if tbl, ok := data["table"].(TableMeta); ok && tbl != nil {
			var o EntityContextOptions
			o.Entity = ent
			o.Table = tbl
			if sch, ok := data["schema"].(*schema.TableSchema); ok {
				o.Schema = sch
			}
			if val, ok := data["validator"].(*validation.Validator); ok {
				o.Validator = val
			}
			return NewEntityContext(ent, o)
		}
		if ent == nil {
			return nil
		}
		if isList(ent) {
			rv := reflect.Indirect(reflect.ValueOf(ent))
			if rv.Len() == 0 {
				return NewNullContext()
			}
			return NewEntityContext(ent)
		}
		if isEntity(ent) {
			return NewEntityContext(ent)
		}
		return nil
	})
	f.AddProvider("form", func(_ *cakehttp.ServerRequest, data map[string]any) FormContextInterface {
		if x, ok := data["entity"].(*form.Form); ok {
			if x == nil {
				return NewNullContext()
			}
			valName, _ := data["validator"].(string)
			return NewFormContext(x, valName)
		}
		return nil
	})
	f.AddProvider("array", func(_ *cakehttp.ServerRequest, data map[string]any) FormContextInterface {
		if m, ok := data["entity"].(map[string]any); ok {
			if _, hasSchema := m["schema"]; hasSchema {
				return NewArrayContext(m)
			}
		}
		return nil
	})
	f.AddProvider("null", func(_ *cakehttp.ServerRequest, data map[string]any) FormContextInterface {
		if data["entity"] == nil {
			return NewNullContext()
		}
		return nil
	})
	for _, p := range extra {
		f.AddProvider(p.typ, p.check)
	}
	return f
}

// AddProvider prepends (or replaces) a context provider by type name,
// ContextFactory::addProvider.
func (f *ContextFactory) AddProvider(typ string, check ContextProviderFunc) *ContextFactory {
	filtered := make([]namedContextProvider, 0, len(f.providers)+1)
	filtered = append(filtered, namedContextProvider{typ: typ, check: check})
	for _, p := range f.providers {
		if p.typ != typ {
			filtered = append(filtered, p)
		}
	}
	f.providers = filtered
	return f
}

// Get finds the matching FormContextInterface for data, returning an error
// when no provider matches.
func (f *ContextFactory) Get(req *cakehttp.ServerRequest, data map[string]any) (FormContextInterface, error) {
	if data == nil {
		data = map[string]any{"entity": nil}
	}
	for _, p := range f.providers {
		if ctx := p.check(req, data); ctx != nil {
			return ctx, nil
		}
	}
	return nil, fmt.Errorf("no context provider found for value of type `%T`. Use `nil` as 1st argument of FormHelper.Create() to create a context-less form", data["entity"])
}
