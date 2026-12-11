package database

import (
	"regexp"
	"strconv"
	"strings"
)

// DriverFeature is a database feature whose availability depends on the
// driver and, for some, on the server's version (CakePHP's
// DriverFeatureEnum). Ask with Connection.Supports, or Driver.Supports
// with a version from Connection.ServerVersion.
type DriverFeature string

// The features a driver can be asked about. The values are CakePHP's.
const (
	FeatureCTE                                 DriverFeature = "cte"
	FeatureDisableConstraintWithoutTransaction DriverFeature = "disable-constraint-without-transaction"
	FeatureJSON                                DriverFeature = "json"
	FeatureSavePoint                           DriverFeature = "savepoint"
	FeatureTruncateWithConstraints             DriverFeature = "truncate-with-constraints"
	FeatureWindow                              DriverFeature = "window"
	FeatureIntersect                           DriverFeature = "intersect"
	FeatureIntersectAll                        DriverFeature = "intersect-all"
	FeatureExcept                              DriverFeature = "except"
	FeatureExceptAll                           DriverFeature = "except-all"
	FeatureSetOperationsOrderBy                DriverFeature = "set-operations-order-by"
	FeatureOptimizerHintComment                DriverFeature = "optimizer-hint-comment"
	FeatureCheckConstraints                    DriverFeature = "check-constraints"
	FeatureStringAgg                           DriverFeature = "string-agg"
	FeatureGroupConcat                         DriverFeature = "group-concat"
)

// sqliteFeatureVersions are the SQLite versions that brought the
// version-dependent features.
var sqliteFeatureVersions = map[DriverFeature]string{
	FeatureCTE:       "3.8.3",
	FeatureStringAgg: "3.44.0",
	FeatureWindow:    "3.28.0",
}

// Supports implements Driver. CTEs, STRING_AGG and window functions depend
// on the SQLite version; SQLite has no JSON type, no INTERSECT ALL or
// EXCEPT ALL, and no ORDER BY inside a set operation's queries.
func (d *Sqlite) Supports(feature DriverFeature, version string) bool {
	switch feature {
	case FeatureDisableConstraintWithoutTransaction, FeatureSavePoint, FeatureTruncateWithConstraints,
		FeatureGroupConcat, FeatureIntersect, FeatureExcept, FeatureCheckConstraints:
		return true
	case FeatureCTE, FeatureStringAgg, FeatureWindow:
		return CompareVersions(version, sqliteFeatureVersions[feature]) >= 0
	}
	return false
}

// VersionQuery implements Driver.
func (d *Sqlite) VersionQuery() string { return "SELECT sqlite_version()" }

// NormalizeVersion implements Driver: SQLite's version is used as it is.
func (d *Sqlite) NormalizeVersion(raw string) string { return raw }

// mysqlFeatureVersions are the MySQL and MariaDB versions that brought the
// version-dependent features. MySQL has no STRING_AGG.
var mysqlFeatureVersions = map[bool]map[DriverFeature]string{
	false: {
		FeatureJSON: "5.7.0", FeatureCTE: "8.0.0", FeatureWindow: "8.0.0",
		FeatureStringAgg: "99.0.0", FeatureIntersect: "8.0.31", FeatureIntersectAll: "8.0.31",
		FeatureExcept: "8.0.31", FeatureExceptAll: "8.0.31", FeatureCheckConstraints: "8.0.16",
	},
	true: {
		FeatureJSON: "10.2.7", FeatureCTE: "10.2.1", FeatureWindow: "10.2.0",
		FeatureStringAgg: "99.0.0", FeatureIntersect: "10.3.0", FeatureIntersectAll: "10.5.0",
		FeatureExcept: "10.3.0", FeatureExceptAll: "10.5.0", FeatureCheckConstraints: "10.2.1",
	},
}

// Supports implements Driver. Most features depend on the server's
// version, which also tells MySQL from MariaDB (IsMariadb).
func (d *Mysql) Supports(feature DriverFeature, version string) bool {
	switch feature {
	case FeatureDisableConstraintWithoutTransaction, FeatureSavePoint, FeatureGroupConcat,
		FeatureSetOperationsOrderBy, FeatureOptimizerHintComment:
		return true
	case FeatureTruncateWithConstraints:
		return false
	}
	version = d.NormalizeVersion(version)
	minimum, ok := mysqlFeatureVersions[d.IsMariadb(version)][feature]
	return ok && CompareVersions(version, minimum) >= 0
}

// VersionQuery implements Driver.
func (d *Mysql) VersionQuery() string { return "SELECT VERSION()" }

// mariadbVersion finds MariaDB's version in what the server reports, with
// the "5.5.5-" prefix older MariaDB servers send and the suffix after a
// colon dropped.
var mariadbVersion = regexp.MustCompile(`^(?:5\.5\.5-)?(\d+\.\d+\.\d+.*-MariaDB[^:]*)`)

// NormalizeVersion implements Driver: a MariaDB server's version loses the
// "5.5.5-" compatibility prefix and the part after a colon
// ("5.5.5-10.4.13-MariaDB-1:10.4.13+maria~focal" is "10.4.13-MariaDB-1").
func (d *Mysql) NormalizeVersion(raw string) string {
	if m := mariadbVersion.FindStringSubmatch(raw); m != nil {
		return m[1]
	}
	return raw
}

