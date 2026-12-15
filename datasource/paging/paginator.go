// Package paging splits the results of a query into pages, CakePHP's
// Datasource\Paging: the NumericPaginator, its paging parameters and the
// paginated result set that controllers hand to views.
//
//	articles, err := paging.Paginate(ctx, table.Find(), req.Query(), paging.Settings{
//		Order: []paging.Order{{Field: "Articles.created", Direction: "desc"}},
//	})
//
// Request parameters (page, limit, sort, direction) choose the page, its
// size and its order. A requested sort reaches the query only when it is a
// column of the paginated table, or one of Settings.SortableFields, so
// request input never becomes an arbitrary identifier.
package paging

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/datasource"
)

// The sort directions.
const (
	Asc  = "asc"
	Desc = "desc"
)

// Order is one entry of an order: a field ("Articles.created") and its
// direction ("asc" or "desc").
type Order struct {
	Field     string
	Direction string
}

// Settings configure a paginate call, NumericPaginator's config. Zero
// values take CakePHP's defaults.
type Settings struct {
	// Page is the page shown when the request names none; default 1.
	Page int
	// Limit is the number of items per page; default 20, at most MaxLimit.
	Limit int
	// MaxLimit is the largest limit a request may ask for; default 100.
	MaxLimit int
	// AllowedParameters are the request parameters that are read; nil is
	// page, limit, sort and direction.
	AllowedParameters []string
	// SortableFields, when not nil, are the only sort keys a request may
	// use, each standing for the fields it maps to; a field that is not a
	// column of the table is trusted as it is. Empty sortable fields turn
	// sorting off. Nil allows the table's columns. The default Order may
	// name its keys.
	SortableFields *SortableFields
	// Order is the default order, used after a requested sort.
	Order []Order
	// Scope, when set, makes the paginator read its request parameters
	// under that name ("articles[page]=2" for the scope "articles"), so
	// that one page can show several paginated lists. Params.Scope reports
	// it to the view, whose links write the same form.
	Scope string
	// ByAlias holds settings for particular tables: when the paginated
	// table's alias has an entry, that entry is used instead of these
	// settings, as CakePHP's settings keyed by alias are.
	ByAlias map[string]Settings
}

// Params are the paging parameters of a paginated result,
// NumericPaginator's pagingParams. Fields CakePHP leaves null are zero.
type Params struct {
	// Limit is the requested limit when it differs from the default,
	// else 0.
	Limit    int
	MaxLimit int
	// Count is the number of items on this page.
	Count int
	// TotalCount is the number of items on all pages; 0 from
	// PaginateSimple, which does not count them.
	TotalCount int
	PerPage    int
	// PageCount is the number of pages, at least 1; 0 from
	// PaginateSimple, which does not know it.
	PageCount     int
	CurrentPage   int
	RequestedPage int
	// Start and End number the first and last item of the page from 1;
	// both are 0 on an empty page.
	Start       int
	End         int
	HasPrevPage bool
	HasNextPage bool
	// Sort is the sort key in effect, as requested or as the default
	// order's first field; Direction is its direction.
	Sort      string
	Direction string
	// SortDefault and DirectionDefault are the default order's first
	// entry.
	SortDefault      string
	DirectionDefault string
	// CompleteSort is the order the query was given.
	CompleteSort []Order
	// Alias is the alias of the paginated table.
	Alias string
	// Scope is Settings.Scope.
	Scope string
	// SortableFields are Settings.SortableFields, nil when there were
	// none, so that sort links take a key's default direction and lock.
	SortableFields *SortableFields
}

// Paginated is a page of results with its paging parameters,
// PaginatedInterface without the items, so that code that does not know
// the item type (the view's PaginatorHelper) can read it.
type Paginated interface {
	PagingParams() Params
}

// PaginatedResultSet is one page of items of type T with its paging
// parameters, PaginatedResultSet.
type PaginatedResultSet[T any] struct {
	items  []T
	params Params
}

// NewPaginatedResultSet returns the page items with params.
func NewPaginatedResultSet[T any](items []T, params Params) *PaginatedResultSet[T] {
	params.SortableFields = params.SortableFields.clone()
	params.CompleteSort = slices.Clone(params.CompleteSort)
	return &PaginatedResultSet[T]{items: items, params: params}
}

// Items returns the items of the page; a template ranges over them with
// {{range .articles.Items}}.
func (r *PaginatedResultSet[T]) Items() []T { return r.items }

