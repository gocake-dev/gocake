package datasource

// Repository is the part of CakePHP's RepositoryInterface that code
// working across data sources needs: a table's alias and whether a field
// exists. An orm.Table is one. The paginator uses it to decide which
// requested sort fields may reach a query.
type Repository interface {
	// Alias is the name the repository's fields are qualified with
	// ("Articles").
	Alias() string
	// HasField reports whether the repository has the field (a column of
	// its schema).
	HasField(field string) bool
}
