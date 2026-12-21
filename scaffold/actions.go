package scaffold

import (
	"context"
	"fmt"
	"maps"
	"net/http"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource/paging"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/validation"
)

// index is Scaffold::_scaffoldIndex: a page of the entities, sortable by
// the columns the page shows unless Paginate names its SortableFields.
func (s *Scaffold[E]) index(ctx context.Context, r *request) error {
	if s.Authorize != nil {
		if err := s.Authorize(ctx, r.ctrl, "index", nil); err != nil {
			return err
		}
	}
	q, err := s.collectionQuery(ctx, r.ctrl, s.table.Find().Contain(r.readNames(orm.ManyToOne)...))
	if err != nil {
		return err
	}
	q, filters, hasActiveFilters, err := s.applyFilters(ctx, r, q)
	if err != nil {
		return err
	}
	if s.wantsCSV(r.c.Request()) {
		return s.exportCSV(ctx, r, q)
	}
	result, err := controller.Paginate(ctx, r.c, q, r.sortableSettings(s.Paginate, s.table.Alias()))
	if err != nil {
		return err
	}
	if r.json {
		p := result.PagingParams()
		return s.renderJSON(r, http.StatusOK, map[string]any{
			utility.Variable(r.c.Name()): result,
			"paging": jsonPaging{
				Page:       p.CurrentPage,
				PerPage:    p.PerPage,
				Count:      p.Count,
				TotalCount: p.TotalCount,
				PageCount:  p.PageCount,
				HasPrev:    p.HasPrevPage,
				HasNext:    p.HasNextPage,
			},
		})
	}
	items := result.Items()
	records := make([]Record, len(items))
	for i := range items {
		records[i], err = s.record(r, &items[i])
		if err != nil {
			return err
		}
	}
	r.c.Set(utility.Variable(r.c.Name()), result)
	r.c.Set("scaffoldRecords", records)
	if s.ExportCSV {
		r.c.Set("scaffoldCSVURL", csvExportURL(r.baseURL, r.c.Request().Query()))
	}
	if len(filters) > 0 {
		r.c.Set("scaffoldFilters", filters)
		r.c.Set("scaffoldHasActiveFilters", hasActiveFilters)
	}
	return s.render(ctx, r, "index")
}

// sortableSettings are the index's paging settings: where they name no
// SortableFields (for the table's alias, or at all), only the shown
// fields are sort keys. A hidden column (a password hash, a token) is
// never one: sorting by it would let the order of the rows tell how the
// secrets compare.
func (r *request) sortableSettings(settings paging.Settings, alias string) paging.Settings {
	names := make([]string, len(r.fields))
	for i, col := range r.fields {
		names[i] = col.Name
	}
	if byAlias, ok := settings.ByAlias[alias]; ok {
		if byAlias.SortableFields == nil {
			byAlias.SortableFields = paging.SortableFieldsOf(names...)
		}
		settings.ByAlias = maps.Clone(settings.ByAlias)
		settings.ByAlias[alias] = byAlias
	}
	if settings.SortableFields == nil {
		settings.SortableFields = paging.SortableFieldsOf(names...)
	}
	return settings
}

// view is Scaffold::_scaffoldView: one entity, or 404.
func (s *Scaffold[E]) view(ctx context.Context, r *request) error {
	entity, err := s.find(ctx, r, r.modelKey, containNames[E](r.readNames()...))
	if err != nil {
		if r.json && isNotFoundError(err) {
			return s.renderJSON(r, http.StatusNotFound, map[string]any{"error": err.Error()})
		}
		return err
	}
	if s.Authorize != nil {
		if err := s.Authorize(ctx, r.ctrl, "view", entity); err != nil {
			return err
		}
	}
	if r.json {
		return s.renderJSON(r, http.StatusOK, map[string]any{
			utility.Variable(utility.Singularize(s.table.Alias())): entity,
		})
	}
	if err := s.setEntity(r, entity); err != nil {
		return err
	}
	parentVal, _ := orm.ColumnValue(entity, s.primaryKey)
	if parentKey := display(parentVal); parentKey != "" {
		r.c.Set("scaffoldAssociated", associatedLinksFor(r.c, r.readAssocs, parentKey))
	}
	related, err := s.related(ctx, r, entity)
	if err != nil {
		return err
	}
	r.c.Set("scaffoldRelated", related)
	return s.render(ctx, r, "view")
}

