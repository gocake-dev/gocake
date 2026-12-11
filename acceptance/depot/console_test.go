package acceptance

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Console commands of the depot: the framework's own (routes, migrations)
// and the application's `stock` commands.

func TestConsoleListsCommands(t *testing.T) {
	out, code := cake(t)
	if code != 0 {
		t.Fatalf("`cake` with no arguments should list the commands and exit 0, got %d:\n%s", code, out)
	}
	for _, name := range []string{"server", "routes", "migrations migrate", "migrations rollback", "migrations status", "stock report", "stock receive"} {
		if !strings.Contains(out, name) {
			t.Fatalf("the command list should include %q:\n%s", name, out)
		}
	}
}

func TestConsoleUnknownCommand(t *testing.T) {
	out, code := cake(t, "nosuchcommand")
	if code == 0 {
		t.Fatalf("an unknown command must exit non-zero:\n%s", out)
	}
	if !strings.Contains(out, "nosuchcommand") {
		t.Fatalf("the error should name the unknown command:\n%s", out)
	}
}

func TestConsoleHelp(t *testing.T) {
	out, code := cake(t, "stock", "receive", "--help")
	if code != 0 || !strings.Contains(out, "Usage") || !strings.Contains(out, "--note") {
		t.Fatalf("`cake stock receive --help` should print usage with its options and exit 0, got %d:\n%s", code, out)
	}
}

func TestConsoleRoutes(t *testing.T) {
	out, code := cake(t, "routes")
	if code != 0 {
		t.Fatalf("`cake routes` exit %d:\n%s", code, out)
	}
	for _, want := range []string{"/api/suppliers", "/api/products", "movements", "/admin/suppliers", "/categories"} {
		if !strings.Contains(out, want) {
			t.Fatalf("`cake routes` should list %q:\n%s", want, out)
		}
	}
}

// `stock receive <sku> <quantity>` records a movement; `stock report` prints
// one line per product with its SKU and stock.
func TestConsoleStockCommands(t *testing.T) {
	supplierID, _ := newSupplier(t)
	id, _, sku := newProduct(t, supplierID)

	if out, code := cake(t, "stock", "receive", sku, "12", "--note", "from the console"); code != 0 {
		t.Fatalf("`cake stock receive` exit %d:\n%s", code, out)
	}
	if out, code := cake(t, "stock", "receive", sku, "-5"); code != 0 {
		t.Fatalf("`cake stock receive` with a negative quantity exit %d:\n%s", code, out)
	}
	p := api(t, "GET", "/api/products/"+id, nil).mustStatus(200).object("product")
	if stock, _ := p["stock"].(float64); stock != 7 {
		t.Fatalf("want stock 7 after receiving 12 and -5, got %v", p["stock"])
	}
	if note := dbQuery(t, "SELECT note FROM stock_movements WHERE product_id = "+id+" AND quantity = 12"); note != "from the console" {
		t.Fatalf("want the note stored, got %q", note)
	}

	out, code := cake(t, "stock", "report")
	if code != 0 {
		t.Fatalf("`cake stock report` exit %d:\n%s", code, out)
	}
	line := regexp.MustCompile(`(?m)^.*` + regexp.QuoteMeta(sku) + `.*\b7\b.*$`)
	if !line.MatchString(out) {
		t.Fatalf("the report should have a line with %s and its stock 7:\n%s", sku, lastLines(out, 15))
	}
}

func TestConsoleStockReceiveErrors(t *testing.T) {
	out, code := cake(t, "stock", "receive", "NO-SUCH-SKU", "1")
	if code == 0 || !strings.Contains(out, "NO-SUCH-SKU") {
		t.Fatalf("an unknown SKU should fail and be named, got exit %d:\n%s", code, out)
	}
	if out, code := cake(t, "stock", "receive"); code == 0 {
		t.Fatalf("missing arguments must exit non-zero:\n%s", out)
	}
	supplierID, _ := newSupplier(t)
	_, _, sku := newProduct(t, supplierID)
	if out, code := cake(t, "stock", "receive", sku, "lots"); code == 0 {
		t.Fatalf("a quantity that is not a number must exit non-zero:\n%s", out)
	}
}

// freshDatabase gives a console command its own empty database, so migration
// commands can be exercised without disturbing the running server.
func freshDatabase(t *testing.T) []string {
	t.Helper()
	var databaseURL string
	if dbKind == "sqlite" {
		databaseURL = "sqlite:///" + filepath.Join(t.TempDir(), "fresh.sqlite")
	} else {
		name := "gocake_acc_" + uniq()
		if out, err := adminSQL("CREATE DATABASE " + name); err != nil {
			t.Fatalf("cannot create database %s: %v\n%s", name, err, out)
		}
		t.Cleanup(func() { adminSQL("DROP DATABASE " + name) })
		for _, e := range appEnv {
			if strings.HasPrefix(e, "DATABASE_URL=") {
				databaseURL = e[len("DATABASE_URL="):strings.LastIndex(e, "/")+1] + name
			}
		}
	}
	out := []string{"DATABASE_URL=" + databaseURL}
	for _, e := range appEnv {
		if !strings.HasPrefix(e, "DATABASE_URL=") {
			out = append(out, e)
		}
	}
	return out
}

var statusLine = regexp.MustCompile(`(?m)^\s*(up|down)\s+\d{14}\s+\S+`)

func migrationStatus(t *testing.T, env []string) (up, down int) {
	t.Helper()
	out, err := command(appDir, env, time.Minute, cakeBin, "migrations", "status")
	if err != nil {
		t.Fatalf("`cake migrations status`: %v\n%s", err, out)
	}
	for _, m := range statusLine.FindAllStringSubmatch(out, -1) {
		if m[1] == "up" {
			up++
		} else {
			down++
		}
	}
	return up, down
}

// migrate, status, rollback of the last migration, rollback to the start,
// and migrate again, as with CakePHP's migrations plugin.
func TestMigrationsRollbackAndStatus(t *testing.T) {
	env := freshDatabase(t)
	run := func(args ...string) string {
		t.Helper()
		out, err := command(appDir, env, 2*time.Minute, cakeBin, args...)
		if err != nil {
			t.Fatalf("`cake %s`: %v\n%s", strings.Join(args, " "), err, out)
		}
		return out
	}

	if up, down := migrationStatus(t, env); up != 0 || down < 3 {
		t.Fatalf("before migrating, every migration is down (want at least 3), got %d up and %d down", up, down)
	}
	run("migrations", "migrate")
	total, down := migrationStatus(t, env)
	if total < 3 || down != 0 {
		t.Fatalf("after migrating, every migration is up, got %d up and %d down", total, down)
	}

	run("migrations", "rollback")
	if up, down := migrationStatus(t, env); up != total-1 || down != 1 {
		t.Fatalf("rollback undoes the last migration only, got %d up and %d down of %d", up, down, total)
	}

	run("migrations", "rollback", "--target", "0")
	if up, down := migrationStatus(t, env); up != 0 || down != total {
		t.Fatalf("rollback --target 0 undoes everything, got %d up and %d down of %d", up, down, total)
	}

	run("migrations", "migrate")
	if up, down := migrationStatus(t, env); up != total || down != 0 {
		t.Fatalf("migrating again brings everything back, got %d up and %d down", up, down)
	}
}
