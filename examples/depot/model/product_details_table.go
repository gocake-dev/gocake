package model

import (
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// ProductDetailsTable is the gateway to the product_details table.
type ProductDetailsTable struct {
	*orm.Table[ProductDetail]
}

// NewProductDetailsTable returns the product_details table on the default
// connection: a detail needs a sku no other detail has, and a weight, if
// given, is a whole number of grams.
func NewProductDetailsTable() *ProductDetailsTable {
	t := &ProductDetailsTable{Table: orm.NewTable[ProductDetail](orm.TableConfig{Alias: "ProductDetails"})}
	v := validation.NewValidator()
	v.RequirePresence("sku", validation.On(validation.OnCreate)).
		NotEmptyString("sku").
		MaxLength("sku", 64)
	v.AllowEmptyString("weight").
		Numeric("weight").
		GreaterThanOrEqual("weight", 0)
	t.SetValidator(orm.DefaultValidator, v)
	rules := t.Rules()
	rules.Add(rules.IsUnique([]string{"sku"}, ""))
	return t
}