// add is Scaffold::_scaffoldSave for add: an empty form (pre-selecting
// belongsTo foreign keys passed as query parameters, e.g. ?company_id=1),
// and on POST a new entity from the request data, saved.
func (s *Scaffold[E]) add(ctx context.Context, r *request) error {
	if err := s.requireAssociationOptions(r); err != nil {
		return err
	}
	entity := new(E)
	if r.c.Request().IsMethod("post", "put", "patch") {
		// The properties a strict write refuses name the resource's fields:
		// they are held back until Authorize has let the caller in, and the
		// entity it judges is built from the accepted properties alone.
		strictErrs, err := s.strictJSON(r, nil)
		if err != nil {
			return err
		}
		data := s.formData(r)
		beforeKeys := maps.Clone(data)
		if s.BeforeMarshal != nil {
			if err := s.BeforeMarshal(ctx, r.ctrl, "add", data); err != nil {
				return err
			}
		}
		scopeErrs, err := s.validateAssociations(ctx, r, data)
		if err != nil {
			return err
		}
		if entity, err = s.table.NewEntity(ctx, data, s.marshalOptions(r, beforeKeys, data)...); err != nil {
			return err
		}
		manualCFErrs, err := s.validateCustomFieldsIfManual(ctx, r, entity, true)
		if err != nil {
			return err
		}
		applyValidationErrors(entity, scopeErrs)
		applyValidationErrors(entity, manualCFErrs)
		if s.Authorize != nil {
			if err := s.Authorize(ctx, r.ctrl, "add", entity); err != nil {
				return err
			}
		}
		if len(strictErrs) > 0 {
			return s.renderStrictErrors(r, entity, strictErrs, mergeValidationErrors(scopeErrs, manualCFErrs))
		}
		if done, err := s.save(ctx, r, entity, "saved", mergeValidationErrors(scopeErrs, manualCFErrs)); done || err != nil {
			return err
		}
	} else {
		if r.json {
			return r.c.Request().AllowMethod("post")
		}
		s.applyColumnDefaults(ctx, r, entity)
		if err := s.prefillForeignKeys(ctx, r, entity); err != nil {
			return err
		}
		if s.Authorize != nil {
			if err := s.Authorize(ctx, r.ctrl, "add", entity); err != nil {
				return err
			}
		}
	}
	return s.form(ctx, r, entity)
}

// edit is Scaffold::_scaffoldSave for edit: the entity's form, or 404;
// on POST, PUT or PATCH the request data patched into it, saved.
func (s *Scaffold[E]) edit(ctx context.Context, r *request) error {
	if err := s.requireAssociationOptions(r); err != nil {
		return err
	}
	preload, err := s.editPreload(ctx, r)
	if err != nil {
		return err
	}
	entity, err := s.find(ctx, r, r.modelKey, preload)
	if err != nil {
		if r.json && isNotFoundError(err) {
			return s.renderJSON(r, http.StatusNotFound, map[string]any{"error": err.Error()})
		}
		return err
	}
	if s.Authorize != nil {
		if err := s.Authorize(ctx, r.ctrl, "edit", entity); err != nil {
			return err
		}
	}
	if r.c.Request().IsMethod("post", "put", "patch") {
		// Authorize has let the caller in: the refused properties of a
		// strict write are answered at once.
		strictErrs, err := s.strictJSON(r, entity)
		if err != nil {
			return err
		}
		if len(strictErrs) > 0 {
			return s.renderValidationErrors(r, strictErrs)
		}
		data := s.formData(r)
		beforeKeys := maps.Clone(data)
		if s.BeforeMarshal != nil {
			if err := s.BeforeMarshal(ctx, r.ctrl, "edit", data); err != nil {
				return err
			}
		}
		scopeErrs, err := s.validateAssociations(ctx, r, data)
		if err != nil {
			return err
		}
		if err := s.table.PatchEntity(ctx, entity, data, s.marshalOptions(r, beforeKeys, data)...); err != nil {
			return err
		}
		manualCFErrs, err := s.validateCustomFieldsIfManual(ctx, r, entity, false)
		if err != nil {
			return err
		}
		applyValidationErrors(entity, scopeErrs)
		applyValidationErrors(entity, manualCFErrs)
		if done, err := s.save(ctx, r, entity, "updated", mergeValidationErrors(scopeErrs, manualCFErrs)); done || err != nil {
			return err
		}
	} else if r.json {
		return r.c.Request().AllowMethod("put", "patch", "post")
	}
	return s.form(ctx, r, entity)
}

// save saves entity: on success it runs AfterSave, then in JSON mode writes
// 201/200 with the entity, or in HTML mode asks AfterScaffoldSave, flashes
// "The <Model> has been <done>" and redirects to the index (true), or hands
// over to AfterScaffoldSaveError (true); on failure in JSON mode it writes
// 422 {"errors": ...} (true), or in HTML mode flashes "Please correct errors
// below." and the form is shown again (false).
func (s *Scaffold[E]) save(ctx context.Context, r *request, entity *E, done string, scopeErrs validation.Errors) (bool, error) {
	saved := false
	var err error
	if len(scopeErrs) == 0 {
		saved, err = s.table.Save(ctx, entity)
		if err != nil {
			return false, err
		}
	}
	if saved {
		if s.AfterSave != nil {
			if err := s.AfterSave(ctx, r.ctrl, r.action, entity); err != nil {
				return true, err
			}
		}
		if r.json {
			status := http.StatusOK
			if r.action == "add" {
				status = http.StatusCreated
			}
			return true, s.renderJSON(r, status, map[string]any{
				utility.Variable(utility.Singularize(s.table.Alias())): s.readableEntity(r, entity),
			})
		}
		proceed := true
		if h, ok := r.ctrl.(AfterScaffoldSaver); ok {
			if proceed, err = h.AfterScaffoldSave(ctx, r.action); err != nil {
				return true, err
			}
		}
		if !proceed {
			if h, ok := r.ctrl.(AfterScaffoldSaveErrorer); ok {
				if err := h.AfterScaffoldSaveError(ctx, r.action); err != nil {
					return true, err
				}
			}
			return true, s.autoRender(ctx, r, entity)
		}
		r.c.Flash().Success(fmt.Sprintf("The %s has been %s", r.modelKey, done))
		return true, r.c.Redirect(r.baseURL)
	}
	if r.json {
		errs := scopeErrs
		if h, ok := any(entity).(orm.ErrorHolder); ok {
			errs = h.Errors()
		}
		return true, s.renderValidationErrors(r, errs)
	}
	r.c.Flash().Error("Please correct errors below.")
	return false, nil
}

