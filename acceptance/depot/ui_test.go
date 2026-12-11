package acceptance

import "testing"

// UI-04: scaffolded pages use the default look with no template in the
// application: layout, self-hosted assets, table, buttons.
func TestUIScaffoldPagesAreStructuredAndSelfHosted(t *testing.T) {
	uiPages(t, newBrowser(t), "/categories", "/categories/add", "/products", "/products/add", "/admin/suppliers", "/admin/suppliers/add")
}

func TestUIScaffoldIndexIsATable(t *testing.T) {
	p := newBrowser(t).get("/categories").mustStatus(200)
	tables := p.elements("table")
	if len(tables) != 1 || !hasClass(tables[0], "table") {
		p.fail("want one <table class=\"table ...\">")
	}
	if len(p.withClass("table-responsive")) == 0 {
		p.fail("the table is not inside a .table-responsive wrapper")
	}
	add := false
	for _, a := range p.elements("a") {
		if href, _ := attr(a, "href"); href == "/categories/add" && hasClass(a, "btn") {
			add = true
		}
	}
	if !add {
		p.fail("the link to /categories/add is not a button (class btn)")
	}
}

func TestUIScaffoldFormsAreLabelledAndStyled(t *testing.T) {
	b := newBrowser(t)
	b.get("/categories/add").mustStatus(200).mustHaveStyledForm("/categories/add")
	b.get("/products/add").mustStatus(200).mustHaveStyledForm("/products/add")
	b.get("/admin/suppliers/add").mustStatus(200).mustHaveStyledForm("/admin/suppliers/add")
}

func TestUIScaffoldValidationErrorsAreMarked(t *testing.T) {
	b := newBrowser(t)
	f := b.get("/categories/add").mustStatus(200).formAt("/categories/add")
	p := f.set("name", "").submit().mustStatus(200)
	p.mustMarkInvalid("name", "This field cannot be left empty")
}

func TestUIErrorPagesAreStyled(t *testing.T) {
	p := newBrowser(t).get("/categories/view/999999").mustStatus(404)
	p.mustLoadOnlyLocalAssets()
}
