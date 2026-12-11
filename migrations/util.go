package migrations

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/utility"
)

// DateFormat is the 14-digit UTC timestamp layout of migration versions
// (PHP's Util::DATE_FORMAT).
const DateFormat = "20060102150405"

var (
	migrationFilePattern       = regexp.MustCompile(`(?i)^\d+_([a-z][a-z\d]*(?:_[a-z\d]+)*)\.(?:php|go)$`)
	migrationFileNoNamePattern = regexp.MustCompile(`^[0-9]{14}\.(?:php|go)$`)
	seedFilePattern            = regexp.MustCompile(`(?i)^([a-z][a-z\d]*)\.(?:php|go)$`)
	leadingDigitsPattern       = regexp.MustCompile(`^[0-9]+`)
	camelSplitPattern          = regexp.MustCompile(`\d+|[A-Z]`)
)

// CurrentTimestamp returns the current UTC timestamp in YYYYMMDDHHIISS
// format, optionally shifted by offsetSeconds.
func CurrentTimestamp(offsetSeconds ...int) string {
	t := time.Now().UTC()
	if len(offsetSeconds) > 0 && offsetSeconds[0] != 0 {
		t = t.Add(time.Duration(offsetSeconds[0]) * time.Second)
	}
	return t.Format(DateFormat)
}

// VersionFromFileName extracts the leading integer migration version from
// fileName, returning an error when absent or zero.
func VersionFromFileName(fileName string) (int64, error) {
	base := filepath.Base(fileName)
	m := leadingDigitsPattern.FindString(base)
	if m == "" {
		return 0, fmt.Errorf("%w: cannot get a valid version from filename `%s`", ErrInvalidArgument, fileName)
	}
	v, err := strconv.ParseInt(m, 10, 64)
	if err != nil || v == 0 {
		return 0, fmt.Errorf("%w: cannot get a valid version from filename `%s`", ErrInvalidArgument, fileName)
	}
	return v, nil
}

// MapClassNameToFileName converts a CamelCase migration name (such as
// "CreateUserTable" or "LimitResourceNamesTo30Chars") to a timestamped file
// name.
func MapClassNameToFileName(className string) string {
	return MapClassNameToFileNameAt(className, CurrentTimestamp())
}

// MapClassNameToFileNameAt converts className to a migration file name with
// the given timestamp prefix.
func MapClassNameToFileNameAt(className, timestamp string) string {
	snake := camelSplitPattern.ReplaceAllStringFunc(className, func(s string) string {
		return "_" + strings.ToLower(s)
	})
	return timestamp + snake + ".php"
}

// MapFileNameToClassName converts a migration file name such as
// "20240101000000_create_user_table.php" (or ".go") to "CreateUserTable",
// or "20240101000000.php" to "V20240101000000".
func MapFileNameToClassName(fileName string) string {
	base := filepath.Base(fileName)
	if m := migrationFilePattern.FindStringSubmatch(base); m != nil {
		return utility.Camelize(m[1], "_")
	}
	if migrationFileNoNamePattern.MatchString(base) {
		ext := filepath.Ext(base)
		return "V" + strings.TrimSuffix(base, ext)
	}
	return utility.Camelize(base, "_")
}

// IsValidMigrationFileName reports whether fileName matches the migration
// file naming convention.
func IsValidMigrationFileName(fileName string) bool {
	base := filepath.Base(fileName)
	return migrationFilePattern.MatchString(base) || migrationFileNoNamePattern.MatchString(base)
}

// IsValidSeedFileName reports whether fileName matches the seed file naming
// convention.
func IsValidSeedFileName(fileName string) bool {
	return seedFilePattern.MatchString(filepath.Base(fileName))
}

// GlobPath expands pattern including brace expressions like `{a,b}` (PHP's
// Util::glob with GLOB_BRACE).
func GlobPath(pattern string) ([]string, error) {
	expanded := expandBraces(pattern)
	var out []string
	for _, p := range expanded {
		matches, err := filepath.Glob(p)
		if err != nil {
			return nil, err
		}
		out = append(out, matches...)
	}
	return out, nil
}

// GlobAll expands every pattern in patterns with GlobPath.
func GlobAll(patterns []string) ([]string, error) {
	var out []string
	for _, p := range patterns {
		matches, err := GlobPath(p)
		if err != nil {
			return nil, err
		}
		out = append(out, matches...)
	}
	return out, nil
}

func expandBraces(pattern string) []string {
	open := strings.IndexByte(pattern, '{')
	if open < 0 {
		return []string{pattern}
	}
	depth := 0
	closeIdx := -1
	var parts []string
	start := open + 1
	for i := open; i < len(pattern); i++ {
		switch pattern[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				parts = append(parts, pattern[start:i])
				closeIdx = i
			}
		case ',':
			if depth == 1 {
				parts = append(parts, pattern[start:i])
				start = i + 1
			}
		}
		if closeIdx >= 0 {
			break
		}
	}
	if closeIdx < 0 {
		return []string{pattern}
	}
	prefix, suffix := pattern[:open], pattern[closeIdx+1:]
	var out []string
	for _, part := range parts {
		for _, rest := range expandBraces(part + suffix) {
			out = append(out, prefix+rest)
		}
	}
	return out
}

// MigrationFiles returns unique migration files (*.php and *.go) across
// paths (PHP's Util::getFiles).
func MigrationFiles(paths ...string) ([]string, error) {
	var patterns []string
	for _, p := range paths {
		patterns = append(patterns, filepath.Join(p, "*.php"), filepath.Join(p, "*.go"))
	}
	matches, err := GlobAll(patterns)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	for _, f := range matches {
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	slices.Sort(out)
	return out, nil
}

// ExistingMigrationClassNames returns the migration class names found in
// dir (PHP's Util::getExistingMigrationClassNames). Returns nil when dir
// does not exist or is not a directory.
func ExistingMigrationClassNames(dir string) ([]string, error) {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return nil, nil
	}
	files, err := MigrationFiles(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, f := range files {
		base := filepath.Base(f)
		if migrationFilePattern.MatchString(base) {
			names = append(names, MapFileNameToClassName(base))
		}
	}
	return names, nil
}

// SchemaTableNameForPlugin returns the schema log table name for plugin
// ("phinxlog" when empty, "<underscored_plugin>_phinxlog" otherwise).
func SchemaTableNameForPlugin(plugin string) string {
	if plugin == "" {
		return DefaultSchemaTable
	}
	prefix := utility.Underscore(plugin) + "_"
	r := strings.NewReplacer(`\`, "_", "/", "_", ".", "_")
	return r.Replace(prefix) + DefaultSchemaTable
}
