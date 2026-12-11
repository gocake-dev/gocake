package migrations

// Literal is SQL that is written into a statement as it is, never quoted:
// a column default such as Literal("CURRENT_TIMESTAMP"), a default that
// SQLite reported as an expression (`(2) + (2)`, a blob `x'ff'`), or a
// value of an inserted Row. It ports the plugin's Db\Literal and
// Db\Expression, which gocake does not tell apart (both are SQL written
// as it is); PHP's Literal::from(s) and Expression::from(s) are the
// conversion Literal(s).
type Literal string

// String returns the SQL.
func (l Literal) String() string { return string(l) }
