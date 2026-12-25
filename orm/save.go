package orm

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/validation"
)

// NewEntity returns a new entity built from request data,
// Table::newEntity: see PatchEntity, whose errors it returns and whose
// options it takes.
func (t *Table[E]) NewEntity(ctx context.Context, data map[string]any, opts ...MarshalOption) (*E, error) {
	e := new(E)
	if err := t.patch(ctx, e, data, true, newMarshalOptions(opts)); err != nil {
		return nil, err
	}
	return e, nil
}

// PatchEntity validates request data with the table's default validator
// and sets the fields of e from it, Table::patchEntity. The data is
// validated as a whole, for a new record when e's primary key is zero;
// the errors are merged into e's (see Entity), and a field whose value
// failed keeps its old value. A key is a column name; keys that are not a
// column of the entity, or that its access rules close (Accessible and
// SetAccess, see AccessRules), are ignored, so a form cannot set a field
// the application did not open. The rules guard fields, not rows: an open
// association property lets keyed nested data name stored rows (a
// belongsToMany row patches the target with that key, a hasMany row or
// "_ids" loads and re-parents it), and Save then writes them. OnlyIDs
// limits a hasMany or belongsToMany to linking; a closed primary key keeps
// a nested belongsTo, hasOne or junction entity new. Values are converted to
// the field's type as CakePHP's types marshal them; a value that does not
// convert (text for a number, a list for a string) sets the zero value.
// A field whose value changes is marked dirty (DirtyTracker); one set to
// the value it has is not, as Marshaller::merge skips it. Data under a key
// that is the table's alias, an object, is read as if it were at the top
// level, where keys at the top level win (a form's Articles[title]).
//
// opts change this (MarshalOption): SkipValidation or ValidateWith choose
// the validator, Fields sets only the fields it names whatever the access
// rules (StrictFields validates only those), AccessibleFields changes the
// access rules, and Associated or AssociatedWith choose the associations.
//
// An object under the property of a belongsTo or hasOne association is
// marshalled by the target table into the entity the property holds (a
// new one when it is nil), with the target's validator and Accessible;
// that entity's errors are read by ErrorsOf, and Save refuses to save
// while it has any. Anything but an object empties the property. By
// default every association of the table takes part, one level deep: the
// target's own associations take no part, so data nested deeper (a
// user's profile under an article's user) is ignored, as CakePHP's
// default 'associated' leaves it; Associated("Users.Profiles") marshals it.
//
// An object {"_ids": [...]} under the property of a belongsToMany
// association replaces the property with the target entities that have
// those primary keys, read from the database with ctx
// (Marshaller::_loadAssociatedByIds); ids that match no row are left
// out. An id that does not convert to the key's type (text for an
// integer key) loads nothing and puts an "_ids" error on the property of
// an ErrorHolder entity (any other entity gets the *IDConversionError
// returned). "_ids" may also be an object whose values are the ids (a
// form's tags[_ids][1]=3); anything but a list or an object empties the
// property. Other data for a belongsToMany property is not marshalled yet.
//
// A list of objects under the property of a hasMany association becomes
// target entities: new ones when the property is empty, otherwise each
// object is matched by primary key to an entity the property holds and
// patched into it, as PatchEntities does (unmatched keys are read from the
// table, the rest are new; a key that does not convert puts an "_ids"
// error on the property of an ErrorHolder entity, as for "_ids"). "_ids" loads stored targets as for a
// belongsToMany, and AssociatedWith(name, OnlyIDs()) accepts nothing else.
//
// A time.Time field is read by its column's DateTimeType (Marshal: text,
// a Unix timestamp, or an object of parts such as year, month and day),
// so data naming one reads the table's schema first. The returned error is
// that of reading the schema, of loading associated entities by id, or
// ErrUnknownAssociation for an association Associated names that the
// table does not have.
func (t *Table[E]) PatchEntity(ctx context.Context, e *E, data map[string]any, opts ...MarshalOption) error {
	return t.patch(ctx, e, data, false, newMarshalOptions(opts))
}