// PagingParams returns a copy of the paging parameters.
func (r *PaginatedResultSet[T]) PagingParams() Params {
	p := r.params
	p.SortableFields = p.SortableFields.clone()
	p.CompleteSort = slices.Clone(p.CompleteSort)
	return p
}

// Count returns the number of items on the page.
func (r *PaginatedResultSet[T]) Count() int { return len(r.items) }

// TotalCount returns the number of items on all pages.
func (r *PaginatedResultSet[T]) TotalCount() int { return r.params.TotalCount }

// PerPage returns the page size.
func (r *PaginatedResultSet[T]) PerPage() int { return r.params.PerPage }

// PageCount returns the number of pages.
func (r *PaginatedResultSet[T]) PageCount() int { return r.params.PageCount }

// CurrentPage returns the number of the page.
func (r *PaginatedResultSet[T]) CurrentPage() int { return r.params.CurrentPage }

// HasPrevPage reports whether there is a page before this one.
func (r *PaginatedResultSet[T]) HasPrevPage() bool { return r.params.HasPrevPage }

// HasNextPage reports whether there is a page after this one.
func (r *PaginatedResultSet[T]) HasNextPage() bool { return r.params.HasNextPage }

// MarshalJSON encodes the items only, as PaginatedResultSet's
// jsonSerialize does; the paging parameters are not part of the data.
func (r *PaginatedResultSet[T]) MarshalJSON() ([]byte, error) {
	if r.items == nil {
		return []byte("[]"), nil
	}
	return json.Marshal(r.items)
}

// PageOutOfBoundsError is returned when the requested page is after the
// last one, PageOutOfBoundsException. It answers 404.
type PageOutOfBoundsError struct {
	RequestedPage int
	Params        Params
}

func (e *PageOutOfBoundsError) Error() string {
	return fmt.Sprintf("page number `%d` could not be found", e.RequestedPage)
}

// StatusCode is 404.
func (e *PageOutOfBoundsError) StatusCode() int { return http.StatusNotFound }

// Query is a query the paginator can page through: orm.Query is one. Q is
// the query type itself, whose methods return it.
type Query[T any, Q any] interface {
	Repository() datasource.Repository
	OrderByAsc(field string) Q
	OrderByDesc(field string) Q
	Limit(n int) Q
	Offset(n int) Q
	// Count counts all the items, ignoring order, limit and offset.
	Count(ctx context.Context) (int, error)
	All(ctx context.Context) ([]T, error)
}

// Paginate reads one page of q, NumericPaginator::paginate: it applies
// the order and the page's limit and offset to q (changing it), reads
// the items and counts all of them. params are the request's query
// parameters. A page after the last is a *PageOutOfBoundsError.
//
// CakePHP's finder setting has no counterpart: q is already the finder's
// query (articles.Find().Where(...), or a function of the table that
// builds one), and its conditions limit both the page and the count.
func Paginate[T any, Q Query[T, Q]](ctx context.Context, q Q, params url.Values, settings Settings) (*PaginatedResultSet[T], error) {
	return paginate[T](ctx, q, params, settings, false)
}

// PaginateSimple reads one page of q without counting all the items,
// SimplePaginator: it reads one item more than the page holds to learn
// whether a next page exists, and leaves Params.TotalCount and
// Params.PageCount 0. Use it when the count query is expensive and the
// view needs only previous and next links. An empty page after the
// first is a *PageOutOfBoundsError.
func PaginateSimple[T any, Q Query[T, Q]](ctx context.Context, q Q, params url.Values, settings Settings) (*PaginatedResultSet[T], error) {
	return paginate[T](ctx, q, params, settings, true)
}

// paginate is Paginate, or PaginateSimple when simple is set.
func paginate[T any, Q Query[T, Q]](ctx context.Context, q Q, params url.Values, settings Settings, simple bool) (*PaginatedResultSet[T], error) {
	repo := q.Repository()
	if repo == nil {
		return nil, fmt.Errorf("paging: no repository set for query")
	}
	opts := extractData(repo, params, settings)
	for _, o := range opts.order {
		if strings.EqualFold(o.Direction, Desc) {
			q.OrderByDesc(o.Field)
		} else {
			q.OrderByAsc(o.Field)
		}
	}
	limit := opts.limit
	if simple && limit < math.MaxInt {
		limit++
	}
	q.Limit(limit).Offset(offset(opts.page, opts.limit))
	items, err := q.All(ctx)
	if err != nil {
		return nil, err
	}
	var p Params
	if simple {
		hasNext := len(items) > opts.limit
		if hasNext {
			items = items[:opts.limit]
		}
		p = buildParams(opts, repo.Alias(), len(items), -1)
		p.HasNextPage = hasNext
	} else {
		total, err := q.Count(ctx)
		if err != nil {
			return nil, err
		}
		p = buildParams(opts, repo.Alias(), len(items), total)
	}
	if p.RequestedPage > p.CurrentPage {
		return nil, &PageOutOfBoundsError{RequestedPage: p.RequestedPage, Params: p}
	}
	return NewPaginatedResultSet(items, p), nil
}

