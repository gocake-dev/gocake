package utility

import (
	"strconv"
	"sync"
	"testing"
)

// Ports: Utility/InflectorTest::testInflectingSingulars
//
// Singularize turns table names into entity and class names, so every row of
// CakePHP's provider must come out the same, in snake case and camel case.
func TestSingularize(t *testing.T) {
	cases := []struct{ singular, plural string }{
		{"categoria", "categorias"},
		{"menu", "menus"},
		{"news", "news"},
		{"food_menu", "food_menus"},
		{"Menu", "Menus"},
		{"FoodMenu", "FoodMenus"},
		{"house", "houses"},
		{"powerhouse", "powerhouses"},
		{"quiz", "quizzes"},
		{"Bus", "Buses"},
		{"bus", "buses"},
		{"matrix_row", "matrix_rows"},
		{"matrix", "matrices"},
		{"vertex", "vertices"},
		{"index", "indices"},
		{"index", "indexes"},
		{"Alias", "Aliases"},
		{"Alias", "Alias"},
		{"Media", "Media"},
		{"NodeMedia", "NodeMedia"},
		{"alumnus", "alumni"},
		{"bacillus", "bacilli"},
		{"cactus", "cacti"},
		{"focus", "foci"},
		{"fungus", "fungi"},
		{"nucleus", "nuclei"},
		{"octopus", "octopuses"},
		{"radius", "radii"},
		{"stimulus", "stimuli"},
		{"syllabus", "syllabi"},
		{"terminus", "termini"},
		{"virus", "viruses"},
		{"person", "people"},
		{"glove", "gloves"},
		{"dove", "doves"},
		{"life", "lives"},
		{"knife", "knives"},
		{"wolf", "wolves"},
		{"slave", "slaves"},
		{"shelf", "shelves"},
		{"taxi", "taxis"},
		{"tax", "taxes"},
		{"Tax", "Taxes"},
		{"AwesomeTax", "AwesomeTaxes"},
		{"fax", "faxes"},
		{"wax", "waxes"},
		{"niche", "niches"},
		{"cave", "caves"},
		{"grave", "graves"},
		{"wave", "waves"},
		{"bureau", "bureaus"},
		{"genetic_analysis", "genetic_analyses"},
		{"doctor_diagnosis", "doctor_diagnoses"},
		{"paranthesis", "parantheses"}, //nolint:misspell // the reference data provider spells it this way
		{"Cause", "Causes"},
		{"colossus", "colossuses"},
		{"diagnosis", "diagnoses"},
		{"basis", "bases"},
		{"analysis", "analyses"},
		{"curve", "curves"},
		{"cafe", "cafes"},
		{"roof", "roofs"},
		{"foe", "foes"},
		{"database", "databases"},
		{"cookie", "cookies"},
		{"thief", "thieves"},
		{"potato", "potatoes"},
		{"hero", "heroes"},
		{"buffalo", "buffaloes"},
		{"baby", "babies"},
		{"tooth", "teeth"},
		{"goose", "geese"},
		{"foot", "feet"},
		{"objective", "objectives"},
		{"archive", "archives"},
		{"brief", "briefs"},
		{"quota", "quotas"},
		{"curve", "curves"},
		{"body_curve", "body_curves"},
		{"metadata", "metadata"},
		{"files_metadata", "files_metadata"},
		{"address", "addresses"},
		{"sieve", "sieves"},
		{"blue_octopus", "blue_octopuses"},
		{"chef", "chefs"},
		{"", ""},
		{"cache", "caches"},
		{"lens", "lenses"},
		{"species", "species"},
		{"animal_species", "animal_species"},
	}
	for _, c := range cases {
		if got := Singularize(c.plural); got != c.singular {
			t.Errorf("Singularize(%q) = %q, want %q", c.plural, got, c.singular)
		}
		singular, plural := Camelize(c.singular, "_"), Camelize(c.plural, "_")
		if got := Singularize(plural); got != singular {
			t.Errorf("Singularize(%q) = %q, want %q", plural, got, singular)
		}
	}
}