// patch is PatchEntity; with all, every field set from data is dirty, as
// Marshaller::one leaves a new entity (NewEntity), and an empty primary
// key is skipped.
func (t *Table[E]) patch(ctx context.Context, e *E, data map[string]any, all bool, o *marshalOptions) error {
	fields, err := attributesOf(reflect.TypeFor[E]())
	if err != nil {
		panic(err) // NewTable has checked the entity type
	}
	// Model.beforeMarshal gets a copy (Marshaller::_prepareDataAndOptions
	// wraps the data in a new ArrayObject, and PHP copies nested arrays
	// by value); a listener may change it or replace it, and change the
	// options, which decide the associations marshalled
	// (_buildPropertyMap runs after the event).
	data = t.prefixedData(cloneData(data))
	names := t.associationNames()
	eo := o.eventOptions(names, t.IsNew(e))
	ev, err := t.dispatch(ctx, EventBeforeMarshal, map[string]any{"data": data, "options": eo})
	if err != nil {
		return err
	}
	if d, ok := ev.Data("data").(map[string]any); ok {
		data = d
	}
	o = o.withEventOptions(eo, names)
	assocs, err := t.marshalledAssociations(o)
	if err != nil {
		return err
	}
	rules := applyAccess(e, o.access)
	v := reflect.ValueOf(e).Elem()
	errs, err := t.validate(ctx, v, fields, data, o)
	if err != nil {
		return err
	}
	var types *columnTypes
	if h, ok := any(e).(ErrorHolder); ok && len(errs) > 0 {
		h.SetErrors(errs, false)
	}
	if h, ok := any(e).(InvalidHolder); ok {
		// Marshaller::one and merge keep the submitted value of every
		// key that failed validation, whatever the entity's fields.
		for key, value := range data {
			if len(errs[key]) > 0 {
				h.SetInvalidField(key, value)
			}
		}
	}
	// With 'fields', exactly those fields are set, unguarded (Entity::set);
	// without, the access rules decide (Entity::patch).
	sets := func(field string) bool {
		if o.hasFields {
			return o.setsField(field)
		}
		return isAccessible(rules, field)
	}
	if err := t.marshalAssociations(ctx, e, data, errs, assocs, sets, all); err != nil {
		return err
	}
	if err := t.marshalTranslations(ctx, e, data, sets, o); err != nil {
		return err
	}
	for _, f := range fields {
		value, ok := data[f.column]
		if !ok || !sets(f.column) || len(errs[f.column]) > 0 {
			continue
		}
		if all && value == "" && t.isKey(f.column) {
			// Marshaller::one skips an empty primary key, so that it is
			// not dirty; PatchEntity (Marshaller::merge) does not.
			continue
		}
		dst := v.FieldByIndex(f.index)
		var dt *database.DateTimeType
		var dateCol *database.DateType
		var enumCol *database.EnumType
		if isTimeType(dst.Type()) || isDateType(dst.Type()) || isEnumCandidate(dst.Type()) {
			if types == nil {
				ct, cerr := t.columnTypes(ctx)
				if cerr != nil && !errors.Is(cerr, datasource.ErrMissingConfig) {
					return cerr
				}
				types = ct
			}
			if types != nil {
				if et, ok := types.types[f.column].(*database.EnumType); ok {
					enumCol = et
				} else if d, ok := types.types[f.column].(*database.DateType); ok {
					dateCol = d
				} else if isDateType(dst.Type()) {
					dateCol = database.NewDateType("date")
				} else if isTimeType(dst.Type()) {
					dt = types.dateTimeOf(f.column)
				}
			} else if isDateType(dst.Type()) {
				dateCol = database.NewDateType("date")
			}
		}
		next := reflect.New(dst.Type()).Elem()
		if err := marshalValue(next, value, dt, dateCol, enumCol); err != nil {
			if dst.Type() == jsonRawMessageType {
				if h, ok := any(e).(ErrorHolder); ok {
					h.SetErrors(validation.Errors{
						f.column: {{Rule: "_json", Message: "The provided value must be valid JSON"}},
					}, false)
				}
				if h, ok := any(e).(InvalidHolder); ok {
					h.SetInvalidField(f.column, value)
				}
				continue
			}
			next.SetZero()
		}
		if !all && sameValue(dst.Interface(), next.Interface()) {
			continue
		}
		if k, ok := any(e).(originalKeeper); ok && !all {
			k.keepOriginal(f.column, valueOf(dst))
		}
		dst.Set(next)
		if d, ok := any(e).(DirtyTracker); ok {
			d.SetDirty(f.column, true)
		}
	}
	// The data is a copy again: Model.afterMarshal cannot change what
	// was marshalled (Marshaller::dispatchAfterMarshal).
	_, err = t.dispatch(ctx, EventAfterMarshal, map[string]any{"entity": e, "data": cloneData(data)})
	return err
}

// prefixedData moves the keys of an object under the table's alias to the
// top level of data, where keys already there win
// (Marshaller::_prepareDataAndOptions: $data += $data[$alias]). A value
// under the alias that is not an object stays, for a field of that name.
func (t *Table[E]) prefixedData(data map[string]any) map[string]any {
	nested, ok := data[t.alias].(map[string]any)
	if !ok {
		return data
	}
	delete(data, t.alias)
	for k, v := range nested {
		if _, ok := data[k]; !ok {
			data[k] = v
		}
	}
	return data
}

// applyAccess sets the 'accessibleFields' option on the entity
// (Entity::setAccess for each, "*" first) and returns the access rules the
// marshalling uses. An entity without SetAccess gets them laid over its
// rules for this marshalling only.
func applyAccess(e any, access map[string]bool) map[string]bool {
	if len(access) == 0 {
		return AccessRules(e)
	}
	if s, ok := e.(interface{ SetAccess(bool, ...string) }); ok {
		if star, ok := access["*"]; ok {
			s.SetAccess(star, "*")
		}
		for f, v := range access {
			if f != "*" {
				s.SetAccess(v, f)
			}
		}
		return AccessRules(e)
	}
	rules := AccessRules(e)
	if star, ok := access["*"]; ok {
		for f := range rules {
			rules[f] = star
		}
	}
	maps.Copy(rules, access)
	return rules
}

// cloneData copies request data deeply (its maps and lists), never nil,
// so that a listener changing the copy leaves the caller's data alone.
func cloneData(data map[string]any) map[string]any {
	out := make(map[string]any, len(data))
	for k, v := range data {
		out[k] = cloneValue(v)
	}
	return out
}

func cloneValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneData(x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = cloneValue(e)
		}
		return out
	}
	return v
}

// marshalAssociations sets the association properties data names,
// Marshaller::_buildPropertyMap, for the associations taking part (see
// marshalledAssociations). A property sets refuses, or with validation
// errors of its own, is skipped; an *IDConversionError becomes an error on
// the property. The property is dirty when the entity marshalled into it
// is, so that an empty object saves no empty row (Marshaller::one).
func (t *Table[E]) marshalAssociations(ctx context.Context, e *E, data map[string]any, errs validation.Errors, assocs []marshalledAssociation, sets func(string) bool, all bool) error {
	for _, a := range assocs {
		m, ok := a.association.(propertyMarshaller)
		if !ok {
			continue
		}
		value, ok := data[a.Property()]
		if !ok || !sets(a.Property()) || len(errs[a.Property()]) > 0 {
			continue
		}
		dirty, err := m.marshalProperty(ctx, e, value, all, a.options)
		var conv *IDConversionError
		if h, ok := any(e).(ErrorHolder); ok && errors.As(err, &conv) {
			h.SetFieldErrors(a.Property(), validation.FieldErrors{{Rule: "_ids", Message: conv.Error()}}, false)
			continue
		}
		if err != nil {
			return err
		}
		if d, ok := any(e).(DirtyTracker); ok {
			d.SetDirty(a.Property(), dirty)
		}
	}
	return nil
}

