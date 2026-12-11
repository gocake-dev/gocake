package utility

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
)

// InflectionKind names one of the Inflector's rule sets, as the type
// argument of CakePHP's Inflector::rules() does.
type InflectionKind int

const (
	// InflectPlural is the list of rules Pluralize tries in order.
	InflectPlural InflectionKind = iota
	// InflectSingular is the list of rules Singularize tries in order.
	InflectSingular
	// InflectIrregular is the list of singular and plural word pairs that
	// both Pluralize and Singularize check before any rule.
	InflectIrregular
	// InflectUninflected is the list of patterns of words that are the same
	// in the singular and the plural.
	InflectUninflected
)

// InflectionRule is one entry of a rule set. Its meaning depends on the
// InflectionKind it is given with:
//
//   - InflectPlural and InflectSingular: Pattern is a Go regular expression
//     (add "(?i)" for CakePHP's /i flag) and Replacement is a
//     regexp.Regexp.Expand template, so PHP's \1 is written ${1}. Every
//     match in the word is replaced, as preg_replace does.
//   - InflectIrregular: Pattern is the singular word and Replacement its
//     plural, both lower-case.
//   - InflectUninflected: Pattern is a literal word (quoted) that must match
//     the whole word, case-insensitively; Replacement is not used.
type InflectionRule struct {
	Pattern     string
	Replacement string
}

// compiledRule is a plural or singular rule with its regular expression.
type compiledRule struct {
	pattern     string
	re          *regexp.Regexp
	replacement string
}

// inflectionRules is one immutable state of the Inflector's rule sets.
// InflectorRules builds a new one rather than changing the current one, so
// an inflection in progress keeps a consistent view.
type inflectionRules struct {
	plural      []compiledRule
	singular    []compiledRule
	irregular   []InflectionRule
	uninflected []string

	// Derived from irregular: CakePHP's $_cache['irregular'] regexes.
	irregularPlural        *regexp.Regexp
	irregularPluralUpper   *regexp.Regexp
	irregularSingular      *regexp.Regexp
	irregularSingularUpper *regexp.Regexp
	pluralOf               map[string]string // lower-case singular to plural
	singularOf             map[string]string // plural to singular, first pair wins

	// Derived from uninflected: CakePHP's $_cache['uninflected'] regex.
	uninflectedRe *regexp.Regexp
}

// The default rules, from CakePHP's Inflector::$_plural. Patterns are PHP's
// with /i written as (?i); replacements use ${n} for PHP's \n.
var defaultPluralRules = []InflectionRule{
	{`(?i)(s)tatus$`, `${1}tatuses`},
	{`(?i)(quiz)$`, `${1}zes`},
	{`(?i)^(ox)$`, `${1}${2}en`},
	{`(?i)([m|l])ouse$`, `${1}ice`},
	{`(?i)(matr|vert)(ix|ex)$`, `${1}ices`},
	{`(?i)(x|ch|ss|sh)$`, `${1}es`},
	{`(?i)([^aeiouy]|qu)y$`, `${1}ies`},
	{`(?i)(hive)$`, `${1}s`},
	{`(?i)(chef)$`, `${1}s`},
	{`(?i)(?:([^f])fe|([lre])f)$`, `${1}${2}ves`},
	{`(?i)sis$`, `ses`},
	{`(?i)([ti])um$`, `${1}a`},
	{`(?i)(p)erson$`, `${1}eople`},
	// PHP's /(?<!u)(m)an$/i => '\1en'. RE2 has no look-behind, so the
	// character before the "m" (or the start of the word) is captured as
	// ${1} and put back: "woman" becomes "women", "human" is left to the
	// rules below.
	{`(?i)(^|[^u])(m)an$`, `${1}${2}en`},
	{`(?i)(c)hild$`, `${1}hildren`},
	{`(?i)(buffal|tomat)o$`, `${1}${2}oes`},
	{`(?i)(alumn|bacill|cact|foc|fung|nucle|radi|stimul|syllab|termin)us$`, `${1}i`},
	{`(?i)us$`, `uses`},
	{`(?i)(alias)$`, `${1}es`},
	{`(?i)(ax|cris|test)is$`, `${1}es`},
	{`s$`, `s`},
	{`^$`, ``},
	{`$`, `s`},
}

