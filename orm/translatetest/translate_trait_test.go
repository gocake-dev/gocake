package translatetest

import (
	"context"
	"fmt"
	"testing"

	"github.com/gocake-dev/gocake/internal/ormdb"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/Behavior/Translate/TranslateTraitTest::testTranslationCreate, ORM/Behavior/Translate/TranslateTraitTest::testTranslationDirty, ORM/Behavior/Translate/TranslateTraitTest::testTranslationEmpty, ORM/Behavior/Translate/TranslateTraitTest::testTranslationModify
func TestTranslateTrait(t *testing.T) {
	t.Run("Create", func(t *testing.T) {
		a := &Article{Title: "Original"}
		es := orm.Translation(a, "es")
		if es == nil || es == a {
			t.Fatalf("expected new translation entity for es")
		}
		es.Title = "Español"
		if got := orm.TranslationsOf(a)["es"]; got != es || got.Title != "Español" {
			t.Fatalf("got translation %#v, want Español", got)
		}
	})

	t.Run("Dirty", func(t *testing.T) {
		a := &Article{Title: "Original"}
		a.Clean()
		if a.IsDirty("_translations") {
			t.Fatalf("expected clean entity before Translation()")
		}
		_ = orm.Translation(a, "fr")
		if !a.IsDirty("_translations") {
			t.Fatalf("expected _translations to be dirty after Translation()")
		}
	})

	t.Run("Empty", func(t *testing.T) {
		a := &Article{}
		a.SetLocale("en")
		same := orm.Translation(a, "en")
		if same != a {
			t.Fatalf("expected Translation(a, a.Locale()) to return entity itself")
		}
		de := orm.Translation(a, "de")
		if de == a || de.Title != "" {
			t.Fatalf("expected fresh empty translation for de, got %#v", de)
		}
	})

	t.Run("Modify", func(t *testing.T) {
		a := &Article{}
		fr := orm.Translation(a, "fr")
		fr.Title = "Un"
		fr2 := orm.Translation(a, "fr")
		if fr2 != fr {
			t.Fatalf("expected same translation entity on second call")
		}
		fr2.Title = "Deux"
		if orm.TranslationsOf(a)["fr"].Title != "Deux" {
			t.Fatalf("expected modified title Deux, got %q", orm.TranslationsOf(a)["fr"].Title)
		}
	})
}

// Ports: ORM/MarshallerTest::testOneWithTranslations, ORM/MarshallerTest::testMergeWithTranslations
func TestMarshallerWithTranslations(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		resetLocale(t)
		_, connName := seedTranslateFixtures(t, kind, dsn)
		ctx := context.Background()

		articles := newArticlesTable(connName)
		articles.AddBehavior("Translate", &orm.TranslateBehavior{
			Strategy: orm.TranslateStrategyEAV,
			Fields:   []string{"title", "body"},
		})

		// One (NewEntity) with _translations
		ent, err := articles.NewEntity(ctx, map[string]any{
			"title": "Main Title",
			"body":  "Main Body",
			"_translations": map[string]any{
				"es": map[string]any{"title": "Titulo ES", "body": "Cuerpo ES"},
				"fr": map[string]any{"title": "Titre FR", "body": "Corps FR"},
			},
		})
		if err != nil {
			t.Fatalf("NewEntity: %v", err)
		}
		if ent.Title != "Main Title" {
			t.Fatalf("Title = %q, want Main Title", ent.Title)
		}
		trs := orm.TranslationsOf(ent)
		if len(trs) != 2 || trs["es"].Title != "Titulo ES" || trs["fr"].Body != "Corps FR" {
			t.Fatalf("unexpected translations: %#v", trs)
		}

		// Merge (PatchEntity) updates existing translation entity and adds new one
		existingES := trs["es"]
		err = articles.PatchEntity(ctx, ent, map[string]any{
			"title": "Updated Main",
			"_translations": map[string]any{
				"es": map[string]any{"title": "Nuevo Titulo ES"},
				"de": map[string]any{"title": "Titel DE"},
			},
		})
		if err != nil {
			t.Fatalf("PatchEntity: %v", err)
		}
		trs = orm.TranslationsOf(ent)
		if trs["es"] != existingES {
			t.Fatalf("expected existing es entity to be patched in place")
		}
		if trs["es"].Title != "Nuevo Titulo ES" || trs["es"].Body != "Cuerpo ES" {
			t.Fatalf("unexpected es translation after patch: %#v", trs["es"])
		}
		if trs["de"].Title != "Titel DE" || trs["fr"].Title != "Titre FR" {
			t.Fatalf("unexpected de/fr translations: %#v", trs)
		}
	})
}

// Ports: ORM/Behavior/BehaviorRegressionTest::testTreeAndTranslateIntegration
func TestTreeAndTranslateIntegration(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		resetLocale(t)
		conn, connName := ormdb.OpenDB(t, kind, dsn)
		ctx := context.Background()
		pk := idColDDL(kind)

		execDDL(t, conn,
			fmt.Sprintf(`CREATE TABLE number_trees (id %s, name VARCHAR(255), parent_id INTEGER NULL, lft INTEGER, rght INTEGER)`, pk),
			fmt.Sprintf(`CREATE TABLE i18n (id %s, locale VARCHAR(6) NOT NULL, model VARCHAR(255) NOT NULL, foreign_key INTEGER NOT NULL, field VARCHAR(255) NOT NULL, content TEXT)`, pk),
			`INSERT INTO number_trees (id, name, parent_id, lft, rght) VALUES
				(1, 'electronics', NULL, 1, 20),
				(2, 'televisions', 1, 2, 9),
				(11, 'alien stuff', NULL, 21, 22)`,
			`INSERT INTO i18n (locale, model, foreign_key, field, content) VALUES
				('dan', 'NumberTrees', 1, 'name', 'Elektroniker'),
				('dan', 'NumberTrees', 11, 'name', 'Alien Tingerne')`,
		)
		syncSeq(t, conn, kind, "number_trees")
		syncSeq(t, conn, kind, "i18n")

		trees := orm.NewTable[NumberTree](orm.TableConfig{
			Alias:      "NumberTrees",
			Table:      "number_trees",
			PrimaryKey: []string{"id"},
			Connection: connName,
		})
		trees.AddBehavior("Tree", &orm.TreeBehavior{})
		trees.AddBehavior("Translate", &orm.TranslateBehavior{
			Strategy: orm.TranslateStrategyEAV,
			Fields:   []string{"name"},
		})

		all, err := trees.Find().Find("translations").Threaded(ctx, orm.ThreadOptions{})
		if err != nil {
			t.Fatalf("Threaded + translations: %v", err)
		}
		if len(all) != 2 {
			t.Fatalf("len(all) = %d, want 2 roots", len(all))
		}
		got := []string{
			orm.Translation(&all[0], "dan").Name,
			orm.Translation(&all[1], "dan").Name,
		}
		if got[0] != "Elektroniker" || got[1] != "Alien Tingerne" {
			t.Fatalf("got %v, want [Elektroniker Alien Tingerne]", got)
		}
	})
}
