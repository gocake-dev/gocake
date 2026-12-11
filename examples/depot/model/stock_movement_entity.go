package model

import (
	"time"

	"github.com/gocake-dev/gocake/orm"
)

// StockMovement is a row of the stock_movements table: a quantity that
// came into (positive) or went out of (negative) a product's stock.
type StockMovement struct {
	orm.Entity
	ID        int       `json:"id"`
	ProductID int       `json:"product_id"`
	Quantity  int       `json:"quantity"`
	Note      *string   `json:"note"`
	Created   time.Time `json:"created"`
}

// Accessible opens the quantity and the note to request data; the
// product comes from the URL.
func (StockMovement) Accessible() map[string]bool {
	return map[string]bool{"quantity": true, "note": true}
}