// Ports: Utility/InflectorTest::testSingularizeMultiWordIrregular
//
// An irregular pair that is the tail of a longer one must not win over it,
// and a prefix before the longest pair is kept.
func TestSingularizeMultiWordIrregular(t *testing.T) {
	t.Cleanup(ResetInflector)
	if err := InflectorRules(InflectIrregular, []InflectionRule{
		{"pregunta_frecuente", "preguntas_frecuentes"},
		{"categoria_pregunta_frecuente", "categorias_preguntas_frecuentes"},
	}, false); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"preguntas_frecuentes":                "pregunta_frecuente",
		"categorias_preguntas_frecuentes":     "categoria_pregunta_frecuente",
		"faq_categorias_preguntas_frecuentes": "faq_categoria_pregunta_frecuente",
	}
	for in, want := range cases {
		if got := Singularize(in); got != want {
			t.Errorf("Singularize(%q) = %q, want %q", in, got, want)
		}
	}
}

// Ports: Utility/InflectorTest::testInflectingPlurals
//
// Pluralize turns entity and class names into table names, so every row of
// CakePHP's provider must come out the same, in snake case and camel case.
func TestPluralize(t *testing.T) {
	cases := []struct{ plural, singular string }{
		{"axmen", "axman"},
		{"men", "man"},
		{"women", "woman"},
		{"humans", "human"},
		{"axmen", "axman"},
		{"men", "man"},
		{"women", "woman"},
		{"humans", "human"},
		{"categorias", "categoria"},
		{"houses", "house"},
		{"powerhouses", "powerhouse"},
		{"Buses", "Bus"},
		{"buses", "bus"},
		{"menus", "menu"},
		{"news", "news"},
		{"food_menus", "food_menu"},
		{"Menus", "Menu"},
		{"FoodMenus", "FoodMenu"},
		{"quizzes", "quiz"},
		{"matrix_rows", "matrix_row"},
		{"matrices", "matrix"},
		{"vertices", "vertex"},
		{"indexes", "index"},
		{"Aliases", "Alias"},
		{"Aliases", "Aliases"},
		{"Media", "Media"},
		{"NodeMedia", "NodeMedia"},
		{"alumni", "alumnus"},
		{"bacilli", "bacillus"},
		{"cacti", "cactus"},
		{"foci", "focus"},
		{"fungi", "fungus"},
		{"nuclei", "nucleus"},
		{"octopuses", "octopus"},
		{"radii", "radius"},
		{"stimuli", "stimulus"},
		{"syllabi", "syllabus"},
		{"termini", "terminus"},
		{"viruses", "virus"},
		{"people", "person"},
		{"people", "people"},
		{"gloves", "glove"},
		{"crises", "crisis"},
		{"taxes", "tax"},
		{"waves", "wave"},
		{"bureaus", "bureau"},
		{"cafes", "cafe"},
		{"roofs", "roof"},
		{"foes", "foe"},
		{"cookies", "cookie"},
		{"wolves", "wolf"},
		{"thieves", "thief"},
		{"potatoes", "potato"},
		{"heroes", "hero"},
		{"buffaloes", "buffalo"},
		{"teeth", "tooth"},
		{"geese", "goose"},
		{"feet", "foot"},
		{"objectives", "objective"},
		{"briefs", "brief"},
		{"quotas", "quota"},
		{"curves", "curve"},
		{"body_curves", "body_curve"},
		{"metadata", "metadata"},
		{"files_metadata", "files_metadata"},
		{"stadia", "stadia"},
		{"Addresses", "Address"},
		{"sieves", "sieve"},
		{"blue_octopuses", "blue_octopus"},
		{"chefs", "chef"},
		{"", ""},
		{"pokemon", "pokemon"},
	}
	for _, c := range cases {
		if got := Pluralize(c.singular); got != c.plural {
			t.Errorf("Pluralize(%q) = %q, want %q", c.singular, got, c.plural)
		}
		plural, singular := Camelize(c.plural, "_"), Camelize(c.singular, "_")
		if got := Pluralize(singular); got != plural {
			t.Errorf("Pluralize(%q) = %q, want %q", singular, got, plural)
		}
	}
}