// The default rules, from CakePHP's Inflector::$_singular.
var defaultSingularRules = []InflectionRule{
	{`(?i)(s)tatuses$`, `${1}${2}tatus`},
	{`(?i)^(.*)(menu)s$`, `${1}${2}`},
	{`(?i)(quiz)zes$`, `${1}`},
	{`(?i)(matr)ices$`, `${1}ix`},
	{`(?i)(vert|ind)ices$`, `${1}ex`},
	{`(?i)^(ox)en`, `${1}`},
	{`(?i)(alias|lens)(es)*$`, `${1}`},
	{`(?i)(alumn|bacill|cact|foc|fung|nucle|radi|stimul|syllab|termin|viri?)i$`, `${1}us`},
	{`(?i)([ftw]ax)es`, `${1}`},
	{`(?i)(cris|ax|test)es$`, `${1}is`},
	{`(?i)(shoe)s$`, `${1}`},
	{`(?i)(o)es$`, `${1}`},
	{`ouses$`, `ouse`},
	{`([^a])uses$`, `${1}us`},
	{`(?i)([m|l])ice$`, `${1}ouse`},
	{`(?i)(x|ch|ss|sh)es$`, `${1}`},
	{`(?i)(m)ovies$`, `${1}${2}ovie`},
	{`(?i)(s)eries$`, `${1}${2}eries`},
	{`(?i)(s)pecies$`, `${1}${2}pecies`},
	{`(?i)([^aeiouy]|qu)ies$`, `${1}y`},
	{`(?i)(tive)s$`, `${1}`},
	{`(?i)(hive)s$`, `${1}`},
	{`(?i)(drive)s$`, `${1}`},
	{`(?i)([le])ves$`, `${1}f`},
	{`(?i)([^rfoa])ves$`, `${1}fe`},
	{`(?i)(^analy)ses$`, `${1}sis`},
	{`(?i)(analy|diagno|^ba|(p)arenthe|(p)rogno|(s)ynop|(t)he)ses$`, `${1}${2}sis`},
	{`(?i)([ti])a$`, `${1}um`},
	{`(?i)(p)eople$`, `${1}${2}erson`},
	{`(?i)(m)en$`, `${1}an`},
	{`(?i)(c)hildren$`, `${1}${2}hild`},
	{`(?i)(n)ews$`, `${1}${2}ews`},
	{`eaus$`, `eau`},
	{`^(.*us)$`, `${1}`},
	{`(?i)s$`, ``},
}

// The default irregular pairs, from CakePHP's Inflector::$_irregular, in
// its order.
var defaultIrregularRules = []InflectionRule{
	{"atlas", "atlases"},
	{"beef", "beefs"},
	{"brief", "briefs"},
	{"brother", "brothers"},
	{"cafe", "cafes"},
	{"child", "children"},
	{"cookie", "cookies"},
	{"corpus", "corpuses"},
	{"cow", "cows"},
	{"criterion", "criteria"},
	{"ganglion", "ganglions"},
	{"genie", "genies"},
	{"genus", "genera"},
	{"graffito", "graffiti"},
	{"hoof", "hoofs"},
	{"loaf", "loaves"},
	{"man", "men"},
	{"money", "monies"},
	{"mongoose", "mongooses"},
	{"move", "moves"},
	{"mythos", "mythoi"},
	{"niche", "niches"},
	{"numen", "numina"},
	{"occiput", "occiputs"},
	{"octopus", "octopuses"},
	{"opus", "opuses"},
	{"ox", "oxen"},
	{"penis", "penises"},
	{"person", "people"},
	{"sex", "sexes"},
	{"soliloquy", "soliloquies"},
	{"testis", "testes"},
	{"trilby", "trilbys"},
	{"turf", "turfs"},
	{"potato", "potatoes"},
	{"hero", "heroes"},
	{"tooth", "teeth"},
	{"goose", "geese"},
	{"foot", "feet"},
	{"foe", "foes"},
	{"sieve", "sieves"},
	{"cache", "caches"},
}

// The default uninflected patterns, from CakePHP's Inflector::$_uninflected.
var defaultUninflected = []string{
	`.*[nrlm]ese`, `.*data`, `.*deer`, `.*fish`, `.*measles`, `.*ois`,
	`.*pox`, `.*sheep`, `people`, `feedback`, `stadia`, `.*?media`,
	`chassis`, `clippers`, `debris`, `diabetes`, `equipment`, `gallows`,
	`graffiti`, `headquarters`, `information`, `innings`, `news`, `nexus`,
	`pokemon`, `proceedings`, `research`, `sea[- ]bass`, `series`, `species`, `weather`,
}

// defaultRules is compiled once; ResetInflector goes back to it.
var defaultRules = newDefaultRules()