// validate runs the validator o names on data, Marshaller::_validate
// (none with SkipValidation; only the Fields with StrictFields): an entity
// with a primary key is an update, and its key joins the data unless the
// data has one. An entity that cannot hold errors has no validator; for
// any other, the validator is made if it does not exist
// (Table::getValidator), which dispatches Model.buildValidator.
func (t *Table[E]) validate(ctx context.Context, v reflect.Value, fields []field, data map[string]any, o *marshalOptions) (validation.Errors, error) {
	if !holdsErrors[E]() || o.skipValidation {
		return nil, nil
	}
	name := o.validator
	if name == "" {
		name = DefaultValidator
	}
	validator, err := t.Validator(ctx, name)
	if err != nil || validator.Len() == 0 {
		return nil, err
	}
	// The entity is new unless each key column has a value (IsNew); the
	// values it has are validated with the data.
	isNew, found := false, 0
	for _, f := range fields {
		if !t.isKey(f.column) {
			continue
		}
		found++
		if key := v.FieldByIndex(f.index); key.IsZero() {
			isNew = true
		} else {
			if _, ok := data[f.column]; !ok {
				data = maps.Clone(data)
				if data == nil {
					data = map[string]any{}
				}
				data[f.column] = key.Interface()
			}
		}
	}
	if found < len(t.primaryKey) {
		isNew = true
	}
	var only []string
	if o.strictFields {
		only = o.fields
	}
	errs := validator.ValidateContext(ctx, data, isNew, validation.ValidateOptions{Fields: only, Entity: v.Addr().Interface()})
	for _, fk := range o.parentForeignKeys {
		if _, present := data[fk]; present {
			continue
		}
		fe := errs[fk]
		if len(fe) == 0 {
			continue
		}
		filtered := fe[:0]
		for _, item := range fe {
			if item.Rule != "_required" {
				filtered = append(filtered, item)
			}
		}
		if len(filtered) == 0 {
			delete(errs, fk)
		} else {
			errs[fk] = filtered
		}
	}
	return errs, nil
}

// marshalValue converts request data (strings, lists, maps) to dst's type.
// A time.Time (or *time.Time) on a date column is read by dateCol's Marshal
// (preserving the calendar date in UTC without local timezone shifting); on
// a date-time column it is read by dt's Marshal. A database.Date (or
// *database.Date) is read by dateCol's Marshal. A column typed with an
// EnumType is read by enumCol's Marshal.
func marshalValue(dst reflect.Value, value any, dt *database.DateTimeType, dateCol *database.DateType, enumCol *database.EnumType) error {
	if enumCol != nil {
		m := enumCol.Marshal(value)
		if m == nil {
			dst.SetZero()
			return nil
		}
		rv := reflect.ValueOf(m)
		if dst.Kind() == reflect.Pointer {
			p := reflect.New(dst.Type().Elem())
			if !rv.Type().AssignableTo(p.Elem().Type()) {
				return fmt.Errorf("%w %T to %s", errConvert, value, dst.Type())
			}
			p.Elem().Set(rv)
			dst.Set(p)
			return nil
		}
		if !rv.Type().AssignableTo(dst.Type()) {
			return fmt.Errorf("%w %T to %s", errConvert, value, dst.Type())
		}
		dst.Set(rv)
		return nil
	}
	if dst.Type() == jsonRawMessageType {
		return marshalJSONRaw(dst, value)
	}
	if dst.Type() == timeType {
		if dateCol != nil {
			d, ok := dateCol.Marshal(value).(database.Date)
			if !ok {
				return fmt.Errorf("%w %T to %s", errConvert, value, dst.Type())
			}
			dst.Set(reflect.ValueOf(d.In(time.UTC)))
			return nil
		}
		// Text, numbers and an object of parts (DateTimeType::marshal).
		tm, ok := marshalTime(dt, value)
		if !ok {
			return fmt.Errorf("%w %T to %s", errConvert, value, dst.Type())
		}
		dst.Set(reflect.ValueOf(tm))
		return nil
	}
	if dst.Type() == dateType {
		if dateCol == nil {
			dateCol = database.NewDateType("date")
		}
		d, ok := dateCol.Marshal(value).(database.Date)
		if !ok {
			return fmt.Errorf("%w %T to %s", errConvert, value, dst.Type())
		}
		dst.Set(reflect.ValueOf(d))
		return nil
	}
	switch s := value.(type) {
	case []any, map[string]any:
		if isTimeType(dst.Type()) || isDateType(dst.Type()) || (dst.Kind() == reflect.Pointer && dst.Type().Elem() == jsonRawMessageType) {
			break // an object of parts for a *time.Time / *database.Date, or *json.RawMessage
		}
		// Nested data is for association properties, not columns.
		return fmt.Errorf("%w %T to %s", errConvert, value, dst.Type())
	case string:
		// Empty form fields are null for every type but text
		// (IntegerType, BoolType, DateTimeType::marshal); StringType
		// keeps "" for a *string too.
		base := dst.Type()
		if base.Kind() == reflect.Pointer {
			base = base.Elem()
		}
		if s == "" && base.Kind() != reflect.String {
			dst.SetZero()
			return nil
		}
	}
	if dst.Kind() == reflect.Pointer && value != nil {
		p := reflect.New(dst.Type().Elem())
		if err := marshalValue(p.Elem(), value, dt, dateCol, enumCol); err != nil {
			return err
		}
		dst.Set(p)
		return nil
	}
	switch dst.Kind() {
	case reflect.String:
		// StringType::marshal and DecimalType::marshal cast a float with
		// PHP's (string): 14 significant digits, so 0.1234567890123456789
		// is "0.12345678901235" (and is bound as that text again,
		// database.StatementValuer). Rows read back go through assign.
		if f, ok := normalize(value).(float64); ok {
			dst.SetString(stringType.Marshal(f).(string))
			return nil
		}
	case reflect.Bool:
		b, ok := marshalBool(value)
		if !ok {
			return fmt.Errorf("%w %T to %s", errConvert, value, dst.Type())
		}
		dst.SetBool(b)
		return nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, ok := marshalInt(value)
		if !ok {
			return fmt.Errorf("%w %T to %s", errConvert, value, dst.Type())
		}
		return assign(dst, n)
	case reflect.Float32, reflect.Float64:
		f, ok := marshalFloat(value)
		if !ok || dst.OverflowFloat(f) {
			return fmt.Errorf("%w %T to %s", errConvert, value, dst.Type())
		}
		dst.SetFloat(f)
		return nil
	}
	return assign(dst, value)
}