// Ports: Utility/InflectorTest::testPluralizeMultiWordIrregular
//
// The longest irregular pair ending the word wins, whatever the order the
// pairs were added in.
func TestPluralizeMultiWordIrregular(t *testing.T) {
	t.Cleanup(ResetInflector)
	if err := InflectorRules(InflectIrregular, []InflectionRule{
		{"pregunta_frecuente", "preguntas_frecuentes"},
		{"categoria_pregunta_frecuente", "categorias_preguntas_frecuentes"},
	}, false); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"pregunta_frecuente":               "preguntas_frecuentes",
		"categoria_pregunta_frecuente":     "categorias_preguntas_frecuentes",
		"faq_categoria_pregunta_frecuente": "faq_categorias_preguntas_frecuentes",
	}
	for in, want := range cases {
		if got := Pluralize(in); got != want {
			t.Errorf("Pluralize(%q) = %q, want %q", in, got, want)
		}
	}
}

// Ports: Utility/InflectorTest::testInflectingMultiWordIrregulars
//
// An irregular word at the end of a phrase is inflected whether the words
// are separated by spaces, dashes or underscores. The plural and singular
// rules are emptied so that only the irregular pairs can produce the result
// (CakePHP's test means to do this, but its `['rules' => []]` adds a rule
// instead of removing any).
func TestInflectingMultiWordIrregulars(t *testing.T) {
	t.Cleanup(ResetInflector)
	if err := InflectorRules(InflectPlural, nil, true); err != nil {
		t.Fatal(err)
	}
	if err := InflectorRules(InflectSingular, nil, true); err != nil {
		t.Fatal(err)
	}

	singulars := map[string]string{
		"wisdom teeth": "wisdom tooth",
		"wisdom-teeth": "wisdom-tooth",
		"wisdom_teeth": "wisdom_tooth",
	}
	for in, want := range singulars {
		if got := Singularize(in); got != want {
			t.Errorf("Singularize(%q) = %q, want %q", in, got, want)
		}
	}
	plurals := map[string]string{
		"sweet potato": "sweet potatoes",
		"sweet-potato": "sweet-potatoes",
		"sweet_potato": "sweet_potatoes",
	}
	for in, want := range plurals {
		if got := Pluralize(in); got != want {
			t.Errorf("Pluralize(%q) = %q, want %q", in, got, want)
		}
	}
}

// Ports: Utility/InflectorTest::testClassNaming
//
// Classify maps a table name to the entity class name the ORM looks for.
func TestClassify(t *testing.T) {
	cases := map[string]string{
		"artists_genres": "ArtistsGenre",
		"file_systems":   "FileSystem",
		"news":           "News",
		"bureaus":        "Bureau",
	}
	for in, want := range cases {
		if got := Classify(in); got != want {
			t.Errorf("Classify(%q) = %q, want %q", in, got, want)
		}
	}
}

// Ports: Utility/InflectorTest::testTableNaming
//
// Tableize maps a class name to the table the ORM reads by convention.
func TestTableize(t *testing.T) {
	cases := map[string]string{
		"ArtistsGenre": "artists_genres",
		"FileSystem":   "file_systems",
		"News":         "news",
		"Bureau":       "bureaus",
	}
	for in, want := range cases {
		if got := Tableize(in); got != want {
			t.Errorf("Tableize(%q) = %q, want %q", in, got, want)
		}
	}
}

