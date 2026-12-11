package model

import (
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// StockMovementsTable is the gateway to the stock_movements table.
type StockMovementsTable struct {
	*orm.Table[StockMovement]
}

// NewStockMovementsTable returns the stock_movements table on the default
// connection: a movement needs a whole, non-zero quantity, and keeps the
// time it was made.
func NewStockMovementsTable() *StockMovementsTable {
	t := &StockMovementsTable{Table: orm.NewTable[StockMovement](orm.TableConfig{Alias: "StockMovements"})}
	v := validation.NewValidator()
	v.RequirePresence("quantity", validation.On(validation.OnCreate)).
		NotEmptyString("quantity").
		Integer("quantity").
		NotEquals("quantity", 0)
	v.AllowEmptyString("note").
		MaxLength("note", 255)
	t.SetValidator(orm.DefaultValidator, v)
	t.AddBehavior("Timestamp", &orm.TimestampBehavior{Events: map[string][]orm.TimestampField{orm.EventBeforeSave: {{Column: "created", When: orm.New}}}})
	return t
}