// marshalJSONRaw converts request data into a json.RawMessage field.
// Empty strings and nil become nil (SQL NULL); valid JSON strings/bytes are
// stored verbatim without double-encoding; Go values from decoded JSON bodies
// (map[string]any, []any, numbers, bools) are encoded with json.Marshal.
func marshalJSONRaw(dst reflect.Value, value any) error {
	switch v := value.(type) {
	case nil:
		dst.SetZero()
		return nil
	case json.RawMessage:
		if len(v) == 0 {
			dst.SetZero()
			return nil
		}
		if !json.Valid(v) {
			return fmt.Errorf("%w %T to %s", errConvert, value, dst.Type())
		}
		dst.SetBytes(append([]byte(nil), v...))
		return nil
	case *json.RawMessage:
		if v == nil || len(*v) == 0 {
			dst.SetZero()
			return nil
		}
		if !json.Valid(*v) {
			return fmt.Errorf("%w %T to %s", errConvert, value, dst.Type())
		}
		dst.SetBytes(append([]byte(nil), (*v)...))
		return nil
	case []byte:
		if len(v) == 0 {
			dst.SetZero()
			return nil
		}
		if !json.Valid(v) {
			return fmt.Errorf("%w %T to %s", errConvert, value, dst.Type())
		}
		dst.SetBytes(append([]byte(nil), v...))
		return nil
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			dst.SetZero()
			return nil
		}
		if !json.Valid([]byte(trimmed)) {
			return fmt.Errorf("%w %T to %s", errConvert, value, dst.Type())
		}
		dst.SetBytes([]byte(trimmed))
		return nil
	default:
		b, err := json.Marshal(value)
		if err != nil {
			return fmt.Errorf("%w %T to %s: %w", errConvert, value, dst.Type(), err)
		}
		dst.SetBytes(b)
		return nil
	}
}

// marshalFloat converts request data as FloatType::marshal: a number, or a
// string is_numeric accepts ("2.51", " -1.5e3 "). Booleans, other text
// ("NaN", "Inf", "0x1p3", "1_0", "1 230,73") and lists do not convert, and
// neither does a value that is not finite (NaN or an infinity from JSON
// or code, "1e400"): the database would store it, or refuse it, and a row
// holding NaN cannot be encoded as JSON.
func marshalFloat(value any) (float64, bool) {
	var f float64
	switch v := normalize(value).(type) {
	case int64:
		f = float64(v)
	case float64:
		f = v
	case string:
		if !phpNumeric.MatchString(v) {
			return 0, false
		}
		var err error
		if f, err = strconv.ParseFloat(strings.TrimSpace(v), 64); err != nil {
			return 0, false
		}
	default:
		return 0, false
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

// marshalTime converts request data to a time.Time with dt's Marshal.
func marshalTime(dt *database.DateTimeType, value any) (time.Time, bool) {
	if dt == nil {
		return time.Time{}, false
	}
	tm, ok := dt.Marshal(value).(time.Time)
	return tm, ok
}

// marshalBool converts request data as BoolType::marshal, which is PHP's
// filter_var(FILTER_VALIDATE_BOOLEAN, FILTER_NULL_ON_FAILURE): "1",
// "true", "on" and "yes" are true, "0", "false", "off" and "no" false, in
// any case and with surrounding white space; numbers are read as their
// text, so only 1 and 0 convert. Anything else does not convert.
func marshalBool(value any) (bool, bool) {
	var s string
	switch v := normalize(value).(type) {
	case bool:
		return v, true
	case string:
		s = v
	case int64:
		s = strconv.FormatInt(v, 10)
	case float64:
		s = strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return false, false
	}
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "on", "yes":
		return true, true
	case "0", "false", "off", "no":
		return false, true
	}
	return false, false
}

// phpNumeric matches the strings PHP's is_numeric accepts: decimal
// numbers with an optional sign, fraction and exponent, and surrounding
// white space.
// stringType casts request data for a text field as PHP's (string) does.
var stringType = database.NewStringType("string")

var phpNumeric = regexp.MustCompile(`^[ \t\n\r\v\f]*[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?[ \t\n\r\v\f]*$`)

// marshalInt converts request data as IntegerType::marshal: a number, or
// a string is_numeric accepts, truncated towards zero ("1.25" is 1,
// "+0123.45e2" is 12345). Booleans, other text and values outside int64
// do not convert.
func marshalInt(value any) (int64, bool) {
	switch v := normalize(value).(type) {
	case int64:
		return v, true
	case float64:
		return truncInt(v)
	case string:
		if !phpNumeric.MatchString(v) {
			return 0, false
		}
		v = strings.TrimSpace(v)
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n, true
		}
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return 0, false
		}
		return truncInt(f)
	}
	return 0, false
}

// truncInt is PHP's (int) cast of a float in int64's range.
func truncInt(f float64) (int64, bool) {
	f = math.Trunc(f)
	if math.IsNaN(f) || f < math.MinInt64 || f >= math.MaxInt64 {
		return 0, false
	}
	return int64(f), true
}

