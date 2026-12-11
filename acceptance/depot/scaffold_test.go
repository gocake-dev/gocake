package acceptance

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Scaffolding, as CakePHP 2 had it (lib/Cake/Controller/Scaffold.php): a
// controller that only says "scaffold" gets index, view, add, edit and delete
// pages at request time, built from the table's schema and associations, with
// no action methods and no templates in the application.
//
// The depot scaffolds three controllers:
//
//	/categories         plain scaffold; its view template is overridden
//	/products           plain scaffold; shows the belongsTo supplier
//	/admin/suppliers    prefix scaffold, as `$scaffold = 'admin'` was

func (p *page) mustSeeFold(subs ...string) *page {
	p.b.t.Helper()
	text := strings.ToLower(p.text())
	for _, s := range subs {
		if !strings.Contains(text, strings.ToLower(s)) {
			p.fail("the page should show %q (in any letter case)", s)
		}
	}
	return p
}

func (p *page) hasLinkText(text string) bool {
	for _, l := range p.links() {
		if strings.EqualFold(strings.TrimSpace(l.text), text) {
			return true
		}
	}
	return false
}

// scaffoldAdd creates a category through the scaffolded add form.
func scaffoldAdd(t *testing.T, b *browser, name string) string {
	t.Helper()
	f := b.get("/categories/add").mustStatus(200).formAt("/categories/add").mustHave("_csrfToken", "name", "group", "order")
	p := f.set("name", name).set("group", "scaffold").set("order", "4").submit()
	p.mustRedirectTo("/categories").follow().mustStatus(200).mustSeeFold("category has been saved")
	id := dbQuery(t, "SELECT id FROM categories WHERE name = '"+name+"'")
	if id == "" {
		t.Fatalf("the category %q was not saved", name)
	}
	return id
}

func TestScaffoldIndexListsRecords(t *testing.T) {
	b := newBrowser(t)
	name := "Scaffolded " + uniq()
	id := scaffoldAdd(t, b, name)
	// The newest record first, so the page is the same however many exist.
	p := b.get("/categories?sort=id&direction=desc").mustStatus(200)
	if !p.hasHeading("Categories") {
		p.fail("the scaffold index is headed with the plural human name, \"Categories\"")
	}
	p.mustSee(name)
	// One sortable column per field of the table's schema.
	for _, column := range []string{"Id", "Name", "Group", "Order"} {
		if !p.hasLinkText(column) {
			p.fail("want a sort link for the column %q", column)
		}
	}
	for _, path := range []string{"/categories/add", "/categories/view/" + id, "/categories/edit/" + id} {
		if !p.hasLinkTo(path) {
			p.fail("the scaffold index should link to %s", path)
		}
	}
	if !p.hasFormAt("/categories/delete/" + id) {
		p.fail("delete is a POST form (postLink) to /categories/delete/%s, not a link", id)
	}
	if !p.hasLinkText("New Category") {
		p.fail("want a \"New Category\" action link")
	}
}

func TestScaffoldIndexSortsAndPaginates(t *testing.T) {
	b := newBrowser(t)
	prefix := "Paged " + uniq() + " "
	for _, letter := range []string{"b", "a", "c"} {
		scaffoldAdd(t, b, prefix+letter)
	}
	p := b.get("/categories?sort=name&direction=desc&limit=100").mustStatus(200)
	text := p.text()
	a, c := strings.Index(text, prefix+"a"), strings.Index(text, prefix+"c")
	if a < 0 || c < 0 || c > a {
		p.fail("sorted by name descending, %q should come before %q", prefix+"c", prefix+"a")
	}
	b.get("/categories?page=999999").mustStatus(404)
}

// The add form has one input per column, without the primary key and the
// timestamps, and is protected like any form.
func TestScaffoldAddForm(t *testing.T) {
	b := newBrowser(t)
	f := b.get("/categories/add").mustStatus(200).formAt("/categories/add").mustHave("_csrfToken", "name", "group", "order")
	for _, hidden := range []string{"id", "created", "modified"} {
		if f.has(hidden) {
			t.Fatalf("the scaffold form should not offer the field %q", hidden)
		}
	}
	b.post("/categories/add", url.Values{"name": {"No token " + uniq()}}).mustStatus(403)
	// The table's validator applies: the name is required.
	p := b.get("/categories/add").formAt("/categories/add").set("name", "").submit().mustStatus(200)
	p.mustSeeFold("please correct errors below")
}

func TestScaffoldViewEditDelete(t *testing.T) {
	b := newBrowser(t)
	name := "Lifecycle " + uniq()
	id := scaffoldAdd(t, b, name)

	b.get("/categories/view/" + id).mustStatus(200).mustSee(name)

	f := b.get("/categories/edit/" + id).mustStatus(200).formAt("/categories/edit/" + id)
	if f.value("name") != name || f.value("order") != "4" {
		t.Fatalf("the edit form should be filled with the record, got name %q and order %q", f.value("name"), f.value("order"))
	}
	renamed := "Renamed " + uniq()
	f.set("name", renamed).submit().mustRedirectTo("/categories").follow().mustStatus(200).mustSeeFold("category has been updated")
	b.get("/categories/view/" + id).mustStatus(200).mustSee(renamed).mustNotSee(name)

	// Delete is POST only.
	b.get("/categories/delete/" + id).mustStatus(405)
	if dbQuery(t, "SELECT COUNT(*) FROM categories WHERE id = "+id) != "1" {
		t.Fatal("a GET deleted the record")
	}
	b.post("/categories/delete/"+id, url.Values{}).mustStatus(403)
	del := b.get("/categories/edit/" + id).mustStatus(200).formAt("/categories/delete/" + id)
	del.submit().mustRedirectTo("/categories").follow().mustStatus(200).mustSeeFold("category with id: " + id + " has been deleted")
	b.get("/categories/view/" + id).mustStatus(404)
	b.get("/categories/edit/" + id).mustStatus(404)
}