// offset is (page-1)*limit, held at the largest int instead of
// overflowing for an absurd page number.
func offset(page, limit int) int {
	if page-1 > math.MaxInt/limit {
		return math.MaxInt
	}
	return (page - 1) * limit
}

// options are the merged and validated settings of one paginate call.
type options struct {
	page, limit, maxLimit int
	sort                  string
	sortSet               bool
	sortDirection         string
	order                 []Order
	defaultOrder          []Order
	defaultLimit          int
	sortable              *SortableFields
	scope                 string
}

// extractData merges the settings with the allowed request parameters and
// validates sort and limit, NumericPaginator::extractData. Settings for
// the repository's alias replace s; with a scope, the request parameters
// are read under it.
func extractData(repo datasource.Repository, params url.Values, s Settings) options {
	if aliased, ok := s.ByAlias[repo.Alias()]; ok {
		s = aliased
	}
	o := options{scope: s.Scope, page: s.Page, limit: s.Limit, maxLimit: s.MaxLimit, defaultOrder: s.Order}
	if o.page == 0 {
		o.page = 1
	}
	if o.limit == 0 {
		o.limit = 20
	}
	if o.maxLimit == 0 {
		o.maxLimit = 100
	}
	o.limit = min(o.limit, o.maxLimit)
	o.defaultLimit = o.limit
	o.order = slices.Clone(s.Order)

	allowed := s.AllowedParameters
	if allowed == nil {
		allowed = []string{"limit", "sort", "page", "direction"}
	}
	var sort, direction string
	var hasSort, hasDirection bool
	for _, name := range allowed {
		key := name
		if s.Scope != "" {
			key = s.Scope + "[" + name + "]"
		}
		vs := params[key]
		if len(vs) == 0 {
			continue
		}
		v := vs[len(vs)-1]
		switch name {
		case "page":
			o.page = phpInt(v)
		case "limit":
			o.limit = phpInt(v)
		case "sort":
			if v != "" {
				sort, hasSort = v, true
			}
		case "direction":
			direction, hasDirection = v, true
		}
	}
	o.sortable = s.SortableFields
	validateSort(repo, &o, s.SortableFields, sort, hasSort, direction, hasDirection)
	o.order = appendPrimaryKeyTieBreaker(repo, o.order)
	o.limit = max(min(max(o.limit, 1), o.maxLimit), 1)
	o.page = max(o.page, 1)
	return o
}

// ResolveOrder returns the validated, qualified ORDER BY entries (including a
// deterministic primary-key tie-breaker when repo exposes PrimaryKey) for
// params and settings.
func ResolveOrder(repo datasource.Repository, params url.Values, settings Settings) []Order {
	if repo == nil {
		return nil
	}
	return slices.Clone(extractData(repo, params, settings).order)
}

type primaryKeyRepository interface {
	PrimaryKey() []string
}

// appendPrimaryKeyTieBreaker appends the repository's primary key columns as a
// deterministic tie-breaker whenever the current order does not already include
// all primary key columns, guaranteeing total-order pagination across pages.
func appendPrimaryKeyTieBreaker(repo datasource.Repository, order []Order) []Order {
	pkRepo, ok := repo.(primaryKeyRepository)
	if !ok {
		return order
	}
	pks := pkRepo.PrimaryKey()
	if len(pks) == 0 {
		return order
	}
	alias := repo.Alias()
	dir := Asc
	if len(order) > 0 && strings.EqualFold(order[len(order)-1].Direction, Desc) {
		dir = Desc
	}
	for _, pk := range pks {
		if pk == "" {
			continue
		}
		qual := pk
		if alias != "" {
			qual = alias + "." + pk
		}
		if hasOrderField(order, qual) || hasOrderField(order, pk) {
			continue
		}
		order = append(order, Order{Field: qual, Direction: dir})
	}
	return order
}

