---
title: "Upgrading to 0.5"
linkTitle: "Upgrading to 0.5"
group: "Getting Started"
weight: 45
description: "What changed in scaffold.Scaffold in v0.5.0, which is now closed by default, and the lines to add to each scaffolded controller."
---

v0.5.0 has one intentional breaking change: `scaffold.Scaffold[E]` is closed
by default. In v0.4.0 a scaffold served every write to every caller, wrote
every column, offered every row of an associated table and loaded every
association, unless the application configured otherwise. In v0.5.0 it
serves and shows only what its configuration names. Everything else in the
release is additive.

A scaffolded controller that is not migrated still compiles and still
serves its index and view pages. Its add, edit and delete actions answer
403, and its pages no longer show associated records, until the steps
below are applied.

## Compatibility

| v0.4.0 behavior | v0.5.0 migration |
|---|---|
| Constructor exposes CRUD automatically | Set `Writes` explicitly |
| Missing authorization permits writes | Supply `Authorize` or explicitly opt into public writes |
| Empty form lists infer writable columns | Declare `FormFields` or action-specific lists |
| Nil association callback falls back to global choices | Supply explicit scoped or global choices |
| `(nil,nil)` permits fallback | Returns no choices |
| All associations automatically contained | Declare `ReadAssociations` |
| Member lookup bypasses collection scope | Shared scope by default, optional action-specific member scope |
| DELETE returns 200 | Preserved unless `DeleteNoContent=true` |
| Unknown JSON fields ignored | Preserved unless `StrictJSON=true` |

## Migrating a scaffolded controller

Go through each controller that embeds `*scaffold.Scaffold[E]`.
`cake inspect --json` lists them.

### 1. Enable the writes it should serve

Set `Writes` to the actions the controller serves: `scaffold.AllowAdd`,
`scaffold.AllowEdit`, `scaffold.AllowDelete`, or `scaffold.AllowAllWrites`.
Leave it unset for a read-only controller.

### 2. Say who may write

A write action needs `Authorize`. A scaffold that already sets it (directly,
or through `authorization.BindScaffold`) needs nothing more:

```go
// NewDocumentsAPIController binds RBAC scoping, entity authorization, and
// owner_id stamping onto a headless scaffold controller in one call. The
// binding authorizes; the scaffold still names the writes it serves and
// the fields a request may set.
func NewDocumentsAPIController(docs *orm.Table[Document], policy *authorization.RolePermissionPolicy) *DocumentsAPIController {
	s := scaffold.NewAPI(docs)
	s.Writes = scaffold.AllowAllWrites
	s.FormFields = []string{"title"}
	authorization.BindScaffold(s, policy, "documents", "owner_id")
	c := &DocumentsAPIController{Scaffold: s}
	c.Middleware(authorization.RequireAction(policy, "documents.view"), controller.MiddlewareOnly("Summary"))
	return c
}
```

An application without sign-in, such as a local demonstration, opts in
explicitly with `AllowPublicWrites = true`. It never bypasses an
`Authorize` that is set.

### 3. Name the writable fields

Add and edit need an explicit list: `FormFields`, or `AddFields` and
`EditFields`. In v0.4.0 an empty list meant every visible column, plus
every belongsToMany property; write that list out, and leave out what a
client should not set. Server-owned values keep coming from
`BeforeMarshal`. A `BeforeScaffold` hook can still remove fields from the
list per request; it can no longer add any.

### 4. Supply the association choices

When the field list names a foreign key or a belongsToMany property,
`AssociationOptions` must be set, or add and edit answer 403. It returns
the choices of the current request. Returning `(nil, nil)` or an empty
list now means no choices, where v0.4.0 fell back to every row of the
target table; a callback that relied on that fallback for some aliases
returns those rows itself.

A value that `BeforeMarshal` sets for an association (a stamped
`requester_id`, for example) is checked against the same choices whenever
`AssociationOptions` is set: return that row among the options of its
association.

### 5. Name the associations to show

List in `ReadAssociations` the aliases whose records the index, view,
related tables, links and CSV export may show. In a multi-tenant
application list only associations whose rows are safe for every caller of
the scaffold.

The depot's products controller does all five, for a public demonstration
with one set of choices for everybody:

```go
// NewProductsController returns the scaffolded controller of the
// products table. Suppliers have pages only under the Admin prefix, so
// the links to a product's supplier go there.
//
// The depot is a public demonstration without sign-in: every write is
// served to anyone (AllowPublicWrites), limited to the fields FormFields
// names. The pages show a product's associations (ReadAssociations), and
// its forms offer every supplier and category (AssociationOptions): the
// depot has one tenant, so the whole tables are the choices.
func NewProductsController(products *model.ProductsTable) *ProductsController {
	s := scaffold.New(products.Table)
	s.Prefixes = map[string]string{"Suppliers": "Admin"}
	s.Writes = scaffold.AllowAllWrites
	s.AllowPublicWrites = true
	s.FormFields = []string{"supplier_id", "name", "price", "categories"}
	s.ReadAssociations = []string{
		"Suppliers",
		"ProductDetails",
		"Categories",
		"StockMovements",
	}
	s.AssociationOptions = func(
		ctx context.Context,
		_ controller.Controller,
		alias string,
	) ([]view.Option, error) {
		switch alias {
		case "Suppliers", "Categories":
			a, err := products.GetAssociation(alias)
			if err != nil {
				return nil, err
			}
			rows, err := a.TargetTable().FindList(ctx)
			if err != nil {
				return nil, err
			}
			return scaffold.OptionsFromList(rows), nil
		default:
			return []view.Option{}, nil
		}
	}
	return &ProductsController{Scaffold: s}
}
```

### 6. Review member lookups

`ScopeQuery` now filters view, edit, delete and `LoadAuthorized` as well as
the index. Two things follow:

- A record outside the scope answers 404, exactly as a missing one. In
  v0.4.0 it was loaded and `Authorize` answered 403. Tests that expect 403
  for another tenant's record now expect 404; a record inside the scope
  that `Authorize` denies is still a 403.
- A `ScopeQuery` that requires something only the index should require
  (the index permission, for example) now applies to member requests too.
  Set `ScopeMember`, which replaces `ScopeQuery` for member lookups and
  receives the action. `authorization.BindScaffold` installs one that
  requires the permission of the action being served, and keeps a scope
  that was already on the scaffold.

A scope that returns a nil query without an error now fails the request
with `scaffold.ErrNilScope`.

## Checking the result

- `cake inspect --json` shows each scaffold's field lists and hooks.
- A request for a write the policy does not serve answers 403 before any
  hook runs, so a test per controller that posts to a disabled action, and
  one that submits an ID outside the association choices (422), pins the
  configuration down.
- Applications generated by `gocake new` start read-only, with a test that
  asserts it. See [the write policy](/scaffolding/#the-write-policy) and
  [Associations](/scaffolding/#associations) for the full rules.