// Save inserts e when it is new and updates its row otherwise,
// Table::save. An entity is new when its primary key is zero, or when it
// was not read or saved before and no row has its key (checkExisting): an
// entity built in code with its key set is inserted with that key, or
// updates the row that has it. A zero key of a uuid or binaryuuid column
// is generated before the insert. It returns false, and saves nothing, when e or
// an associated entity it holds has validation errors (ErrorsOf), or
// breaks one of the table's rules (whose errors are then set on e). Then
// Model.beforeSave is dispatched (OnBeforeSave, AddBehavior), and
// Model.afterSave once everything is written, inside the transaction;
// Model.afterSaveCommit after Save's own transaction committed, with a
// context of its own (a Save the listener runs is a separate operation).
// An error from a listener, or from the write, is returned; one from an
// afterSaveCommit listener comes with true, the entity saved and cleaned. The associations
// whose property is dirty are saved too: belongsTo targets before the
// entity, whose foreign key they set, the others after it (AddBelongsTo,
// AddHasOne, AddBelongsToMany); an entity that is no DirtyTracker saves
// no associations. Everything runs in one transaction, which is rolled back
// when an associated entity cannot be saved (false) or an error occurs;
// Atomic(false) saves without it (see Atomic).
// SaveAssociated and SaveAssociatedWith choose which associations are
// saved, at each depth; by default every one is.
//
// Only dirty columns are written (DirtyTracker): an insert leaves the
// others to their column defaults, and an update sets only what changed,
// so two requests editing different fields of a row do not overwrite each
// other. A new entity, or one built in code and never read or saved,
// also writes its non-zero fields, since Go cannot see the assignment
// that set them. A stored entity with nothing dirty is not saved at all,
// and Save returns true without running rules or callbacks; a new entity
// with nothing to insert is not saved and Save returns false. An entity
// that is no DirtyTracker writes every column.
//
// After a successful save e is clean. After an insert the primary key
// field holds the new row's id. A failed save leaves e and every
// associated entity it saved as they were before Save, columns and dirty
// fields (keys zero again, foreign keys unset), with the errors that made
// it fail, so that it can be corrected and saved again; this holds for
// the transaction Save opens, not for one the caller opened around it.
// A panic during the save (a listener's) restores them the same way
// before it propagates.
// A zero time.Time is stored as NULL.
func (t *Table[E]) Save(ctx context.Context, e *E, opts ...SaveOption) (bool, error) {
	return t.save(ctx, e, newSaveOptions(opts))
}

// save is Save with resolved options.
func (t *Table[E]) save(ctx context.Context, e *E, o *saveOptions) (bool, error) {
	saved, _, err := t.saveWithNew(ctx, e, o)
	return saved, err
}

// saveWithNew is save also reporting whether the entity was treated as new
// (the saveIsNew decision, including checkExisting), so SaveMany's
// afterSaveCommit reports the same isNew as Save's own events.
func (t *Table[E]) saveWithNew(ctx context.Context, e *E, o *saveOptions) (bool, bool, error) {
	if e == nil {
		return false, false, fmt.Errorf("orm: Save on %s: entity is nil", t.alias)
	}
	if o.savesNone() {
		if h, ok := any(e).(ErrorHolder); ok && h.HasErrors() {
			return false, false, nil
		}
	} else if !ErrorsOf(e).Empty() {
		return false, false, nil
	}
	fields, err := entityFields[E]()
	if err != nil {
		return false, false, err
	}
	conn, err := t.Connection()
	if err != nil {
		return false, false, err
	}
	isNew, err := t.saveIsNew(ctx, e, o.checksExisting())
	if err != nil {
		return false, false, err
	}
	if !isNew {
		syncSnapshotDirty(e, fields)
	}
	if !isNew && !t.anyDirty(e, fields, o) {
		return true, isNew, nil
	}
	// The key is kept to be put back when an insert fails inside a
	// caller's transaction (no journal of its own restores it).
	pks, _ := t.keyFields(e)
	keys := make([]reflect.Value, len(pks))
	for i, pk := range pks {
		keys[i] = reflect.New(pk.Type()).Elem()
		keys[i].Set(pk)
	}
	// A non-atomic save has no transaction to roll back: what it wrote
	// stays, so it starts no journal of its own, and only records its
	// entities in the journal of an atomic save it runs under.
	atomic := o.isAtomic()
	var journal *saveJournal
	owner := false
	if atomic {
		journal, owner, ctx = beginJournal(ctx)
		journal.remember(e)
	} else {
		rememberEntity(ctx, e)
	}
	ctx = withCallbackState(ctx)
	// The save's events share one data map, so a value a listener puts
	// in the options is seen by the later ones.
	data := map[string]any{"entity": e, "isNew": isNew, "options": o.eventOptions()}
	if atomic {
		err = t.transactionalSave(ctx, conn, journal, owner, e, fields, isNew, o, data)
	} else {
		err = t.processSave(ctx, e, fields, isNew, o, data)
	}
	if err != nil {
		var uerr writeUniqueViolationError
		isWriteUnique := errors.As(err, &uerr)
		if isWriteUnique {
			err = uerr.err
		}
		if isNew {
			for i, pk := range pks {
				pk.Set(keys[i])
			}
		}
		mappedUnique := false
		// When Atomic(false) is used inside an active caller transaction, a failed
		// write aborts the transaction on PostgreSQL without rolling back to a
		// savepoint or marking the outer transaction rollback-only; propagate the
		// database error so the caller does not continue on an aborted transaction.
		if isWriteUnique && o.checksRules() && !uerr.rulesOverridden && (atomic || !conn.InTransaction(ctx)) {
			options, _ := data["options"].(Options)
			mappedUnique = t.mapUniqueViolationToRuleError(ctx, conn, e, isNew, options, err)
		}
		if owner {
			journal.rollback()
		}
		if mappedUnique || errors.Is(err, errSaveAborted) {
			return false, isNew, nil
		}
		return false, isNew, err
	}
	// _transactionCommitted: no caller's transaction is open, and the save
	// had its own or is the primary one.
	if !conn.InTransaction(ctx) && (atomic || !o.nested) {
		// The save is over: a Save the listener runs is an operation of
		// its own, with its own journal and callback state.
		_, err = t.dispatch(detachOperation(ctx), EventAfterSaveCommit, data)
		err = wrapAfterCommit(EventAfterSaveCommit, err)
	}
	// The row is committed whatever the listener returned, so the entity
	// says so (unless SaveMany cleans it once all are saved).
	if d, ok := any(e).(DirtyTracker); ok && !o.keepDirty {
		d.Clean()
		snapshotEntity(e, fields)
	}
	return true, isNew, err
}