// Ports: Utility/InflectorTest::testCustomPluralRule
//
// Applications add their own plural rules, irregular words and uninflected
// words; they must win over the defaults while the defaults keep working,
// including irregular words at the end of camel-cased and spaced names.
func TestCustomPluralRule(t *testing.T) {
	t.Cleanup(ResetInflector)
	if err := InflectorRules(InflectPlural, []InflectionRule{{`(?i)^(custom)$`, `${1}izables`}}, false); err != nil {
		t.Fatal(err)
	}
	if err := InflectorRules(InflectUninflected, []InflectionRule{{Pattern: "uninflectable"}}, false); err != nil {
		t.Fatal(err)
	}

	check := func(in, want string) {
		t.Helper()
		if got := Pluralize(in); got != want {
			t.Errorf("Pluralize(%q) = %q, want %q", in, got, want)
		}
	}
	check("custom", "customizables")
	check("uninflectable", "uninflectable")

	if err := InflectorRules(InflectPlural, []InflectionRule{{`(?i)^(alert)$`, `${1}ables`}}, false); err != nil {
		t.Fatal(err)
	}
	if err := InflectorRules(InflectIrregular, []InflectionRule{{"amaze", "amazable"}, {"phone", "phonezes"}}, false); err != nil {
		t.Fatal(err)
	}
	if err := InflectorRules(InflectUninflected, []InflectionRule{{Pattern: "noflect"}, {Pattern: "abtuse"}}, false); err != nil {
		t.Fatal(err)
	}
	check("noflect", "noflect")
	check("abtuse", "abtuse")
	check("alert", "alertables")
	check("amaze", "amazable")
	check("phone", "phonezes")

	check("criterion", "criteria")
	check("test_criterion", "test_criteria")
	check("Criterion", "Criteria")
	check("TestCriterion", "TestCriteria")
	check("Test Criterion", "Test Criteria")
}

// Ports: Utility/InflectorTest::testCustomSingularRule
//
// Custom singular rules are tried before the defaults, and custom irregular
// pairs work in the singular direction too.
func TestCustomSingularRule(t *testing.T) {
	t.Cleanup(ResetInflector)
	if err := InflectorRules(InflectUninflected, []InflectionRule{{Pattern: "singulars"}}, false); err != nil {
		t.Fatal(err)
	}
	if err := InflectorRules(InflectSingular, []InflectionRule{{`(?i)(eple)r$`, `${1}`}, {`(?i)(jente)r$`, `${1}`}}, false); err != nil {
		t.Fatal(err)
	}

	check := func(in, want string) {
		t.Helper()
		if got := Singularize(in); got != want {
			t.Errorf("Singularize(%q) = %q, want %q", in, got, want)
		}
	}
	check("epler", "eple")
	check("jenter", "jente")

	if err := InflectorRules(InflectSingular, []InflectionRule{{`(?i)^(bil)er$`, `${1}`}, {`(?i)^(inflec|contribu)tors$`, `${1}ta`}}, false); err != nil {
		t.Fatal(err)
	}
	if err := InflectorRules(InflectIrregular, []InflectionRule{{"spinor", "spins"}}, false); err != nil {
		t.Fatal(err)
	}

	check("spins", "spinor")
	check("inflectors", "inflecta")
	check("contributors", "contributa")
	check("singulars", "singulars")

	check("criteria", "criterion")
	check("test_criteria", "test_criterion")
	check("Criteria", "Criterion")
	check("TestCriteria", "TestCriterion")
	check("Test Criteria", "Test Criterion")
}

// Ports: Utility/InflectorTest::testRulesClearsCaches
//
// Results are cached, so adding rules must drop the cached results or the
// new rules would be ignored for words already inflected.
func TestRulesClearsCaches(t *testing.T) {
	t.Cleanup(ResetInflector)
	if got := Singularize("Bananas"); got != "Banana" {
		t.Errorf("Singularize(Bananas) = %q, want Banana", got)
	}
	if got := Tableize("Banana"); got != "bananas" {
		t.Errorf("Tableize(Banana) = %q, want bananas", got)
	}
	if got := Pluralize("Banana"); got != "Bananas" {
		t.Errorf("Pluralize(Banana) = %q, want Bananas", got)
	}

	if err := InflectorRules(InflectSingular, []InflectionRule{{`(?i)(.*)nas$`, `${1}zzz`}}, false); err != nil {
		t.Fatal(err)
	}
	if got := Singularize("Bananas"); got != "Banazzz" {
		t.Errorf("Singularize(Bananas) = %q, want Banazzz: was inflected with old rules", got)
	}

	if err := InflectorRules(InflectPlural, []InflectionRule{{`(?i)(.*)na$`, `${1}zzz`}}, false); err != nil {
		t.Fatal(err)
	}
	if err := InflectorRules(InflectIrregular, []InflectionRule{{"corpus", "corpora"}}, false); err != nil {
		t.Fatal(err)
	}
	if got := Pluralize("Banana"); got != "Banazzz" {
		t.Errorf("Pluralize(Banana) = %q, want Banazzz: was inflected with old rules", got)
	}
	if got := Pluralize("corpus"); got != "corpora" {
		t.Errorf("Pluralize(corpus) = %q, want corpora: was inflected with old irregular form", got)
	}
}

