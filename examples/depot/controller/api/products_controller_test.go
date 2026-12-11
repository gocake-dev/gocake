package api

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	migration "github.com/gocake-dev/gocake/migrations"

	depotmigrations "github.com/gocake-dev/gocake/examples/depot/config/migrations"
	"github.com/gocake-dev/gocake/examples/depot/model"
)

// migrated makes dsn the default connection, migrates the depot's schema
// into it and returns its tables and connection.
func migrated(t *testing.T, dsn string) (*model.Tables, *database.Connection) {
	t.Helper()
	config, err := datasource.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop("default")
	if err := datasource.SetConfig("default", config); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop("default") })
	c, err := datasource.Get("default")
	if err != nil {
		t.Fatal(err)
	}
	conn := c.(*database.Connection)
	adapter, err := migration.NewAdapter(conn, "")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := adapter.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	out := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, out, consoletest.NewStubInput())
	if err := migration.NewManager(adapter, depotmigrations.Source(), io).Migrate(ctx, migration.MigrateOptions{}); err != nil {
		t.Fatalf("migrate: %v\n%s", err, out.Output())
	}
	return model.NewTables(), conn
}

// productsController returns the API products controller with a request
// whose parsed body is body.
func productsController(t *testing.T, tables *model.Tables, method string, body map[string]any) *ProductsController {
	t.Helper()
	req, err := cakehttp.NewServerRequestFromConfig(cakehttp.ServerRequestConfig{URL: "/api/products", Method: method})
	if err != nil {
		t.Fatal(err)
	}
	c := &ProductsController{Products: tables.Products}
	c.SetRequest(req.WithParsedBody(body))
	c.SetResponse(cakehttp.NewResponse())
	return c
}

// categoryName reads the stored name of category id.
func categoryName(t *testing.T, tables *model.Tables, id int) string {
	t.Helper()
	category, err := tables.Categories.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return category.Name
}

// The API links a product to existing categories; it is not a way to
// edit them. Category opens its name to request data, so a keyed row in
// "categories" would patch and save the stored category (the
// Marshaller's belongsToMany merge) unless the action marshals the
// association with OnlyIDs: rows beside "_ids" are then ignored, on Add
// and on Edit alike (REV-111).
func TestProductCategoriesLinkByIDOnly(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		tables, conn := migrated(t, dsn)
		ctx := context.Background()
		for _, stmt := range []string{
			"INSERT INTO suppliers (name, email) VALUES ('Acme', 'acme@example.com')",
			"INSERT INTO categories (name, " + conn.Driver().QuoteIdentifier("group") + ", " + conn.Driver().QuoteIdentifier("order") + ") VALUES ('Tools', 'g', 1)",
			"INSERT INTO categories (name, " + conn.Driver().QuoteIdentifier("group") + ", " + conn.Driver().QuoteIdentifier("order") + ") VALUES ('Garden', 'g', 2)",
		} {
			if _, err := conn.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}

		add := productsController(t, tables, "POST", map[string]any{
			"name": "Hammer", "price": "9.50", "supplier_id": 1,
			"categories": []any{map[string]any{"id": 1, "name": "Renamed"}},
		})
		if err := add.Add(ctx); err != nil {
			t.Fatal(err)
		}
		if status := add.Response().StatusCode(); status != 201 {
			t.Fatalf("Add answered %d, want 201", status)
		}
		if got := categoryName(t, tables, 1); got != "Tools" {
			t.Errorf("after Add, category 1 is named %q, want Tools", got)
		}

		edit := productsController(t, tables, "PATCH", map[string]any{
			"categories": map[string]any{"_ids": []any{2}, "0": map[string]any{"id": 2, "name": "Renamed"}},
		})
		if err := edit.Edit(ctx, 1); err != nil {
			t.Fatal(err)
		}
		if got := categoryName(t, tables, 2); got != "Garden" {
			t.Errorf("after Edit, category 2 is named %q, want Garden", got)
		}
		product, err := tables.Products.Find().Contain("Categories").
			Where(map[string]any{"Products.id": 1}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(product.Categories) != 1 || product.Categories[0].ID != 2 {
			t.Errorf("after Edit, product categories = %+v, want category 2 only", product.Categories)
		}
	})
}