func TestScaffoldMissingRecordAndAction(t *testing.T) {
	b := newBrowser(t)
	b.get("/categories/view/99999999").mustStatus(404)
	b.get("/categories/edit/99999999").mustStatus(404)
	b.get("/categories/view/abc").mustStatus(404)
	b.get("/categories/nosuchaction").mustStatus(404)
}

// An application overrides a scaffold template per controller
// (templates/Categories/scaffold.view.*) without writing the action.
func TestScaffoldTemplateOverride(t *testing.T) {
	b := newBrowser(t)
	id := scaffoldAdd(t, b, "Overridden "+uniq())
	b.get("/categories/view/" + id).mustStatus(200).mustSee("Category card")
	sid, _ := newSupplier(t)
	pid, _, _ := newProduct(t, sid)
	b.get("/products/view/" + pid).mustStatus(200).mustNotSee("Category card")
}

// A belongsTo column shows the related record's display field as a link to
// its own scaffold, and the form offers the related records in a select.
func TestScaffoldUsesAssociations(t *testing.T) {
	b := newBrowser(t)
	supplierID, supplierName := newSupplier(t)
	productID, productName, _ := newProduct(t, supplierID)

	view := b.get("/products/view/"+productID).mustStatus(200).mustSee(productName, supplierName)
	if !view.hasLinkTo("/admin/suppliers/view/"+supplierID) && !view.hasLinkTo("/suppliers/view/"+supplierID) {
		view.fail("the supplier's name should link to the supplier")
	}
	// hasMany and belongsToMany records are listed under "Related ...".
	view.mustSeeFold("related stock movements", "related categories")

	f := b.get("/products/edit/"+productID).mustStatus(200).formAt("/products/edit/"+productID).mustHave("name", "price", "supplier_id")
	if f.value("supplier_id") != supplierID {
		t.Fatalf("the supplier select should have the product's supplier (%s) selected, got %q", supplierID, f.value("supplier_id"))
	}
	b.get("/products/add").mustStatus(200).mustSee(supplierName)

	otherID, _ := newSupplier(t)
	f.set("supplier_id", otherID).submit().mustRedirectTo("/products")
	if got := dbQuery(t, "SELECT supplier_id FROM products WHERE id = "+productID); got != otherID {
		t.Fatalf("want supplier_id %s after the edit, got %s", otherID, got)
	}
}

// Prefix scaffolding: the Admin/Suppliers controller is scaffolded under
// /admin, and there is no unprefixed /suppliers.
func TestScaffoldUnderAdminPrefix(t *testing.T) {
	b := newBrowser(t)
	name := "Admin made " + uniq()
	f := b.get("/admin/suppliers/add").mustStatus(200).formAt("/admin/suppliers/add").mustHave("name", "email")
	f.set("name", name).set("email", uniq()+"@example.com").submit().mustRedirectTo("/admin/suppliers").follow().mustStatus(200).mustSee(name)
	id := dbQuery(t, "SELECT id FROM suppliers WHERE name = '"+name+"'")
	b.get("/admin/suppliers/view/" + id).mustStatus(200).mustSee(name).mustSeeFold("related products")
	if p := b.get("/admin/suppliers?sort=id&direction=desc"); !p.hasLinkTo("/admin/suppliers/edit/" + id) {
		p.fail("links inside a prefix scaffold stay inside the prefix")
	}
	b.get("/suppliers").mustStatus(404)
}

// Scaffold pages escape what they show.
func TestScaffoldEscapesOutput(t *testing.T) {
	b := newBrowser(t)
	marker := uniq()
	id := scaffoldAdd(t, b, `<script>alert("`+marker+`")</script>`)
	for _, path := range []string{"/categories?sort=id&direction=desc", "/categories/view/" + id, "/categories/edit/" + id} {
		b.get(path).mustStatus(200).mustNotContainRaw(`<script>alert("` + marker)
	}
}

func TestScaffoldHostileInput(t *testing.T) {
	b := newBrowser(t)
	token := b.get("/categories/add").mustStatus(200).formAt("/categories/add").value("_csrfToken")
	for _, body := range []string{
		"name" + strings.Repeat("[]", 20000) + "=1",
		"name[a][b]=1&group[]=2&order=notanumber",
		"order=99999999999999999999999999&name=x",
		"id=1&name=" + uniq(),
	} {
		req, _ := http.NewRequest(http.MethodPost, baseURL+"/categories/add", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-CSRF-Token", token)
		resp, err := b.client.Do(req)
		if err != nil {
			t.Fatalf("POST /categories/add: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode >= 500 {
			t.Fatalf("POST /categories/add with %q answered %d", truncate(body, 60), resp.StatusCode)
		}
	}
	mustBeAlive(t)
}
