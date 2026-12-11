package acceptance

import (
	"strings"
	"testing"
)

// UI-01, UI-02: every page of the blog uses the default layout and loads
// only assets the application serves, Bootstrap 5 among them.
func TestUIPagesAreStructuredAndSelfHosted(t *testing.T) {
	b := newBrowser(t)
	uiPages(t, b, "/articles", "/users/login", "/users/add")
	a := newAccount()
	b.register(a).mustRedirectTo("/users/login")
	b.login(a).mustRedirectTo(indexPaths...)
	uiPages(t, b, "/articles", "/articles/add")
}

// UI-02: the navigation is a Bootstrap navbar and marks the current page.
func TestUINavigationIsANavbar(t *testing.T) {
	p := newBrowser(t).get("/articles").mustStatus(200)
	bars := p.withClass("navbar")
	if len(bars) == 0 {
		p.fail("the page has no element with class navbar")
	}
	current := 0
	for _, a := range p.elements("a") {
		if v, _ := attr(a, "aria-current"); v == "page" && hasClass(a, "nav-link") {
			current++
		}
	}
	if current != 1 {
		p.fail(`want exactly one nav-link with aria-current="page", got %d`, current)
	}
}

// UI-03: forms are labelled and carry Bootstrap's classes.
func TestUIFormsAreLabelledAndStyled(t *testing.T) {
	b := newBrowser(t)
	b.get("/users/add").mustStatus(200).mustHaveStyledForm("/users/add")
	b.get("/users/login").mustStatus(200).mustHaveStyledForm("/users/login")
	a := newAccount()
	b.register(a).mustRedirectTo("/users/login")
	b.login(a).mustRedirectTo(indexPaths...)
	b.get("/articles/add").mustStatus(200).mustHaveStyledForm("/articles/add")
}

// UI-03: a validation error marks its control and is announced next to it.
func TestUIValidationErrorsAreMarked(t *testing.T) {
	b := newBrowser(t)
	a := account{email: "not-an-email-" + uniq(), password: "a long enough password"}
	p := b.register(a).mustStatus(200)
	p.mustMarkInvalid("email", "The provided value must be an e-mail address")
	p.mustAlert("alert-danger", "The user could not be saved. Please, try again.")
}

// UI-02: flash messages are alerts, coloured by their kind.
func TestUIFlashMessagesAreAlerts(t *testing.T) {
	b := newBrowser(t)
	a := newAccount()
	b.register(a).mustRedirectTo("/users/login").follow().mustStatus(200).
		mustAlert("alert-success", "The user has been saved.")
	wrong := account{email: a.email, password: a.password + "x"}
	newBrowser(t).login(wrong).mustStatus(200).mustAlert("alert-danger", "Invalid email or password")
}

// UI-04: the articles index is a Bootstrap table with a pagination component.
func TestUIListingIsATableWithPagination(t *testing.T) {
	p := newBrowser(t).get("/articles").mustStatus(200)
	tables := p.elements("table")
	if len(tables) != 1 || !hasClass(tables[0], "table") {
		p.fail("want one <table class=\"table ...\">")
	}
	if len(p.withClass("table-responsive")) == 0 {
		p.fail("the table is not inside a .table-responsive wrapper")
	}
	if len(p.withClass("pagination")) == 0 {
		p.fail("the page has no element with class pagination")
	}
}

// UI-05: error pages use the same look and load nothing from elsewhere.
func TestUIErrorPagesAreStyled(t *testing.T) {
	p := newBrowser(t).get("/no-such-page-" + uniq()).mustStatus(404)
	p.mustLoadOnlyLocalAssets()
	if n := len(p.elements("h1")); n != 1 {
		p.fail("want exactly one <h1> on the error page, got %d", n)
	}
}

// UI-05: the look is themed with CSS variables in a stylesheet of the
// application, loaded after Bootstrap, so a project restyles without
// touching framework files.
func TestUIThemeIsAnApplicationStylesheet(t *testing.T) {
	p := newBrowser(t).get("/articles").mustStatus(200)
	styles, _ := p.assetURLs()
	bootstrapAt, themeAt := -1, -1
	for i, ref := range styles {
		_, _, body := p.fetchAsset(ref)
		if strings.Contains(body, "Bootstrap") && strings.Contains(body, "v5.") {
			bootstrapAt = i
		} else if strings.Contains(body, "--bs-") {
			themeAt = i
		}
	}
	if bootstrapAt < 0 || themeAt < 0 {
		p.fail("want Bootstrap and a second stylesheet that sets --bs- variables, got %v", styles)
	}
	if themeAt < bootstrapAt {
		p.fail("the theme stylesheet must be linked after Bootstrap, got %v", styles)
	}
	if v, _ := attr(p.elements("html")[0], "data-bs-theme"); v != "" && v != "auto" {
		p.fail(`data-bs-theme=%q fixes the colour mode; leave it out or "auto" so light and dark follow the reader`, v)
	}
}
