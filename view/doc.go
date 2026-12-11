// Package view renders HTML pages, CakePHP's View: a Builder collects the
// variables, template and layout a controller chose, and the View it
// builds renders templates/<Controller>/<action>.html inside
// templates/layout/default.html. Templates are Go html/template files,
// parsed once and cached (re-read on every render in debug mode); a
// layout writes the page with {{fetch "content"}} and its title with
// {{fetch "title"}}.
package view