func newDefaultRules() *inflectionRules {
	plural, err := mergeRules(defaultPluralRules, nil)
	if err != nil {
		panic(err)
	}
	singular, err := mergeRules(defaultSingularRules, nil)
	if err != nil {
		panic(err)
	}
	r := &inflectionRules{
		plural:      plural,
		singular:    singular,
		irregular:   mergePairs(defaultIrregularRules, nil),
		uninflected: defaultUninflected,
	}
	r.deriveIrregular()
	if err := r.deriveUninflected(); err != nil {
		panic(err)
	}
	return r
}

// inflectorCacheKind indexes the result caches, one per inflection, as the
// keys of CakePHP's Inflector::$_cache.
type inflectorCacheKind int

const (
	cachePluralize inflectorCacheKind = iota
	cacheSingularize
	cacheTableize
	cacheClassify
	numInflectorCaches
)

// inflectorCacheLimit caps each result cache. CakePHP's cache lives for one
// request; here it lives as long as the process, and the words come from
// anywhere (table names, but also request data passed to Classify), so an
// unbounded map would grow without limit. When a cache is full it is
// emptied: the inflections are cheap to recompute and the set of words a
// program really uses fills it again quickly.
const inflectorCacheLimit = 1000

// inflector is the package's Inflector state, shared like CakePHP's static
// properties. rules is replaced, never changed, under mu; gen counts the
// replacements so a result computed with old rules is not cached after the
// caches were cleared.
var inflector = struct {
	mu    sync.RWMutex
	rules *inflectionRules
	gen   uint64
	cache [numInflectorCaches]map[string]string
}{rules: defaultRules}

// cachedInflection returns the cached result for word, or the current rules
// and generation to compute and remember it with.
func cachedInflection(kind inflectorCacheKind, word string) (string, bool, *inflectionRules, uint64) {
	inflector.mu.RLock()
	defer inflector.mu.RUnlock()
	if v, ok := inflector.cache[kind][word]; ok {
		return v, true, nil, 0
	}
	return "", false, inflector.rules, inflector.gen
}

// rememberInflection caches result for word unless the rules changed since
// gen was read.
func rememberInflection(kind inflectorCacheKind, word, result string, gen uint64) {
	inflector.mu.Lock()
	defer inflector.mu.Unlock()
	if gen != inflector.gen {
		return
	}
	m := inflector.cache[kind]
	if m == nil || len(m) >= inflectorCacheLimit {
		m = make(map[string]string)
		inflector.cache[kind] = m
	}
	m[word] = result
}

// Pluralize returns word in plural form: "person" becomes "people",
// "post" becomes "posts". Irregular words are checked first (the last word
// of "sweet_potato" too, keeping its first letter's case), then the
// uninflected patterns, then the plural rules in order; a word no rule
// matches is returned as it is.
func Pluralize(word string) string {
	v, ok, rules, gen := cachedInflection(cachePluralize, word)
	if ok {
		return v
	}
	result := rules.pluralize(word)
	rememberInflection(cachePluralize, word, result, gen)
	return result
}

// Singularize returns word in singular form: "people" becomes "person",
// "posts" becomes "post". It checks the irregular words, the uninflected
// patterns and then the singular rules, as Pluralize does.
func Singularize(word string) string {
	v, ok, rules, gen := cachedInflection(cacheSingularize, word)
	if ok {
		return v
	}
	result := rules.singularize(word)
	rememberInflection(cacheSingularize, word, result, gen)
	return result
}

// Tableize returns the table name for a model class name: "Person" becomes
// "people", "ArtistsGenre" becomes "artists_genres".
func Tableize(className string) string {
	v, ok, _, gen := cachedInflection(cacheTableize, className)
	if ok {
		return v
	}
	result := Pluralize(Underscore(className))
	rememberInflection(cacheTableize, className, result, gen)
	return result
}

// Classify returns the class name for a table name: "people" becomes
// "Person", "file_systems" becomes "FileSystem".
func Classify(tableName string) string {
	v, ok, _, gen := cachedInflection(cacheClassify, tableName)
	if ok {
		return v
	}
	result := Camelize(Singularize(tableName), "_")
	rememberInflection(cacheClassify, tableName, result, gen)
	return result
}