// validateSort turns the requested sort and direction into the order,
// keeping only fields the repository has, or the keys sortable allows,
// NumericPaginator::validateSort. With sortable fields the default order
// may name sort keys too ("newest"); they resolve as if requested in the
// given direction, and the leading one is reported as the sort in effect.
func validateSort(repo datasource.Repository, o *options, sortable *SortableFields, sort string, hasSort bool, direction string, hasDirection bool) {
	builder := sortable != nil
	defaultSortKey, defaultSortDirection := "", ""
	if builder {
		defaultSortKey, defaultSortDirection = resolveDefaultOrder(o, sortable)
	}
	if hasSort {
		key, dir, specified := parseSortParams(sort, direction, hasDirection)
		o.sort, o.sortSet = key, true
		if builder {
			order, ok := sortable.Resolve(key, dir, specified)
			if !ok {
				o.order, o.sort, o.sortSet = nil, "", false
				return
			}
			alias := repo.Alias()
			for _, e := range o.order {
				already := hasOrderField(order, e.Field)
				if a, f, ok := strings.Cut(e.Field, "."); !already && ok && a == alias && hasOrderField(order, f) {
					already = true
				}
				if !already && !strings.Contains(e.Field, ".") && hasOrderField(order, alias+"."+e.Field) {
					already = true
				}
				if !already {
					order = append(order, e)
				}
			}
			o.order = order
			o.sortDirection = dir
		} else {
			order := o.order
			if len(order) > 0 && key != "" && !strings.Contains(key, ".") {
				order = removeAliases(order, repo.Alias())
			}
			o.order = addFirst(order, Order{Field: key, Direction: dir})
		}
	}
	if !o.sortSet {
		if defaultSortKey != "" {
			o.sort, o.sortSet, o.sortDirection = defaultSortKey, true, defaultSortDirection
		} else if len(o.order) > 0 {
			o.sort, o.sortSet = o.order[0].Field, true
		}
	}
	o.order = prefix(repo, o.order, builder)
}

// resolveDefaultOrder replaces the sort keys of the default order with
// the fields they stand for, resolved in the entry's direction (lower
// case, as if the request had named it); a field that is not a key
// passes through as it is, since the default order is the developer's,
// not user input. It returns the key that leads the order with its
// direction, or "" when the order does not start with a key or a later
// entry changed a field the leading key produced.
func resolveDefaultOrder(o *options, sortable *SortableFields) (key, direction string) {
	var resolved, leading []Order
	for _, e := range o.order {
		dir := strings.ToLower(e.Direction)
		fields, ok := sortable.Resolve(e.Field, dir, true)
		if !ok {
			resolved = set(resolved, e)
			continue
		}
		if len(resolved) == 0 {
			key, direction, leading = e.Field, dir, fields
		}
		for _, f := range fields {
			resolved = set(resolved, f)
		}
	}
	o.order = resolved
	if leading != nil && (len(resolved) < len(leading) || !slices.Equal(resolved[:len(leading)], leading)) {
		key, direction = "", ""
	}
	return key, direction
}

// combinedSort matches the combined sort format, "title-desc".
var combinedSort = regexp.MustCompile(`(?i)^(.+)-(asc|desc)$`)

// parseSortParams normalizes the sort key and direction; a direction
// other than asc and desc is asc, NumericPaginator::parseSortParams.
// specified reports whether the request named a direction, in the
// direction parameter or the combined format.
func parseSortParams(sort, direction string, hasDirection bool) (key, dir string, specified bool) {
	key, dir, specified = sort, Asc, hasDirection
	if hasDirection {
		dir = strings.ToLower(direction)
	}
	if m := combinedSort.FindStringSubmatch(sort); m != nil {
		key, dir, specified = m[1], strings.ToLower(m[2]), true
	}
	if dir != Asc && dir != Desc {
		dir = Asc
	}
	return key, dir, specified
}

// hasOrderField reports whether order has an entry for field.
func hasOrderField(order []Order, field string) bool {
	return slices.ContainsFunc(order, func(o Order) bool { return o.Field == field })
}

// addFirst puts e in front of order, dropping a later entry for the same
// field (PHP's [$key => $dir] + $order).
func addFirst(order []Order, e Order) []Order {
	out := []Order{e}
	for _, o := range order {
		if o.Field != e.Field {
			out = append(out, o)
		}
	}
	return out
}

// set sets field's direction, keeping its place when it is there already
// (assigning a PHP array key).
func set(order []Order, e Order) []Order {
	for i := range order {
		if order[i].Field == e.Field {
			order[i].Direction = e.Direction
			return order
		}
	}
	return append(order, e)
}