// Ports: Utility/InflectorTest::testCustomRuleWithReset
//
// With reset the given rules replace the defaults, which is how another
// language's inflections (here Portuguese) are installed.
func TestCustomRuleWithReset(t *testing.T) {
	t.Cleanup(ResetInflector)
	var uninflected []InflectionRule
	for _, p := range []string{"atlas", "lapis", "onibus", "pires", "virus", ".*x"} {
		uninflected = append(uninflected, InflectionRule{Pattern: p})
	}
	if err := InflectorRules(InflectSingular, []InflectionRule{{`(?i)^(.*)(a|e|o|u)is$`, `${1}${2}l`}}, true); err != nil {
		t.Fatal(err)
	}
	if err := InflectorRules(InflectPlural, []InflectionRule{{`(?i)^(.*)(a|e|o|u)l$`, `${1}${2}is`}}, true); err != nil {
		t.Fatal(err)
	}
	if err := InflectorRules(InflectUninflected, uninflected, true); err != nil {
		t.Fatal(err)
	}
	if err := InflectorRules(InflectIrregular, []InflectionRule{{"as", "ases"}}, true); err != nil {
		t.Fatal(err)
	}

	if got := Pluralize("Alcool"); got != "Alcoois" {
		t.Errorf("Pluralize(Alcool) = %q, want Alcoois", got)
	}
	if got := Pluralize("Atlas"); got != "Atlas" {
		t.Errorf("Pluralize(Atlas) = %q, want Atlas", got)
	}
	if got := Singularize("Alcoois"); got != "Alcool" {
		t.Errorf("Singularize(Alcoois) = %q, want Alcool", got)
	}
	if got := Singularize("Atlas"); got != "Atlas" {
		t.Errorf("Singularize(Atlas) = %q, want Atlas", got)
	}
}

// ResetInflector must bring back the default rules after a reset that
// removed them.
func TestResetInflectorRestoresDefaults(t *testing.T) {
	t.Cleanup(ResetInflector)
	if err := InflectorRules(InflectPlural, nil, true); err != nil {
		t.Fatal(err)
	}
	if got := Pluralize("post"); got != "post" {
		t.Errorf("Pluralize(post) with no plural rules = %q, want post", got)
	}
	ResetInflector()
	if got := Pluralize("post"); got != "posts" {
		t.Errorf("Pluralize(post) after ResetInflector = %q, want posts", got)
	}
}

// Words come from request data as well as from code, so the result caches
// must stay bounded however many distinct words are inflected.
func TestInflectorCacheIsBounded(t *testing.T) {
	t.Cleanup(ResetInflector)
	for i := 0; i < 3*inflectorCacheLimit; i++ {
		Pluralize("word" + strconv.Itoa(i))
	}
	inflector.mu.RLock()
	n := len(inflector.cache[cachePluralize])
	inflector.mu.RUnlock()
	if n > inflectorCacheLimit {
		t.Errorf("pluralize cache holds %d entries, want at most %d", n, inflectorCacheLimit)
	}
}

// The Inflector is package state used by every request, so inflecting while
// rules change must be safe (run with -race).
func TestInflectorConcurrentUse(t *testing.T) {
	t.Cleanup(ResetInflector)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				w := "item" + strconv.Itoa(j%50)
				if got := Singularize(Pluralize(w)); got != w {
					t.Errorf("Singularize(Pluralize(%q)) = %q", w, got)
					return
				}
				Tableize("Item" + strconv.Itoa(i))
				Classify("items")
			}
		}(i)
	}
	for j := 0; j < 20; j++ {
		if err := InflectorRules(InflectUninflected, []InflectionRule{{Pattern: "nothing" + strconv.Itoa(j)}}, false); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
}
