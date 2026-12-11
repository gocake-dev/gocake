package command

import (
	"context"
	"strconv"

	"github.com/gocake-dev/gocake/console"

	"github.com/gocake-dev/gocake/examples/depot/model"
)

// StockReportCommand prints every product with its SKU and stock, the sum
// of its movements: `cake stock report`.
type StockReportCommand struct {
	console.BaseCommand
	tables *model.Tables
}

// NewStockReportCommand returns the command on the depot's tables.
func NewStockReportCommand(tables *model.Tables) *StockReportCommand {
	return &StockReportCommand{tables: tables}
}

// Description describes the command in the help listing.
func (c *StockReportCommand) Description() string {
	return "Print the stock of every product."
}

// BuildOptionParser describes the command; it takes no arguments.
func (c *StockReportCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description())
}

// Execute prints a table of the products, ordered by id: id, SKU, name
// and stock, the stock aligned right.
func (c *StockReportCommand) Execute(ctx context.Context, _ *console.Arguments, io *console.ConsoleIo) (int, error) {
	products := c.tables.Products
	rows, err := products.FindWithStock().Contain("ProductDetails").
		OrderByAsc(products.AliasField("id")).All(ctx)
	if err != nil {
		return console.CodeError, err
	}
	if len(rows) == 0 {
		io.Out("There are no products.")
		return console.CodeSuccess, nil
	}
	table := [][]string{{"ID", "SKU", "Name", "Stock"}}
	for _, p := range rows {
		sku := ""
		if p.ProductDetail != nil {
			sku = p.ProductDetail.Sku
		}
		table = append(table, []string{
			strconv.Itoa(p.ID), sku, p.Name,
			"<text-right>" + strconv.Itoa(p.Stock) + "</text-right>",
		})
	}
	if err := console.NewTableHelper(io).Output(table); err != nil {
		return console.CodeError, err
	}
	return console.CodeSuccess, nil
}
