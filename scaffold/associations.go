package scaffold

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/view"
)

// OptionsFromList converts []orm.ListEntry (from Query.List or Table.FindList)
// into a non-nil []view.Option for AssociationOptions or Filter.Options.
func OptionsFromList(entries []orm.ListEntry) []view.Option {
	out := make([]view.Option, len(entries))
	for i, e := range entries {
		out[i] = view.Option{Value: display(e.Key), Text: display(e.Value)}
	}
	return out
}

// AssociationInfo is one association of the scaffolded table as the
// pages see it, an entry of Scaffold::_associations.
type AssociationInfo struct {
	// Alias is the association's name ("Suppliers"), Property the entity
	// field holding its records ("supplier").
	Alias, Property string
	// PrimaryKey and DisplayField are the target table's.
	PrimaryKey, DisplayField string
	// ForeignKey is the association's foreign key column (see
	// orm.Association.ForeignKey; a scaffold refuses a composite one).
	ForeignKey string
	// Controller is the target's controller, the target table's alias
	// pluralized and underscored ("stock_movements"), whatever the
	// association is called. URL and AddURL are the paths of its
	// index and add actions ("/stock-movements", "/stock-movements/add"),
	// reverse routed (see Scaffold.Prefixes); both are "" when no route
	// reaches the controller.
	Controller, URL, AddURL string
	// Plugin is the plugin of the target table, from its registry alias
	// ("TestPlugin.Comments") underscored ("test_plugin"), as CakePHP 2's
	// pluginSplit of the association's className; "" for an application
	// table. URL and AddURL route to that plugin's controller.
	Plugin string
	// With is the junction table's alias, for belongsToMany only.
	With string
}

// Related is the "Related ..." section of the view page for a hasOne,
// hasMany or belongsToMany association: the target's columns and the
// records of the viewed entity, with links to their scaffold pages.
type Related struct {
	AssociationInfo
	// Type is "hasOne", "hasMany" or "hasAndBelongsToMany".
	Type string
	// Title is the humanized controller ("Stock Movements"), Singular
	// the humanized singular alias ("Stock Movement").
	Title, Singular string
	// Labels are the humanized column names, the table's head.
	Labels  []string
	Records []Record
}

// cake2Types are CakePHP 2's names of the association kinds, the keys of
// the associations view variable, in the order Scaffold lists them.
var cake2Types = []struct {
	kind orm.AssociationType
	name string
}{
	{orm.ManyToOne, "belongsTo"},
	{orm.OneToOne, "hasOne"},
	{orm.OneToMany, "hasMany"},
	{orm.ManyToMany, "hasAndBelongsToMany"},
}

// association is an association with what this request knows of it.
type association struct {
	orm.Association
	info AssociationInfo
	kind string
	link linker
}

// oneDisplayField returns table's primary display column for scaffold labels.
// When a table declares multiple display columns (e.g. first_name, last_name),
// the first column is used as the primary display column so both HTML and
// headless JSON scaffolds work cleanly without failing at runtime.
func oneDisplayField(ctx context.Context, table interface {
	Alias() string
	DisplayField(context.Context) ([]string, error)
}) (string, error) {
	fields, err := table.DisplayField(ctx)
	if err != nil {
		return "", err
	}
	if len(fields) == 0 {
		return "", fmt.Errorf("scaffold: the display field of %s is empty", table.Alias())
	}
	return fields[0], nil
}

// associations is Scaffold::_associations: the table's associations with
// their targets' keys, display fields and scaffold URLs.
func (s *Scaffold[E]) associations(ctx context.Context, c *controller.BaseController) ([]association, error) {
	var out []association
	for _, a := range s.table.Associations().All() {
		target := a.TargetTable()
		if len(a.ForeignKey()) != 1 || len(target.PrimaryKey()) != 1 {
			return nil, fmt.Errorf("scaffold: the association %s of %s has a composite key, which a scaffold cannot link", a.Name(), s.table.Alias())
		}
		display, err := oneDisplayField(ctx, target)
		if err != nil {
			return nil, err
		}
		// The controller is named after the target table, not the alias
		// (Scaffold::_associations pluginSplit($assocData['className'])):
		// an "Authors" belongsTo on the users table links to Users.
		name := utility.Camelize(utility.Pluralize(utility.Underscore(target.Alias())), "_")
		plugin := ""
		if r, ok := target.(interface{ RegistryAlias() string }); ok {
			if p, _, found := strings.Cut(r.RegistryAlias(), "."); found {
				plugin = p
			}
		}
		link := s.targetLinker(c.Request(), plugin, name)
		info := AssociationInfo{
			Alias: a.Name(), Property: a.Property(),
			PrimaryKey: target.PrimaryKey()[0], DisplayField: display, ForeignKey: a.ForeignKey()[0],
			Controller: utility.Underscore(name), Plugin: utility.Underscore(plugin),
			URL: link.url("index"), AddURL: link.url("add"),
		}
		if j, ok := a.(interface{ JunctionAlias() string }); ok {
			info.With = j.JunctionAlias()
		}
		kind := ""
		for _, t := range cake2Types {
			if t.kind == a.Type() {
				kind = t.name
			}
		}
		out = append(out, association{Association: a, info: info, kind: kind, link: link})
	}
	return out, nil
}