// InflectorRules adds rules of the given kind, as CakePHP's
// Inflector::rules() does. The new rules are tried before the existing
// ones; an existing plural, singular or irregular entry with the same
// Pattern is replaced. With reset the new rules replace all the rules of
// that kind instead. Every cached inflection is cleared.
//
// Rules are meant to be set while the application starts. An invalid
// regular expression Pattern (for InflectPlural or InflectSingular) or an
// unknown InflectionKind returns an error without changing the current rules.
// Patterns passed with InflectUninflected are quoted as literal words.
func InflectorRules(kind InflectionKind, rules []InflectionRule, reset bool) error {
	inflector.mu.Lock()
	defer inflector.mu.Unlock()

	cur := inflector.rules
	next := *cur
	oldPlural, oldSingular, oldIrregular := cur.plural, cur.singular, cur.irregular
	if reset {
		oldPlural, oldSingular, oldIrregular = nil, nil, nil
	}
	switch kind {
	case InflectPlural:
		merged, err := mergeRules(rules, oldPlural)
		if err != nil {
			return err
		}
		next.plural = merged
	case InflectSingular:
		merged, err := mergeRules(rules, oldSingular)
		if err != nil {
			return err
		}
		next.singular = merged
	case InflectIrregular:
		next.irregular = mergePairs(rules, oldIrregular)
		next.deriveIrregular()
	case InflectUninflected:
		patterns := make([]string, 0, len(rules)+len(cur.uninflected))
		for _, r := range rules {
			patterns = append(patterns, regexp.QuoteMeta(r.Pattern))
		}
		if !reset {
			patterns = append(patterns, cur.uninflected...)
		}
		next.uninflected = patterns
		if err := next.deriveUninflected(); err != nil {
			return err
		}
	default:
		return fmt.Errorf("utility: unknown InflectionKind %d", kind)
	}

	inflector.rules = &next
	clearInflectorCaches()
	return nil
}

// ResetInflector restores the default rules and clears every cached
// inflection, as CakePHP's Inflector::reset() does.
func ResetInflector() {
	inflector.mu.Lock()
	defer inflector.mu.Unlock()
	inflector.rules = defaultRules
	clearInflectorCaches()
}

// clearInflectorCaches empties the result caches; inflector.mu must be held
// for writing.
func clearInflectorCaches() {
	inflector.gen++
	for i := range inflector.cache {
		inflector.cache[i] = nil
	}
}

// mergeRules compiles rules and puts them before the entries of old whose
// pattern is not among them, as PHP's `$rules + static::$_plural` does. A
// pattern given twice keeps its first replacement.
func mergeRules(rules []InflectionRule, old []compiledRule) ([]compiledRule, error) {
	seen := make(map[string]bool, len(rules))
	out := make([]compiledRule, 0, len(rules)+len(old))
	for _, r := range rules {
		if seen[r.Pattern] {
			continue
		}
		seen[r.Pattern] = true
		re, err := regexp.Compile(r.Pattern)
		if err != nil {
			return nil, fmt.Errorf("utility: invalid inflector pattern %q: %w", r.Pattern, err)
		}
		out = append(out, compiledRule{pattern: r.Pattern, re: re, replacement: r.Replacement})
	}
	for _, r := range old {
		if !seen[r.pattern] {
			out = append(out, r)
		}
	}
	return out, nil
}

// mergePairs is mergeRules for the irregular pairs, keyed by the singular.
func mergePairs(pairs, old []InflectionRule) []InflectionRule {
	seen := make(map[string]bool, len(pairs))
	out := make([]InflectionRule, 0, len(pairs)+len(old))
	for _, list := range [][]InflectionRule{pairs, old} {
		for _, p := range list {
			if !seen[p.Pattern] {
				seen[p.Pattern] = true
				out = append(out, p)
			}
		}
	}
	return out
}