// splitField splits "Alias.field" as PHP's list() = explode('.') does:
// the first two parts, the rest dropped.
func splitField(key string) (alias, field string) {
	parts := strings.Split(key, ".")
	return parts[0], parts[1]
}

// removeAliases removes model's alias from the fields that have it,
// NumericPaginator::_removeAliases.
func removeAliases(order []Order, model string) []Order {
	var out []Order
	for _, o := range order {
		if strings.Contains(o.Field, ".") {
			if alias, field := splitField(o.Field); alias == model {
				o.Field = field
			}
		}
		out = set(out, o)
	}
	return out
}

// prefix qualifies the order's fields with the table alias and drops the
// ones the table does not have, unless allowed (the sortable fields were
// checked) trusts them, NumericPaginator::_prefix.
func prefix(repo datasource.Repository, order []Order, allowed bool) []Order {
	tableAlias := repo.Alias()
	var out []Order
	for _, o := range order {
		alias, field := tableAlias, o.Field
		if strings.Contains(o.Field, ".") {
			alias, field = splitField(o.Field)
		}
		correct := alias == tableAlias
		switch {
		case correct && allowed:
			if repo.HasField(field) {
				field = alias + "." + field
			}
			out = set(out, Order{Field: field, Direction: o.Direction})
		case correct && repo.HasField(field):
			out = set(out, Order{Field: tableAlias + "." + field, Direction: o.Direction})
		case !correct && allowed:
			out = set(out, Order{Field: alias + "." + field, Direction: o.Direction})
		}
	}
	return out
}

// buildParams computes the paging parameters, NumericPaginator::buildParams;
// a total below 0 is unknown (SimplePaginator): the page count stays 0
// and an empty page after the first is reported as page 1.
func buildParams(o options, alias string, count, total int) Params {
	p := Params{
		PerPage:       o.limit,
		RequestedPage: o.page,
		Alias:         alias,
		Scope:         o.scope,
		MaxLimit:      o.maxLimit,
		Count:         count,
	}
	p.CurrentPage = o.page
	if total >= 0 {
		p.TotalCount = total
		p.PageCount = max(int(math.Ceil(float64(total)/float64(p.PerPage))), 1)
		p.CurrentPage = min(o.page, p.PageCount)
		p.HasNextPage = total > p.CurrentPage*p.PerPage
	} else if count == 0 && o.page > 1 {
		p.CurrentPage = 1
	}
	if count > 0 {
		p.Start = (p.CurrentPage-1)*p.PerPage + 1
		p.End = p.Start + count - 1
	}
	p.HasPrevPage = p.CurrentPage > 1
	if len(o.defaultOrder) > 0 {
		p.SortDefault, p.DirectionDefault = o.defaultOrder[0].Field, o.defaultOrder[0].Direction
	}
	p.Sort = o.sort
	switch {
	case o.sortDirection != "":
		p.Direction = o.sortDirection
	case o.sortSet && len(o.order) > 0:
		p.Direction = o.order[0].Direction
	}
	p.CompleteSort = slices.Clone(o.order)
	p.SortableFields = o.sortable.clone()
	if o.limit != o.defaultLimit {
		p.Limit = o.limit
	}
	return p
}

// phpNumber is the numeric prefix of a string as PHP's (int) cast reads
// it.
var phpNumber = regexp.MustCompile(`^[ \t\n\r\v\f]*[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?`)

// phpInt converts a request parameter as PHP's (int) cast does: the
// leading number, 0 when there is none, a fraction truncated, an integer
// beyond the int range held at its ends.
func phpInt(s string) int {
	m := phpNumber.FindString(s)
	if m == "" {
		return 0
	}
	m = strings.TrimLeft(m, " \t\n\r\v\f")
	if !strings.ContainsAny(m, ".eE") {
		// An integer string out of range is held at the bound, which is
		// what ParseInt returns with its range error.
		n, _ := strconv.ParseInt(m, 10, 0)
		return int(n)
	}
	// A finite float outside the int range is clamped to the int bounds
	// (PHP's zend_dval_to_lval_cap used by (int) of a numeric string);
	// Inf and NaN convert to 0.
	f, err := strconv.ParseFloat(m, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	if f >= float64(math.MaxInt) {
		return math.MaxInt
	}
	if f <= float64(math.MinInt) {
		return math.MinInt
	}
	return int(f)
}