// transactionalSave runs processSave in the save's transaction. When it
// panics, the owner of the journal restores the entities before the
// panic goes on, as for a failed save: the transaction is rolled back,
// so no entity may keep the key of a row that was never committed.
func (t *Table[E]) transactionalSave(ctx context.Context, conn *database.Connection, journal *saveJournal, owner bool, e *E, fields []field, isNew bool, o *saveOptions, data map[string]any) (err error) {
	if owner {
		defer func() {
			if r := recover(); r != nil {
				journal.rollback()
				panic(r)
			}
		}()
	}
	return conn.Transactional(ctx, func(ctx context.Context) error {
		return t.processSave(ctx, e, fields, isNew, o, data)
	})
}

// errSaveAborted rolls back the transaction of a save that returns false.
var errSaveAborted = errors.New("orm: save aborted")

type writeUniqueViolationError struct {
	err             error
	rulesOverridden bool
}

func (e writeUniqueViolationError) Error() string { return e.err.Error() }
func (e writeUniqueViolationError) Unwrap() error { return e.err }

// processSave is Table::_processSave inside the save's transaction:
// beforeRules, the rules, afterRules, beforeSave, the belongsTo
// associations, the write, the other associations, then afterSave.
// data is the events' data (entity, isNew, options).
func (t *Table[E]) processSave(ctx context.Context, e *E, fields []field, isNew bool, o *saveOptions, data map[string]any) error {
	mode := RulesUpdate
	if isNew {
		mode = RulesCreate
	}
	rulesOverridden := false
	if o.checksRules() {
		options, _ := data["options"].(Options)
		var ok bool
		var err error
		ok, rulesOverridden, err = t.checkRulesState(ctx, e, mode, options)
		if err != nil {
			return err
		}
		if !ok {
			return errSaveAborted
		}
	}
	ev, err := t.dispatch(ctx, EventBeforeSave, data)
	if err != nil {
		return err
	}
	if ev.IsStopped() {
		ok, err := beforeSaveResult[E](ev)
		if err != nil {
			return err
		}
		if !ok {
			return errSaveAborted
		}
		return nil
	}
	// A non-atomic save goes on when an association's entities could not
	// all be saved (saveParents and saveChildren return false only to an
	// atomic save); an error still stops it.
	if err := t.saveAssociations(ctx, e, true, isNew, o); err != nil && (o.isAtomic() || !errors.Is(err, errSaveAborted)) {
		return err
	}
	if !isNew {
		syncSnapshotDirty(e, fields)
	}
	if err := t.write(ctx, e, fields, isNew, o); err != nil {
		if database.IsUniqueViolation(err) {
			return writeUniqueViolationError{err: err, rulesOverridden: rulesOverridden}
		}
		return err
	}
	if err := t.saveAssociations(ctx, e, false, isNew, o); err != nil && (o.isAtomic() || !errors.Is(err, errSaveAborted)) {
		return err
	}
	_, err = t.dispatch(ctx, EventAfterSave, data)
	return err
}

// anyDirty reports whether e has anything to save, Entity::isDirty():
// a dirty column or property, an explicit WriteZero column, or, for an
// entity built in code, a non-zero column besides the key.
func (t *Table[E]) anyDirty(e *E, fields []field, o *saveOptions) bool {
	if len(o.writeZero) > 0 {
		return true
	}
	d, ok := any(e).(DirtyTracker)
	if !ok || len(d.Dirty()) > 0 {
		return true
	}
	if !handBuilt(e) {
		return false
	}
	v := reflect.ValueOf(e).Elem()
	for _, f := range fields {
		if !t.isKey(f.column) && !v.FieldByIndex(f.index).IsZero() {
			return true
		}
	}
	return false
}

// isKey reports whether column is one of the primary key's columns.
func (t *Table[E]) isKey(column string) bool { return slices.Contains(t.primaryKey, column) }

// keyFields returns e's primary key fields in the key's order, and
// whether e has a field for every key column.
func (t *Table[E]) keyFields(e *E) ([]reflect.Value, bool) {
	fields, err := entityFields[E]()
	if err != nil {
		return nil, false
	}
	v := reflect.ValueOf(e).Elem()
	out := make([]reflect.Value, 0, len(t.primaryKey))
	for _, column := range t.primaryKey {
		for _, f := range fields {
			if f.column == column {
				out = append(out, v.FieldByIndex(f.index))
				break
			}
		}
	}
	return out, len(out) == len(t.primaryKey)
}

// IsNew reports whether e has no primary key yet, Entity::isNew. gocake
// keeps no separate new flag, so it decides from the key and from whether
// the entity was read or saved (a DirtyTracker that was cleaned):
//
//   - such a stored entity is new only when every key column is zero (its
//     key was cleared, to insert a copy); a zero in one column of a
//     composite key, (order_id 7, line_no 0), is a value. A nil or
//     unloaded column does not make it new: Delete and Save then report
//     the missing key value, as CakePHP does for a stored entity.
//   - any other entity (built in code, or no DirtyTracker) is new when a
//     key column is zero or nil; one whose key was set in code may still
//     be new, and Save decides that by asking the database (saveIsNew).
func (t *Table[E]) IsNew(e *E) bool {
	key, ok := t.keyValues(e)
	if !ok {
		return true
	}
	return newByKey(e, t.primaryKey, key)
}

// newByKey is IsNew for an entity of any table, given the table's key
// columns and the entity's values of them; rules that see the table as
// an AnyTable (LinkConstraint) decide with it as Table.IsNew does.
func newByKey(e any, columns []string, key []any) bool {
	if stored(e) {
		for i, v := range key {
			if v == nil || !isZero(v) || !columnLoaded(e, columns[i]) {
				return false
			}
		}
		return true
	}
	for _, v := range key {
		if v == nil || isZero(v) {
			return true
		}
	}
	return false
}

// stored reports whether e was read from the database or saved: a
// DirtyTracker that was cleaned.
func stored(e any) bool {
	_, tracks := e.(DirtyTracker)
	return tracks && !handBuilt(e)
}

// hasKey reports whether every primary key column of e holds a value,
// Entity::has over the key: none is nil or left out by a partial select.
func (t *Table[E]) hasKey(e *E) bool {
	key, ok := t.keyValues(e)
	if !ok {
		return false
	}
	for i, v := range key {
		if v == nil || !columnLoaded(e, t.primaryKey[i]) {
			return false
		}
	}
	return true
}

