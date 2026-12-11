// Package command holds the depot's own console commands, as CakePHP
// keeps an application's commands in src/Command.
package command

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/gocake-dev/gocake/console"

	"github.com/gocake-dev/gocake/examples/depot/model"
)

// StockReceiveCommand records a stock movement of the product with a
// given SKU: `cake stock receive <sku> <quantity> [--note text]`. A
// negative quantity takes stock out.
type StockReceiveCommand struct {
	console.BaseCommand
	tables *model.Tables
}

// NewStockReceiveCommand returns the command on the depot's tables.
func NewStockReceiveCommand(tables *model.Tables) *StockReceiveCommand {
	return &StockReceiveCommand{tables: tables}
}

// Description describes the command in the help listing.
func (c *StockReceiveCommand) Description() string {
	return "Record a stock movement of a product, found by its SKU."
}

// BuildOptionParser defines the sku and quantity arguments and --note.
func (c *StockReceiveCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description()).
		AddArgument(console.ArgumentConfig{Name: "sku", Required: true, Help: "The SKU of the product."}).
		AddArgument(console.ArgumentConfig{Name: "quantity", Required: true, Help: "How many came in; a negative number for how many went out."}).
		AddOption(console.OptionConfig{Name: "note", Short: "n", Help: "A note kept with the movement."})
}

// Execute records the movement through the stock movements table, so the
// quantity is validated as the API validates it. It fails with code 1
// when no product has the SKU or the movement is invalid.
func (c *StockReceiveCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	sku, err := args.Argument("sku")
	if err != nil {
		return console.CodeError, err
	}
	quantity, err := args.Argument("quantity")
	if err != nil {
		return console.CodeError, err
	}
	details := c.tables.ProductDetails
	detail, err := details.Find().Where(map[string]any{details.AliasField("sku"): sku}).First(ctx)
	if err != nil {
		return console.CodeError, err
	}
	if detail == nil {
		return console.CodeError, io.Abort(fmt.Sprintf("No product has the SKU `%s`.", sku), console.CodeError)
	}

	data := map[string]any{"quantity": quantity}
	if args.HasOption("note") {
		note, err := args.Option("note")
		if err != nil {
			return console.CodeError, err
		}
		data["note"] = note
	}
	movements := c.tables.StockMovements
	movement, err := movements.NewEntity(ctx, data)
	if err != nil {
		return console.CodeError, err
	}
	movement.ProductID = detail.ProductID
	movement.SetDirty("product_id", true)
	saved, err := movements.Save(ctx, movement)
	if err != nil {
		return console.CodeError, err
	}
	if !saved {
		errs := movement.Errors()
		for _, field := range slices.Sorted(maps.Keys(errs)) {
			for _, e := range errs[field] {
				io.Error(fmt.Sprintf("%s: %s", field, e.Message))
			}
		}
		return console.CodeError, io.Abort("The stock movement could not be saved.", console.CodeError)
	}
	io.Success(fmt.Sprintf("Recorded %s of `%s`.", quantity, sku))
	return console.CodeSuccess, nil
}
