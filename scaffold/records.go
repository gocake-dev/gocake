package scaffold

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/utility"
)

// Field is one column of a record as a scaffold page shows it.
type Field struct {
	// Name is the column ("supplier_id"), Label its humanized name
	// ("Supplier Id"), Value its value as text ("" for NULL). A belongsTo
	// foreign key is labelled with the association ("Supplier") and its
	// Value is the related record's display field, linked by URL to that
	// record's scaffold view.
	Name, Label, Value string
	URL                string
}

// Record is one entity as the scaffold pages show it: the entity
// itself, its primary key as text, its fields in the table's column
// order, and the URLs of its view, edit and delete actions (EditURL and
// DeleteURL are "" when the scaffold does not serve the action).
type Record struct {
	Entity                      any
	Key                         string
	Fields                      []Field
	ViewURL, EditURL, DeleteURL string
}

// record prepares entity for the pages, with its belongsTo keys shown
// as the related records when their association is readable. The URLs of
// the write actions the scaffold's policy does not serve are left empty,
// so the pages offer no control for them.
func (s *Scaffold[E]) record(r *request, entity *E) (Record, error) {
	rec, err := recordWithOptions(r.fields, s.primaryKey, r.self, entity, r.readAssocs, s.FieldFormatters, true)
	if err != nil {
		return Record{}, err
	}
	if !r.canEdit {
		rec.EditURL = ""
	}
	if !r.canDelete {
		rec.DeleteURL = ""
	}
	return rec, nil
}

func (s *Scaffold[E]) recordForExport(r *request, entity *E) (Record, error) {
	return recordWithOptions(r.fields, s.primaryKey, r.self, entity, r.readAssocs, s.FieldFormatters, false)
}

// record prepares entity, a record of a table with the given columns and
// primary key whose pages link reaches. A column that is the foreign key
// of one of the belongsTo assocs shows the associated entity's display
// field, linked to its view, as view.ctp does.
func record(columns []schema.Column, primaryKey string, link linker, entity any, assocs []association, formatters map[string]func(any) string) (Record, error) {
	return recordWithOptions(columns, primaryKey, link, entity, assocs, formatters, true)
}

func recordWithOptions(columns []schema.Column, primaryKey string, link linker, entity any, assocs []association, formatters map[string]func(any) string, includeLinks bool) (Record, error) {
	key, err := recordValue(entity, primaryKey)
	if err != nil {
		return Record{}, err
	}
	rec := Record{Entity: entity, Key: display(key), Fields: make([]Field, len(columns))}
	for i, col := range columns {
		v, err := recordValue(entity, col.Name)
		if err != nil {
			return Record{}, err
		}
		val := displayColumn(v, col)
		if fn := formatters[col.Name]; fn != nil {
			val = fn(v)
		}
		rec.Fields[i] = Field{Name: col.Name, Label: utility.Humanize(col.Name, "_"), Value: val}
		for _, a := range assocs {
			if a.Type() != orm.ManyToOne || a.info.ForeignKey != col.Name {
				continue
			}
			rec.Fields[i].Label = utility.Humanize(utility.Underscore(a.Property()), "_")
			if targets := a.Associated(entity); len(targets) == 1 {
				name, err := recordValue(targets[0], a.info.DisplayField)
				if err != nil {
					return Record{}, err
				}
				rec.Fields[i].Value = display(name)
				if includeLinks {
					id, err := recordValue(targets[0], a.info.PrimaryKey)
					if err != nil {
						return Record{}, err
					}
					rec.Fields[i].URL, err = a.link.urlE("view", display(id))
					if err != nil {
						return Record{}, err
					}
				}
			}
			break
		}
	}
	if includeLinks {
		for _, dest := range []struct {
			action string
			url    *string
		}{{"view", &rec.ViewURL}, {"edit", &rec.EditURL}, {"delete", &rec.DeleteURL}} {
			if *dest.url, err = link.urlE(dest.action, rec.Key); err != nil {
				return Record{}, err
			}
		}
	}
	return rec, nil
}

// recordValue distinguishes a missing entity property from a SQL NULL.
func recordValue(entity any, column string) (any, error) {
	value, ok := orm.ColumnValue(entity, column)
	if !ok {
		return nil, fmt.Errorf("scaffold: cannot read column %q from %T", column, entity)
	}
	return value, nil
}

// display writes a column value as the pages show it: NULL as "", a time
// as "2006-01-02 15:04:05", a database.Date as "2006-01-02".
func display(v any) string {
	return displayColumn(v, schema.Column{})
}

// displayColumn formats v for display according to its schema column
// metadata: date columns as "2006-01-02", time columns as "15:04:05",
// other times as "2006-01-02 15:04:05", and decimal columns with declared
// precision padded to their scale (e.g. DECIMAL(12, 2) "4800" -> "4800.00").
func displayColumn(v any, col schema.Column) string {
	if col.Type == schema.TypeDecimal && col.Precision != nil && *col.Precision > 0 {
		if formatted, ok := formatDecimalScale(v, *col.Precision); ok {
			return formatted
		}
	}
	switch v := v.(type) {
	case nil:
		return ""
	case time.Time:
		return formatDisplayTime(v, col.Type)
	case *time.Time:
		if v == nil {
			return ""
		}
		return formatDisplayTime(*v, col.Type)
	case database.Date:
		if v.IsZero() {
			return ""
		}
		return v.String()
	case *database.Date:
		if v == nil || v.IsZero() {
			return ""
		}
		return v.String()
	case database.TimeOfDay:
		return v.String()
	case *database.TimeOfDay:
		if v == nil {
			return ""
		}
		return v.String()
	case json.RawMessage:
		return string(v)
	case *json.RawMessage:
		if v == nil {
			return ""
		}
		return string(*v)
	case []byte:
		return string(v)
	default:
		return fmt.Sprint(v)
	}
}

// formatDecimalScale pads a decimal string/number to at least scale
// fractional digits without float precision loss.
func formatDecimalScale(v any, scale int) (string, bool) {
	var raw string
	switch x := v.(type) {
	case nil:
		return "", true
	case string:
		raw = strings.TrimSpace(x)
	case *string:
		if x == nil {
			return "", true
		}
		raw = strings.TrimSpace(*x)
	case []byte:
		raw = strings.TrimSpace(string(x))
	case float64:
		return strconv.FormatFloat(x, 'f', scale, 64), true
	case float32:
		return strconv.FormatFloat(float64(x), 'f', scale, 32), true
	case int:
		raw = strconv.Itoa(x)
	case int64:
		raw = strconv.FormatInt(x, 10)
	default:
		return "", false
	}
	if raw == "" {
		return "", true
	}
	sign := ""
	body := raw
	if body[0] == '+' || body[0] == '-' {
		sign, body = body[:1], body[1:]
	}
	intPart, fracPart, hasDot := strings.Cut(body, ".")
	if intPart == "" && !hasDot {
		return "", false
	}
	for _, r := range intPart {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	for _, r := range fracPart {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	if intPart == "" {
		intPart = "0"
	}
	if len(fracPart) < scale {
		fracPart += strings.Repeat("0", scale-len(fracPart))
	}
	return sign + intPart + "." + fracPart, true
}

func formatDisplayTime(t time.Time, colType string) string {
	if t.IsZero() {
		return ""
	}
	switch colType {
	case schema.TypeDate:
		return t.Format(time.DateOnly)
	case schema.TypeTime:
		return t.Format(time.TimeOnly)
	}
	return t.Format(time.DateTime)
}