// saveIsNew reports whether Save inserts e, Entity::isNew together with
// Table::save's checkExisting: an entity with no key is new; one read or
// saved before (a DirtyTracker that was cleaned) is stored; any other
// entity with a key (built in code, or no DirtyTracker) is new unless a
// row with its key exists; without checkExisting it is new.
func (t *Table[E]) saveIsNew(ctx context.Context, e *E, checkExisting bool) (bool, error) {
	if t.IsNew(e) {
		return true, nil
	}
	if stored(e) {
		return false, nil
	}
	if !checkExisting {
		return true, nil
	}
	key, _ := t.keyValues(e)
	exists, err := t.Exists(ctx, t.keyConditions(key, t.AliasField))
	if err != nil {
		return false, err
	}
	return !exists, nil
}

// write inserts or updates e's row with its dirty columns (columnDirty),
// Table::_insert and Table::_update. An update with no dirty column runs
// no query; an insert with none aborts the save, as _insert returns false.
func (t *Table[E]) write(ctx context.Context, e *E, fields []field, isNew bool, o *saveOptions) error {
	conn, err := t.Connection()
	if err != nil {
		return err
	}
	types, err := t.columnTypes(ctx)
	if err != nil {
		return err
	}
	v := reflect.ValueOf(e).Elem()
	skipped := takeSkipColumns(ctx, e)
	var columns []string
	var values []any
	for i := range fields {
		f := &fields[i]
		if t.isKey(f.column) || skipped[f.column] {
			continue
		}
		fv := v.FieldByIndex(f.index)
		if !o.writeZero[f.column] && !columnDirty(e, fv, f.column, isNew) {
			continue
		}
		value, err := columnValue(fv)
		if err == nil {
			value, err = types.toDatabase(f.column, value)
		}
		if err != nil {
			return fmt.Errorf("%s: %s: %w", t.alias, f.column, err)
		}
		columns = append(columns, f.column)
		values = append(values, value)
	}
	pks, ok := t.keyFields(e)
	if !ok {
		return fmt.Errorf("orm: entity of %s has no field for each primary key column %q", t.alias, t.primaryKey)
	}
	if isNew {
		return t.insert(ctx, conn, types, pks, columns, values)
	}
	if len(columns) == 0 {
		return nil
	}
	if !t.hasKey(e) {
		return fmt.Errorf("orm: %s: all primary key values are needed for updating, the entity is missing one of %q", t.alias, t.primaryKey)
	}
	key, err := t.boundKey(types, pks)
	if err != nil {
		return err
	}
	q := conn.UpdateQuery(t.table)
	for i, c := range columns {
		q.Set(c, values[i])
	}
	// As Table::_update, an update that matches no row (another request
	// deleted it) is not an error: PHP checks only the statement's error code.
	if _, err := q.Where(t.keyConditions(key, unqualified)).Execute(ctx); err != nil {
		return fmt.Errorf("%s: %w", t.alias, err)
	}
	return nil
}

// boundKey returns the values of the key fields pks as the key columns'
// types write them (a binaryuuid key as its 16 bytes), in the key's order.
func (t *Table[E]) boundKey(types *columnTypes, pks []reflect.Value) ([]any, error) {
	key := make([]any, len(pks))
	for i, pk := range pks {
		value, err := columnValue(pk)
		if err == nil {
			value, err = types.toDatabase(t.primaryKey[i], value)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %s: %w", t.alias, t.primaryKey[i], err)
		}
		key[i] = value
	}
	return key, nil
}

// unqualified is a column name as it is: write queries name one table.
func unqualified(column string) string { return column }

// insert inserts a new entity's row, Table::_insert. The key columns the
// entity has a value for are written with the row. A single-column key
// with no value gets one from its column's type when the type makes ids
// (Type.NewID, a UUID for uuid and binaryuuid columns, Table::_newId);
// otherwise the database's generated id is read back into the first key
// field without a value. A composite key makes no ids: each of its
// columns without a value must be auto-incrementing, or the insert fails
// before any query ("some of the primary key values are missing"). A row
// with no column at all is not inserted.
func (t *Table[E]) insert(ctx context.Context, conn *database.Connection, types *columnTypes, pks []reflect.Value, columns []string, values []any) error {
	if len(pks) == 1 && pks[0].IsZero() {
		if typ, ok := types.types[t.primaryKey[0]]; ok {
			if id := typ.NewID(); id != nil {
				if err := assign(pks[0], id); err != nil {
					return fmt.Errorf("%s: primary key: %w", t.alias, err)
				}
			}
		}
	}
	var keyColumns, missing []string
	var keyValues []any
	var generated reflect.Value
	for i, pk := range pks {
		column := t.primaryKey[i]
		if pk.IsZero() {
			missing = append(missing, column)
			if !generated.IsValid() {
				generated = pk
			}
			continue
		}
		value, err := columnValue(pk)
		if err == nil {
			value, err = types.toDatabase(column, value)
		}
		if err != nil {
			return fmt.Errorf("%s: %s: %w", t.alias, column, err)
		}
		keyColumns = append(keyColumns, column)
		keyValues = append(keyValues, value)
	}
	if t.compositeKey() {
		for _, column := range missing {
			if !types.autoIncrement[column] {
				return t.missingKeyError(pks)
			}
		}
	}
	columns = append(keyColumns, columns...)
	values = append(keyValues, values...)
	if len(columns) == 0 {
		return errSaveAborted
	}
	names := make([]any, len(columns))
	row := make(map[string]any, len(columns))
	for i, c := range columns {
		names[i] = c
		row[c] = values[i]
	}
	q := conn.InsertQuery(t.table).Insert(names...).Values(row)
	// An insert that wrote no row (a trigger or rule skipped it) fails
	// the save as a refused one does, Table::_insert's rowCount check:
	// no afterSave, the entity stays new.
	if len(missing) == 0 {
		res, err := q.Execute(ctx)
		if err != nil {
			return fmt.Errorf("%s: %w", t.alias, err)
		}
		if n, err := res.RowsAffected(); err == nil && n == 0 {
			return errSaveAborted
		}
		return nil
	}
	id, err := q.ExecuteID(ctx, missing[0])
	if errors.Is(err, database.ErrNoRowInserted) {
		return errSaveAborted
	}
	if err != nil {
		return fmt.Errorf("%s: %w", t.alias, err)
	}
	if err := assign(generated, id); err != nil {
		return fmt.Errorf("%s: primary key: %w", t.alias, err)
	}
	return nil
}