// readNames returns the names of the request's readable associations (see
// Scaffold.ReadAssociations) of the given kinds, all of them when none is
// given.
func (r *request) readNames(kinds ...orm.AssociationType) []string {
	var out []string
	for _, a := range r.readAssocs {
		if len(kinds) == 0 || slices.Contains(kinds, a.Type()) {
			out = append(out, a.Name())
		}
	}
	return out
}

// containNames contains the named associations on a member lookup.
func containNames[E any](names ...string) func(*orm.Query[E]) *orm.Query[E] {
	if len(names) == 0 {
		return nil
	}
	return func(q *orm.Query[E]) *orm.Query[E] { return q.Contain(names...) }
}

// related prepares the "Related ..." sections of the view page, in
// view.ctp's order: hasOne, then hasMany and belongsToMany. For hasOne
// and hasMany, the redundant parent foreign key column is omitted and
// the "New <Child>" link carries ?<fk>=<parent_id> so the add form can
// pre-select the parent.
func (s *Scaffold[E]) related(ctx context.Context, r *request, entity *E) ([]Related, error) {
	parentVal, _ := orm.ColumnValue(entity, s.primaryKey)
	parentKey := display(parentVal)
	var out []Related
	for _, kind := range []orm.AssociationType{orm.OneToOne, orm.OneToMany, orm.ManyToMany} {
		for _, a := range r.readAssocs {
			if a.Type() != kind {
				continue
			}
			columns, err := a.TargetTable().Columns(ctx)
			if err != nil {
				return nil, err
			}
			columns = visible(columns, a.TargetTable().HiddenFields())
			info := a.info
			if chosen := s.relatedFieldList(a.Name(), info.Controller); len(chosen) > 0 {
				var filtered []schema.Column
				for _, name := range chosen {
					for _, col := range columns {
						if col.Name == name {
							filtered = append(filtered, col)
							break
						}
					}
				}
				columns = filtered
			} else if kind == orm.OneToOne || kind == orm.OneToMany {
				columns = slices.DeleteFunc(slices.Clone(columns), func(col schema.Column) bool {
					return col.Name == info.ForeignKey || slices.Contains(formExcluded, col.Name)
				})
			}
			if (kind == orm.OneToOne || kind == orm.OneToMany) && info.AddURL != "" && parentKey != "" {
				info.AddURL = appendQueryParam(info.AddURL, info.ForeignKey, parentKey)
			}
			rel := Related{
				AssociationInfo: info, Type: a.kind,
				Title:    utility.Humanize(info.Controller, "_"),
				Singular: utility.Humanize(utility.Underscore(utility.Singularize(a.Name())), "_"),
			}
			for _, col := range columns {
				rel.Labels = append(rel.Labels, utility.Humanize(col.Name, "_"))
			}
			for _, target := range a.Associated(entity) {
				rec, err := record(columns, info.PrimaryKey, a.link, target, nil, nil)
				if err != nil {
					return nil, err
				}
				rel.Records = append(rel.Records, rec)
			}
			out = append(out, rel)
		}
	}
	return out, nil
}

func (s *Scaffold[E]) relatedFieldList(alias, controllerName string) []string {
	if len(s.RelatedFields) == 0 {
		return nil
	}
	if fields, ok := s.RelatedFields[alias]; ok {
		return fields
	}
	if fields, ok := s.RelatedFields[controllerName]; ok {
		return fields
	}
	return nil
}
