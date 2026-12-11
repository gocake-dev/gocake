package model

import (
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// ProductsTable is the gateway to the products table.
type ProductsTable struct {
	*orm.Table[Product]
}

// NewProductsTable returns the products table on the default connection:
// products belong to a supplier that must exist, have one detail and many
// stock movements that are deleted with them, belong to many categories
// through categories_products (saving a product makes its links match
// its categories), are validated and keep their created and modified
// times.
func NewProductsTable(suppliers *SuppliersTable, details *ProductDetailsTable, categories *CategoriesTable, movements *StockMovementsTable) *ProductsTable {
	t := &ProductsTable{Table: orm.NewTable[Product](orm.TableConfig{Alias: "Products"})}
	orm.AddBelongsTo(t.Table, "Suppliers", suppliers.Table, orm.BelongsToConfig{})
	orm.AddHasOne(t.Table, "ProductDetails", details.Table, orm.HasOneConfig{Dependent: true})
	orm.AddBelongsToMany(t.Table, "Categories", categories.Table, orm.BelongsToManyConfig{
		ForeignKey: "product_id", TargetForeignKey: "category_id",
	})
	orm.AddHasMany(t.Table, "StockMovements", movements.Table, orm.HasManyConfig{Dependent: true})
	t.SetValidator(orm.DefaultValidator, t.validationDefault(validation.NewValidator()))
	t.buildRules(t.Rules())
	t.AddBehavior("Timestamp", &orm.TimestampBehavior{})
	return t
}

// FindWithStock finds products with their stock movements and the stock,
// the sum of the movements' quantities, CakePHP's custom finder with a
// result formatter for a virtual field.
func (t *ProductsTable) FindWithStock() *orm.Query[Product] {
	return t.Find().Contain("StockMovements").FormatResults(sumStock, orm.FormatAppend)
}

// sumStock sets each product's Stock to the sum of its movements.
func sumStock(products []Product, _ orm.AnyQuery) []Product {
	for i := range products {
		products[i].Stock = 0
		for _, m := range products[i].StockMovements {
			products[i].Stock += m.Quantity
		}
	}
	return products
}

// buildRules wants the supplier_id to name a supplier.
func (t *ProductsTable) buildRules(rules *orm.RulesChecker[Product]) {
	rules.Add(rules.ExistsIn([]string{"supplier_id"}, "Suppliers", ""))
}

// validationDefault wants a name, a supplier and a price that is a
// decimal number of at least zero.
func (t *ProductsTable) validationDefault(v *validation.Validator) *validation.Validator {
	v.RequirePresence("name", validation.On(validation.OnCreate)).
		NotEmptyString("name").
		MaxLength("name", 255)
	v.RequirePresence("price", validation.On(validation.OnCreate)).
		NotEmptyString("price").
		Decimal("price", validation.AnyPlaces).
		GreaterThanOrEqual("price", 0)
	v.RequirePresence("supplier_id", validation.On(validation.OnCreate)).
		NotEmptyString("supplier_id")
	return v
}
