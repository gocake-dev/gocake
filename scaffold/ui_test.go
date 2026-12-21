package scaffold_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/scaffold"
)

// ScaffoldFlag is a row of a table with a boolean column.
type ScaffoldFlag struct {
	orm.Entity
	ID     int
	Title  string
	Active bool
}

type scaffoldFlagController struct {
	controller.BaseController
	*scaffold.Scaffold[ScaffoldFlag]
}

// flagFixture creates scaffold_flags with one row, Active true.
func flagFixture(t *testing.T) *orm.Table[ScaffoldFlag] {
	t.Helper()
	name := "scaffold_" + strings.ReplaceAll(t.Name(), "/", "_")
	config, err := datasource.ParseDSN(testdb.New(t, "sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if err := datasource.SetConfig(name, config); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })
	c, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"CREATE TABLE scaffold_flags (id INTEGER PRIMARY KEY AUTOINCREMENT, title VARCHAR(255) NOT NULL, active BOOLEAN NOT NULL DEFAULT 0)",
		"INSERT INTO scaffold_flags (title, active) VALUES ('First', 1)",
	} {
		if _, err := c.(*database.Connection).Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	return orm.NewTable[ScaffoldFlag](orm.TableConfig{Alias: "ScaffoldFlags", Table: "scaffold_flags", Connection: name})
}

// A boolean column is a checkbox in the scaffold's forms, as FormHelper's
// _inputType makes a boolean schema column one: a text input would ask
// the reader to type "1". The hidden "0" before it makes an unticked box
// save false.
func TestScaffoldBooleanColumnIsACheckbox(t *testing.T) {
	table := flagFixture(t)
	s := newSiteWith(t, nil, func() controller.Controller {
		return &scaffoldFlagController{Scaffold: opened(t, table, scaffold.New(table))}
	})
	resp, _, err := s.do(t, http.MethodGet, "/scaffold-mock/edit/1", nil)
	if err != nil {
		t.Fatal(err)
	}
	body := string(resp.Body())
	for _, want := range []string{
		`<input type="hidden" name="active" value="0"`,
		`<input type="checkbox" name="active" value="1" id="active" checked="checked">`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("edit form lacks %s:\n%s", want, body)
		}
	}

	if _, _, err := s.do(t, http.MethodPost, "/scaffold-mock/edit/1", url.Values{"title": {"First"}, "active": {"0"}}); err != nil {
		t.Fatal(err)
	}
	got, err := table.Get(context.Background(), 1)
	if err != nil || got.Active {
		t.Fatalf("after unticking: %+v, %v", got, err)
	}
	if _, _, err := s.do(t, http.MethodPost, "/scaffold-mock/add", url.Values{"title": {"Second"}, "active": {"0", "1"}}); err != nil {
		t.Fatal(err)
	}
	got, err = table.Get(context.Background(), 2)
	if err != nil || !got.Active {
		t.Fatalf("added ticked: %+v, %v", got, err)
	}
}

// Deleting asks first, as CakePHP 2's scaffold postLink did, but through
// data-confirm-message on a POST button, so the page has no inline
// handler under the bootstrap template set (view.ConfirmScript asks).
func TestScaffoldDeleteAsksFirst(t *testing.T) {
	table := flagFixture(t)
	s := newSiteWith(t, nil, func() controller.Controller {
		return &scaffoldFlagController{Scaffold: opened(t, table, scaffold.New(table))}
	})
	for _, target := range []string{"/scaffold-mock", "/scaffold-mock/view/1"} {
		resp, _, err := s.do(t, http.MethodGet, target, nil)
		if err != nil {
			t.Fatal(err)
		}
		if body := string(resp.Body()); !strings.Contains(body, `data-confirm-message="Are you sure you want to delete # 1?"`) {
			t.Errorf("%s: no confirmation on delete:\n%s", target, body)
		}
	}
}

// ScaffoldIntFlag reads the same table with the boolean column as an int,
// as an application may.
type ScaffoldIntFlag struct {
	orm.Entity
	ID     int
	Title  string
	Active int
}

type scaffoldIntFlagController struct {
	controller.BaseController
	*scaffold.Scaffold[ScaffoldIntFlag]
}

// The control follows the column's schema type, not only the Go field's,
// as _inputType reads the table schema.
func TestScaffoldBooleanSchemaColumnIsACheckbox(t *testing.T) {
	flagFixture(t)
	table := orm.NewTable[ScaffoldIntFlag](orm.TableConfig{Alias: "ScaffoldFlags", Table: "scaffold_flags", Connection: "scaffold_" + t.Name()})
	s := newSiteWith(t, nil, func() controller.Controller {
		return &scaffoldIntFlagController{Scaffold: opened(t, table, scaffold.New(table))}
	})
	resp, _, err := s.do(t, http.MethodGet, "/scaffold-mock/add", nil)
	if err != nil {
		t.Fatal(err)
	}
	if body := string(resp.Body()); !strings.Contains(body, `<input type="checkbox" name="active" value="1"`) {
		t.Errorf("add form has no checkbox:\n%s", body)
	}
}