// missingKeyError is Table::_insert's error for a composite key with a
// column that has no value and is not auto-incrementing: the values the
// entity has (in the key's order), then an empty one for each it lacks,
// and the key's columns.
func (t *Table[E]) missingKeyError(pks []reflect.Value) error {
	var got, empty []string
	for _, pk := range pks {
		if pk.IsZero() {
			empty = append(empty, "")
			continue
		}
		value, _ := columnValue(pk)
		got = append(got, fmt.Sprint(value))
	}
	return fmt.Errorf("orm: %s: cannot insert row, some of the primary key values are missing. Got (%s), expecting (%s)",
		t.alias, strings.Join(append(got, empty...), ", "), strings.Join(t.primaryKey, ", "))
}

// columnValue is the value of an entity field as it is bound to a
// statement: pointers are followed (nil is NULL), a field whose type has
// a Value method (driver.Valuer) is written as it returns, and a zero
// time.Time is NULL.
func columnValue(v reflect.Value) (any, error) {
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil, nil
		}
		v = v.Elem()
	}
	var valuer driver.Valuer
	switch {
	case v.Type().Implements(valuerType):
		valuer = v.Interface().(driver.Valuer)
	case v.CanAddr() && v.Addr().Type().Implements(valuerType):
		valuer = v.Addr().Interface().(driver.Valuer)
	}
	if valuer != nil {
		value, err := valuer.Value()
		if err != nil {
			return nil, fmt.Errorf("%w %s: %w", errConvert, v.Type(), err)
		}
		return value, nil
	}
	if tm, ok := v.Interface().(time.Time); ok && tm.IsZero() {
		return nil, nil
	}
	return v.Interface(), nil
}

// mapUniqueViolationToRuleError maps a database unique-constraint violation
// thrown by write() onto the matching _isUnique application rule on e so
// concurrent unique races report (false, nil) with field validation errors
// rather than a 500 error. Tables or columns without an _isUnique rule return
// false so the database error propagates unchanged.
func (t *Table[E]) mapUniqueViolationToRuleError(
	ctx context.Context,
	conn *database.Connection,
	e *E,
	isNew bool,
	options Options,
	writeErr error,
) bool {
	if !holdsErrors[E]() {
		return false
	}
	t.mu.RLock()
	rules := t.rules
	tblSchema := t.schema
	t.mu.RUnlock()
	if rules == nil {
		return false
	}
	mode := RulesUpdate
	if isNew {
		mode = RulesCreate
	}
	allRules, err := rules.rulesOf(mode)
	if err != nil {
		return false
	}
	var uniqueRules []RuleInvoker[E]
	for _, r := range allRules {
		if r.isUnique() {
			uniqueRules = append(uniqueRules, r)
		}
	}
	if len(uniqueRules) == 0 {
		return false
	}

	// When ctx does not carry an outer transaction (Save's own transaction
	// has already rolled back, avoiding PostgreSQL 25P02 and stale MySQL
	// REPEATABLE READ snapshots), re-check the _isUnique rules against live rows.
	// Only map when live re-evaluation actually fails and records an error.
	if !conn.InTransaction(ctx) {
		scope := maps.Clone(options)
		if scope == nil {
			scope = Options{}
		}
		if _, set := scope["repository"]; !set {
			scope["repository"] = AnyTable(t)
		}
		recorded := false
		for _, r := range uniqueRules {
			ok, rerr := r.invoke(ctx, e, scope)
			if rerr == nil && !ok {
				recorded = true
			}
		}
		return recorded
	}

	// Inside an outer transaction (where executing SQL on an aborted Postgres
	// transaction would hit 25P02 and MySQL REPEATABLE READ may not see newly
	// committed rows), match concrete violated columns from the driver error or
	// an exact constraint/index entry in cached TableSchema metadata. Never
	// guess from dirty fields or substring index names when columns are unknown.
	cols, constraint, isPrimary, ok := database.UniqueViolationTarget(writeErr)
	if !ok {
		return false
	}
	if len(cols) == 0 && tblSchema != nil && constraint != "" {
		if c, cerr := tblSchema.Constraint(constraint); cerr == nil {
			if idx, isIdx := c.(*schema.Index); isIdx {
				cols = idx.Columns
				if idx.Type == schema.ConstraintPrimary {
					isPrimary = true
				}
			}
		} else if idx, ierr := tblSchema.Index(constraint); ierr == nil {
			cols = idx.Columns
		}
	}
	if len(cols) == 0 && isPrimary {
		if tblSchema != nil {
			if pkCols := tblSchema.PrimaryKey(); len(pkCols) > 0 {
				cols = pkCols
			}
		}
		if len(cols) == 0 {
			cols = t.primaryKey
		}
	}
	if len(cols) == 0 {
		return false
	}

	recorded := false
	for _, r := range uniqueRules {
		if len(r.uniqueFields) > 0 {
			if sameColumnSet(r.uniqueFields, cols) {
				r.recordFailure(e, nil)
				recorded = true
			}
		} else if len(cols) == 1 && r.ErrorField != "" && strings.EqualFold(cols[0], r.ErrorField) {
			r.recordFailure(e, nil)
			recorded = true
		}
	}
	return recorded
}

func sameColumnSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for _, ca := range a {
		if !slices.ContainsFunc(b, func(cb string) bool { return strings.EqualFold(ca, cb) }) {
			return false
		}
	}
	for _, cb := range b {
		if !slices.ContainsFunc(a, func(ca string) bool { return strings.EqualFold(ca, cb) }) {
			return false
		}
	}
	return true
}