// IsMariadb reports whether a server version (from
// Connection.ServerVersion) is MariaDB's.
func (d *Mysql) IsMariadb(version string) bool {
	return mariadbVersion.MatchString(version)
}

// Supports implements Driver. PostgreSQL has every feature but
// GROUP_CONCAT and disabling constraints outside a transaction, in every
// version gocake connects to. It reads optimizer hints through the
// pg_hint_plan extension, and ignores them as comments without it.
func (d *Postgres) Supports(feature DriverFeature, _ string) bool {
	switch feature {
	case FeatureCTE, FeatureJSON, FeatureSavePoint, FeatureTruncateWithConstraints, FeatureWindow,
		FeatureStringAgg, FeatureIntersect, FeatureIntersectAll, FeatureExcept, FeatureExceptAll,
		FeatureSetOperationsOrderBy, FeatureOptimizerHintComment, FeatureCheckConstraints:
		return true
	}
	return false
}

// VersionQuery implements Driver: the server_version setting, which is
// what libpq (and so PDO) reports.
func (d *Postgres) VersionQuery() string { return "SHOW server_version" }

// NormalizeVersion implements Driver: PostgreSQL's version is used as it is.
func (d *Postgres) NormalizeVersion(raw string) string { return raw }

// CompareVersions compares two version strings as PHP's version_compare
// does, returning -1, 0 or 1. Each is cut into parts at dots, at '-', '_'
// and '+', at other characters that are not letters or digits, and where
// digits meet letters; numbers compare as numbers; words rank "dev" <
// "alpha"/"a" < "beta"/"b" < "RC"/"rc" < a number < "pl"/"p", and any
// other word below "dev". When one version has more parts, a number
// there makes it the greater and a word is ranked against a number.
func CompareVersions(a, b string) int {
	if a == "" || b == "" {
		switch {
		case a == b:
			return 0
		case a != "":
			return 1
		}
		return -1
	}
	return compareVersionLists(canonicalVersion(a), canonicalVersion(b))
}

// compareVersionLists is CompareVersions on versions already cut into
// parts. Left-over parts starting with a word are ranked against a number,
// as PHP compares them with "#N#".
func compareVersionLists(pa, pb []string) int {
	n := 0
	for ; n < len(pa) && n < len(pb); n++ {
		if c := compareVersionParts(pa[n], pb[n]); c != 0 {
			return c
		}
	}
	switch {
	case len(pa) > n:
		if isDigit(pa[n][0]) {
			return 1
		}
		return compareVersionLists(pa[n:], []string{"#N"})
	case len(pb) > n:
		if isDigit(pb[n][0]) {
			return -1
		}
		return compareVersionLists([]string{"#N"}, pb[n:])
	}
	return 0
}

// compareVersionParts compares one part of each version.
func compareVersionParts(a, b string) int {
	digitA, digitB := a != "" && isDigit(a[0]), b != "" && isDigit(b[0])
	switch {
	case digitA && digitB:
		x, _ := strconv.ParseInt(a, 10, 64)
		y, _ := strconv.ParseInt(b, 10, 64)
		return sign(x - y)
	case digitA:
		return compareVersionForms("#N", b)
	case digitB:
		return compareVersionForms(a, "#N")
	}
	return compareVersionForms(a, b)
}

// versionForms ranks the words of a version; a word is ranked by the first
// form it starts with, -6 when none.
var versionForms = []struct {
	name  string
	order int
}{
	{"dev", 0}, {"alpha", 1}, {"a", 1}, {"beta", 2}, {"b", 2},
	{"RC", 3}, {"rc", 3}, {"#", 4}, {"pl", 5}, {"p", 5},
}

func compareVersionForms(a, b string) int {
	rank := func(s string) int {
		for _, f := range versionForms {
			if strings.HasPrefix(s, f.name) {
				return f.order
			}
		}
		return -6
	}
	return sign(int64(rank(a) - rank(b)))
}

// canonicalVersion cuts a version into its parts as PHP's
// php_canonicalize_version and the loop of php_version_compare do.
func canonicalVersion(v string) []string {
	var buf strings.Builder
	buf.WriteByte(v[0])
	last := v[0]
	sep := func() {
		s := buf.String()
		if s[len(s)-1] != '.' {
			buf.WriteByte('.')
		}
	}
	for i := 1; i < len(v); i++ {
		c := v[i]
		switch {
		case c == '-' || c == '_' || c == '+':
			sep()
		case (isNotDigit(last) && isDigit(c)) || (isDigit(last) && isNotDigit(c)):
			sep()
			buf.WriteByte(c)
		case !isAlnum(c):
			sep()
		default:
			buf.WriteByte(c)
		}
		last = c
	}
	parts := strings.Split(buf.String(), ".")
	out := parts[:0]
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return []string{""}
	}
	return out
}

func isDigit(c byte) bool    { return c >= '0' && c <= '9' }
func isNotDigit(c byte) bool { return !isDigit(c) && c != '.' }
func isAlnum(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func sign(n int64) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}