// deriveIrregular builds the irregular regexes as CakePHP's pluralize() and
// singularize() do: the words as alternatives after a lazy prefix ending at
// a word boundary or underscore (case-insensitive), or ending at a
// lower-case letter before the capitalised word (case-sensitive), so that
// "wisdom teeth", "faq_categorias" and "TestCriteria" all find their last
// word. The words are quoted, where CakePHP inserts them as they are; for
// the plain words irregular pairs hold this is the same.
func (r *inflectionRules) deriveIrregular() {
	r.irregularPlural, r.irregularPluralUpper = nil, nil
	r.irregularSingular, r.irregularSingularUpper = nil, nil
	r.pluralOf = make(map[string]string, len(r.irregular))
	r.singularOf = make(map[string]string, len(r.irregular))
	// With no pairs CakePHP's regex would be "(...)()$", which matches
	// nearly every word and returns it unchanged (with PHP warnings); no
	// pairs here means no irregular word.
	if len(r.irregular) == 0 {
		return
	}
	singulars := make([]string, 0, len(r.irregular))
	singularsUpper := make([]string, 0, len(r.irregular))
	plurals := make([]string, 0, len(r.irregular))
	pluralsUpper := make([]string, 0, len(r.irregular))
	for _, p := range r.irregular {
		singulars = append(singulars, regexp.QuoteMeta(p.Pattern))
		singularsUpper = append(singularsUpper, regexp.QuoteMeta(upperFirstASCII(p.Pattern)))
		plurals = append(plurals, regexp.QuoteMeta(p.Replacement))
		pluralsUpper = append(pluralsUpper, regexp.QuoteMeta(upperFirstASCII(p.Replacement)))
		if _, ok := r.pluralOf[lowerASCII(p.Pattern)]; !ok {
			r.pluralOf[lowerASCII(p.Pattern)] = p.Replacement
		}
		if _, ok := r.singularOf[p.Replacement]; !ok {
			r.singularOf[p.Replacement] = p.Pattern
		}
	}
	r.irregularPlural = regexp.MustCompile(`(?i)(.*?(?:\b|_))(` + strings.Join(singulars, "|") + `)$`)
	r.irregularPluralUpper = regexp.MustCompile(`(.*?(?:\b|[a-z]))(` + strings.Join(singularsUpper, "|") + `)$`)
	r.irregularSingular = regexp.MustCompile(`(?i)(.*?(?:\b|_))(` + strings.Join(plurals, "|") + `)$`)
	r.irregularSingularUpper = regexp.MustCompile(`(.*?(?:\b|[a-z]))(` + strings.Join(pluralsUpper, "|") + `)$`)
}

// deriveUninflected builds CakePHP's `/^(a|b|...)$/i` from the uninflected
// patterns.
func (r *inflectionRules) deriveUninflected() error {
	if len(r.uninflected) == 0 {
		r.uninflectedRe = nil
		return nil
	}
	re, err := regexp.Compile(`(?i)^(` + strings.Join(r.uninflected, "|") + `)$`)
	if err != nil {
		return fmt.Errorf("utility: invalid uninflected pattern: %w", err)
	}
	r.uninflectedRe = re
	return nil
}

// irregularMatch returns the prefix and the irregular word ending word, or
// ok false.
func irregularMatch(re, upper *regexp.Regexp, word string) (prefix, found string, ok bool) {
	if re == nil {
		return "", "", false
	}
	m := re.FindStringSubmatch(word)
	if m == nil {
		m = upper.FindStringSubmatch(word)
	}
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

func (r *inflectionRules) pluralize(word string) string {
	if prefix, found, ok := irregularMatch(r.irregularPlural, r.irregularPluralUpper, word); ok {
		return prefix + firstByte(found) + afterFirstByte(r.pluralOf[lowerASCII(found)])
	}
	if r.uninflectedRe != nil && r.uninflectedRe.MatchString(word) {
		return word
	}
	return applyRules(r.plural, word)
}

func (r *inflectionRules) singularize(word string) string {
	if prefix, found, ok := irregularMatch(r.irregularSingular, r.irregularSingularUpper, word); ok {
		return prefix + firstByte(found) + afterFirstByte(r.singularOf[lowerASCII(found)])
	}
	if r.uninflectedRe != nil && r.uninflectedRe.MatchString(word) {
		return word
	}
	return applyRules(r.singular, word)
}

// applyRules replaces every match of the first rule that matches word, as
// CakePHP's preg_match / preg_replace loop does; with no match the word is
// returned as it is.
func applyRules(rules []compiledRule, word string) string {
	for _, rule := range rules {
		if rule.re.MatchString(word) {
			return rule.re.ReplaceAllString(word, rule.replacement)
		}
	}
	return word
}

// firstByte is PHP's substr($s, 0, 1).
func firstByte(s string) string {
	if s == "" {
		return ""
	}
	return s[:1]
}

// afterFirstByte is PHP's substr($s, 1).
func afterFirstByte(s string) string {
	if s == "" {
		return ""
	}
	return s[1:]
}

// upperFirstASCII is PHP's ucfirst: the first byte, if an ASCII letter, is
// upper-cased.
func upperFirstASCII(s string) string {
	if s != "" && s[0] >= 'a' && s[0] <= 'z' {
		return string(s[0]-'a'+'A') + s[1:]
	}
	return s
}

// lowerASCII is PHP's strtolower, which lower-cases ASCII letters only.
func lowerASCII(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if b[j] >= 'A' && b[j] <= 'Z' {
					b[j] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}
