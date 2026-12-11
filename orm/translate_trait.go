package orm

// Translatable is implemented by any entity pointer whose struct embeds Entity.
// It exposes the "_locale" and "_translations" state managed by TranslateBehavior
// and CakePHP's TranslateTrait.
type Translatable interface {
	Locale() string
	SetLocale(locale string)
	Translations() map[string]any
	SetTranslations(m map[string]any)
}

type cleanTranslatable interface {
	Translatable
	setLocaleClean(locale string)
	setTranslationsClean(m map[string]any)
}

// Translation returns the translation entity for language on entity, creating
// an empty *E if missing, and marks "_translations" dirty so Save persists any
// changes made to it: CakePHP's TranslateTrait::translation. If language equals
// entity's current Locale(), entity itself is returned.
func Translation[E any](entity *E, language string) *E {
	tr, ok := any(entity).(Translatable)
	if !ok {
		return entity
	}
	if language != "" && language == tr.Locale() {
		return entity
	}
	m := tr.Translations()
	created := false
	if m == nil {
		m = map[string]any{}
		created = true
	}
	existing, exists := m[language]
	te, valid := existing.(*E)
	if !exists || !valid || te == nil {
		te = new(E)
		m[language] = te
		created = true
	}
	if created {
		tr.SetTranslations(m)
	}
	if d, ok := any(entity).(DirtyTracker); ok {
		d.SetDirty("_translations", true)
	}
	return te
}

// TranslationsOf returns all translations stored on entity keyed by locale as
// a typed map[string]*E (nil when none are set).
func TranslationsOf[E any](entity *E) map[string]*E {
	tr, ok := any(entity).(Translatable)
	if !ok {
		return nil
	}
	raw := tr.Translations()
	if raw == nil {
		return nil
	}
	out := make(map[string]*E, len(raw))
	for lang, v := range raw {
		if te, ok := v.(*E); ok && te != nil {
			out[lang] = te
		}
	}
	return out
}