// renderStrictErrors answers an authorized strict add whose body held
// refused properties: 422 with the errors of the properties, together with
// the errors the accepted ones already have (validation, association scope,
// custom fields). A refused property reports its refusal alone. Nothing is
// saved.
func (s *Scaffold[E]) renderStrictErrors(r *request, entity *E, strictErrs, otherErrs validation.Errors) error {
	errs := validation.Errors{}
	maps.Copy(errs, otherErrs)
	if h, ok := any(entity).(orm.ErrorHolder); ok {
		maps.Copy(errs, h.Errors())
	}
	maps.Copy(errs, strictErrs)
	return s.renderValidationErrors(r, errs)
}

// readableEntity is entity as a JSON write response may show it: without
// the records of associations that are not in ReadAssociations. A saved
// entity holds them anyway, the targets a belongsToMany was marshalled
// from or the edit preloaded for its form, and writing an association is
// not reading it. The records are cleared on a shallow copy; entity itself
// is returned when there is nothing to clear, and is never changed.
func (s *Scaffold[E]) readableEntity(r *request, entity *E) *E {
	var projected *E
	for _, a := range r.assocs {
		if s.readable(a.Name()) {
			continue
		}
		if projected == nil {
			c := *entity
			projected = &c
		}
		orm.ClearProperty(projected, a.Property())
	}
	if projected == nil {
		return entity
	}
	return projected
}

// delete is Scaffold::_scaffoldDelete: POST only in HTML mode (DELETE or POST
// in JSON mode), 404 for a missing entity, then a flash message and the index
// (or JSON {"deleted": true}, an empty 204 with DeleteNoContent, or 409 on
// conflict). Failed application delete
// rules surface their error messages in the flash (or 409 JSON); database
// foreign key violations flash a conflict message (or return 409 JSON) instead
// of 500.
func (s *Scaffold[E]) delete(ctx context.Context, r *request) error {
	if r.json {
		if err := r.c.Request().AllowMethod("delete", "post"); err != nil {
			return err
		}
	} else {
		if err := r.c.Request().AllowMethod("post"); err != nil {
			return err
		}
	}
	entity, err := s.find(ctx, r, r.modelName, nil)
	if err != nil {
		if r.json && isNotFoundError(err) {
			return s.renderJSON(r, http.StatusNotFound, map[string]any{"error": err.Error()})
		}
		return err
	}
	if s.Authorize != nil {
		if err := s.Authorize(ctx, r.ctrl, "delete", entity); err != nil {
			return err
		}
	}
	id := r.pass[0]
	deleted, err := s.table.Delete(ctx, entity)
	if err != nil {
		if database.IsForeignKeyViolation(err) {
			msg := fmt.Sprintf("The %s with id: %s cannot be deleted because other records depend on it.", r.modelName, id)
			if r.json {
				return s.renderJSON(r, http.StatusConflict, map[string]any{"error": msg})
			}
			r.c.Flash().Error(msg)
			return r.c.Redirect(r.baseURL)
		}
		return err
	}
	if deleted {
		if r.json {
			if s.DeleteNoContent {
				return r.c.RespondJSON(http.StatusNoContent, nil)
			}
			return s.renderJSON(r, http.StatusOK, map[string]any{"deleted": true})
		}
		r.c.Flash().Success(fmt.Sprintf("The %s with id: %s has been deleted.", r.modelName, id))
	} else if msg := entityErrorMessages(entity); msg != "" {
		if r.json {
			payload := map[string]any{"error": msg}
			if h, ok := any(entity).(orm.ErrorHolder); ok && h.HasErrors() {
				payload["errors"] = h.Errors()
			}
			return s.renderJSON(r, http.StatusConflict, payload)
		}
		r.c.Flash().Error(msg)
	} else {
		msg := fmt.Sprintf("There was an error deleting the %s with id: %s", r.modelName, id)
		if r.json {
			return s.renderJSON(r, http.StatusConflict, map[string]any{"error": msg})
		}
		r.c.Flash().Error(msg)
	}
	return r.c.Redirect(r.baseURL)
}
