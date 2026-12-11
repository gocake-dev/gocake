package migrations

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// ExecuteActions implements Adapter. Index changes are statements of their
// own; column changes copy the table (the plugin's create-copy-drop
// strategy). The steps of one call run in one transaction (joining the
// caller's): it keeps them on one pooled connection and leaves no
// half-copied table behind when a step fails. A transaction of its own
// suspends foreign key enforcement (Transactional); copying a table
// inside a caller's transaction that enforces them is refused with
// ErrForeignKeysEnforced.
func (a *SqliteAdapter) ExecuteActions(ctx context.Context, table *TableDef, actions []Action) error {
	return a.Transactional(ctx, func(ctx context.Context) error {
		return executeActions(ctx, a, table, actions)
	})
}

func (a *SqliteAdapter) instructions(ctx context.Context, table *TableDef, action Action) (alterInstructions, error) {
	switch action.Kind {
	case ActionAddIndex:
		return alterInstructions{post: sqlSteps(a.addIndexSQL(table, action.Index))}, nil
	case ActionDropIndex:
		if action.Index.Name() != "" {
			return a.dropIndexByNameInstructions(ctx, table.Name(), action.Index.Name())
		}
		return a.dropIndexByColumnsInstructions(ctx, table.Name(), action.Index.Columns())
	case ActionAddColumn:
		return a.addColumnInstructions(ctx, table.Name(), action.Column)
	case ActionChangeColumn:
		return a.changeColumnInstructions(ctx, table.Name(), action.ColumnName, action.Column)
	case ActionRenameColumn:
		return a.renameColumnInstructions(ctx, table.Name(), action.Column.Name(), action.NewName)
	case ActionRemoveColumn:
		return a.dropColumnInstructions(ctx, table.Name(), action.Column.Name())
	case ActionAddForeignKey:
		return a.addForeignKeyInstructions(ctx, table.Name(), action.ForeignKey)
	case ActionDropForeignKey:
		if action.ForeignKey.Name() != "" {
			return alterInstructions{}, fmt.Errorf("%w: cannot drop foreign key %q", ErrNamedConstraint, action.ForeignKey.Name())
		}
		return a.dropForeignKeyByColumnsInstructions(ctx, table.Name(), action.ForeignKey.Columns())
	case ActionChangePrimaryKey:
		return a.changePrimaryKeyInstructions(ctx, table.Name(), action.PrimaryKey)
	case ActionRenameTable:
		a.updateCreatedTableName(a.QuoteTableName(table.Name()), a.QuoteTableName(action.NewName))
		return alterInstructions{post: sqlSteps(fmt.Sprintf("ALTER TABLE %s RENAME TO %s", a.QuoteTableName(table.Name()), a.QuoteTableName(action.NewName)))}, nil
	case ActionChangeComment:
		return alterInstructions{}, fmt.Errorf("%w: SQLite does not have table comments", errors.ErrUnsupported)
	}
	return alterInstructions{}, unknownAction(action)
}

// schemaPrefix is the quoted schema of a qualified table name and a dot, or
// "" for a bare name.
func (a *SqliteAdapter) schemaPrefix(table string) string {
	if dot := strings.IndexByte(table, '.'); dot >= 0 {
		return a.QuoteColumnName(table[:dot]) + "."
	}
	return ""
}

// dropIndexByColumnsInstructions drops every index on exactly columns
// (compared case-insensitively), except the primary key and the indexes
// SQLite made for UNIQUE constraints. None matching drops nothing.
func (a *SqliteAdapter) dropIndexByColumnsInstructions(ctx context.Context, table string, columns []string) (alterInstructions, error) {
	indexes, err := a.dialect.DescribeIndexes(ctx, table)
	if err != nil {
		return alterInstructions{}, err
	}
	var ins alterInstructions
	for _, index := range indexes {
		if !slices.EqualFunc(index.Columns, columns, strings.EqualFold) || index.Name == "primary" || strings.HasPrefix(index.Name, "sqlite_autoindex_") {
			continue
		}
		ins.post = append(ins.post, sqlSteps("DROP INDEX "+a.schemaPrefix(table)+a.QuoteColumnName(index.Name))...)
	}
	return ins, nil
}

// dropIndexByNameInstructions drops the index name (compared
// case-insensitively) when the table has it.
func (a *SqliteAdapter) dropIndexByNameInstructions(ctx context.Context, table, name string) (alterInstructions, error) {
	indexes, err := a.dialect.DescribeIndexes(ctx, table)
	if err != nil {
		return alterInstructions{}, err
	}
	for _, index := range indexes {
		if strings.EqualFold(index.Name, name) {
			return alterInstructions{post: sqlSteps("DROP INDEX " + a.schemaPrefix(table) + a.QuoteColumnName(strings.ToLower(name)))}, nil
		}
	}
	return alterInstructions{}, nil
}

// bufferedIndex is an index of a table being copied, kept to be created
// again on the new table.
type bufferedIndex struct {
	sql            string
	columns        []string // lower-cased; "" for an expression
	hasExpressions bool
}

// step appends a post step that is a function of the shared state.
func (i *alterInstructions) step(run func(ctx context.Context, st *alterState) error) {
	i.post = append(i.post, postStep{run: run})
}

// addColumnInstructions writes the new column's definition after the last
// column of the table's CREATE statement (anchoring on the last column
// avoids parsing the table constraints that may follow it).
func (a *SqliteAdapter) addColumnInstructions(ctx context.Context, table string, column *Column) (alterInstructions, error) {
	if a.IsDryRunEnabled() {
		def, err := a.dialect.ColumnDefinitionSQL(schemaColumn(column))
		if err != nil {
			return alterInstructions{}, err
		}
		return alterInstructions{post: sqlSteps("ALTER TABLE " + a.QuoteTableName(table) + " ADD COLUMN " + def)}, nil
	}
	ins := a.beginAlterByCopyTable(table)
	ins.step(func(ctx context.Context, st *alterState) error {
		columns, err := a.dialect.DescribeColumns(ctx, table)
		if err != nil {
			return err
		}
		if len(columns) == 0 {
			// The plugin returns here and fails later on the empty copy.
			return fmt.Errorf("%w: table %q does not exist", ErrInvalidArgument, table)
		}
		pattern := regexp.MustCompile(`(` + regexp.QuoteMeta(a.QuoteColumnName(columns[len(columns)-1].Name)) +
			`(?:/\*.*?\*/|\([^)]+\)|'[^']*?'|[^,])+)([,)])`)
		def, err := a.dialect.ColumnDefinitionSQL(schemaColumn(column))
		if err != nil {
			return err
		}
		_, err = a.conn.Execute(ctx, replaceFirst(pattern, st.createSQL, func(m []string) string {
			return m[1] + ", " + def + m[2]
		}))
		return err
	})
	ins.step(func(ctx context.Context, st *alterState) error {
		return a.calculateNewTableColumns(ctx, st, table, "", "")
	})
	return a.endAlterByCopyTable(ctx, ins, table, "", "", true)
}

// renameColumnInstructions renames the quoted column name in the CREATE
// statement (renameColumnInCreateSQL), and in the indexes on the column.
func (a *SqliteAdapter) renameColumnInstructions(ctx context.Context, table, column, newName string) (alterInstructions, error) {
	ins := a.beginAlterByCopyTable(table)
	ins.step(func(ctx context.Context, st *alterState) error {
		sql := renameColumnInCreateSQL(st.createSQL, table, a.QuoteColumnName(column), a.QuoteColumnName(newName))
		_, err := a.conn.Execute(ctx, sql)
		return err
	})
	ins.step(func(ctx context.Context, st *alterState) error {
		return a.calculateNewTableColumns(ctx, st, table, column, newName)
	})
	return a.endAlterByCopyTable(ctx, ins, table, column, newName, true)
}

// changeColumnInstructions replaces the column's definition in the CREATE
// statement. Indexes are created again as they were, so changing the name
// of an indexed column fails (as in the plugin; RenameColumn renames).
func (a *SqliteAdapter) changeColumnInstructions(ctx context.Context, table, column string, newColumn *Column) (alterInstructions, error) {
	ins := a.beginAlterByCopyTable(table)
	ins.step(func(ctx context.Context, st *alterState) error {
		pattern := regexp.MustCompile(regexp.QuoteMeta(a.QuoteColumnName(column)) +
			`(?:/\*.*?\*/|\([^)]+\)|'[^']*?'|[^,])+([,)])`)
		def, err := a.dialect.ColumnDefinitionSQL(schemaColumn(newColumn))
		if err != nil {
			return err
		}
		_, err = a.conn.Execute(ctx, replaceFirst(pattern, st.createSQL, func(m []string) string {
			return def + m[1]
		}))
		return err
	})
	ins.step(func(ctx context.Context, st *alterState) error {
		return a.calculateNewTableColumns(ctx, st, table, column, newColumn.Name())
	})
	return a.endAlterByCopyTable(ctx, ins, table, "", "", true)
}

// dropColumnInstructions cuts the column's definition out of the CREATE
// statement and drops the indexes on the column.
func (a *SqliteAdapter) dropColumnInstructions(ctx context.Context, table, column string) (alterInstructions, error) {
	ins := a.beginAlterByCopyTable(table)
	ins.step(func(ctx context.Context, st *alterState) error {
		return a.calculateNewTableColumns(ctx, st, table, column, "")
	})
	ins.step(func(ctx context.Context, st *alterState) error {
		sql := removeColumnDefinition(st.createSQL, a.QuoteColumnName(column))
		if strings.HasSuffix(sql, ", ") {
			sql = sql[:len(sql)-2] + ")"
		}
		_, err := a.conn.Execute(ctx, sql)
		return err
	})
	return a.endAlterByCopyTable(ctx, ins, table, column, "", true)
}

// replaceFirst replaces the first match of pattern in s by what repl makes
// of its submatches (an unmatched group is "").
func replaceFirst(pattern *regexp.Regexp, s string, repl func(m []string) string) string {
	return replaceMatches(pattern, s, s, 1, repl)
}

// replaceFirstOutsideStrings is replaceFirst for a match that starts and
// ends outside the string literals of s (see maskSQLStrings); the
// submatches are s's own text.
func replaceFirstOutsideStrings(pattern *regexp.Regexp, s string, repl func(m []string) string) string {
	return replaceMatches(pattern, s, maskSQLStrings(s), 1, repl)
}

// replaceAll is replaceFirst for every match.
func replaceAll(pattern *regexp.Regexp, s string, repl func(m []string) string) string {
	return replaceMatches(pattern, s, s, -1, repl)
}

// replaceMatches replaces up to n matches of pattern in search, a text of
// s's length, taking the submatches and the rest from s.
func replaceMatches(pattern *regexp.Regexp, s, search string, n int, repl func(m []string) string) string {
	var b strings.Builder
	at := 0
	for _, loc := range pattern.FindAllStringSubmatchIndex(search, n) {
		m := make([]string, len(loc)/2)
		for i := range m {
			if loc[2*i] >= 0 {
				m[i] = s[loc[2*i]:loc[2*i+1]]
			}
		}
		b.WriteString(s[at:loc[0]])
		b.WriteString(repl(m))
		at = loc[1]
	}
	b.WriteString(s[at:])
	return b.String()
}

// maskSQLStrings returns sql with every byte inside a single-quoted string
// literal (between its quotes, a doubled quote included) replaced by NUL,
// so that the plugin's patterns over a CREATE statement, which do not know
// about literals, neither match nor stop inside a default such as
// 'no PRIMARY KEY, here'. The result has sql's length and its quotes, and
// identifiers quoted with ", ` or [] are left as they are.
func maskSQLStrings(sql string) string {
	b := []byte(sql)
	for i := 0; i < len(b); i++ {
		switch b[i] {
		case '"', '`', '[':
			closing := b[i]
			if closing == '[' {
				closing = ']'
			}
			end := strings.IndexByte(sql[i+1:], closing)
			if end < 0 {
				return string(b)
			}
			i += end + 1
		case '\'':
			for i++; i < len(b); i++ {
				if b[i] == '\'' {
					if i+1 < len(b) && b[i+1] == '\'' {
						b[i], b[i+1] = 0, 0
						i++
						continue
					}
					break
				}
				b[i] = 0
			}
		}
	}
	return string(b)
}

// removeColumnDefinition removes every match of the plugin's
// /<quoted>\s\w+.*(,\s(?!')|\)$)/U from sql: the quoted column name, a
// space, a word, then as little as possible up to a comma and a space not
// followed by a quote, or up to a closing parenthesis that ends the
// statement. (RE2 has no lookahead, hence the hand-written matcher.)
func removeColumnDefinition(sql, quoted string) string {
	// Matching runs on the text with its string literals masked, so a
	// default holding the name, or a comma and a space, is no boundary.
	masked := maskSQLStrings(sql)
	var b strings.Builder
	at := 0
	for {
		i := strings.Index(masked[at:], quoted)
		if i < 0 {
			break
		}
		start := at + i
		end, ok := columnDefinitionEnd(masked, start+len(quoted))
		if !ok {
			b.WriteString(sql[at : start+1])
			at = start + 1
			continue
		}
		b.WriteString(sql[at:start])
		at = end
	}
	b.WriteString(sql[at:])
	return b.String()
}

func columnDefinitionEnd(s string, p int) (int, bool) {
	if p+1 >= len(s) || !isPCRESpace(s[p]) || !isWordByte(s[p+1]) {
		return 0, false
	}
	for k := p + 2; k < len(s); k++ {
		if s[k] == ',' && k+1 < len(s) && isPCRESpace(s[k+1]) && (k+2 >= len(s) || s[k+2] != '\'') {
			return k + 2, true
		}
		// PCRE's $ (without D) also matches before a final newline.
		if s[k] == ')' && (k+1 == len(s) || (k+2 == len(s) && s[k+1] == '\n')) {
			return k + 1, true
		}
		if s[k] == '\n' {
			return 0, false
		}
	}
	return 0, false
}

func isPCRESpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

func isWordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// possiblyQuoted is an alternation of the ways a CREATE statement may
// write an identifier.
func possiblyQuoted(name string) string {
	q := regexp.QuoteMeta(name)
	return `"` + q + `"|` + "`" + q + "`" + `|\[` + q + `\]|` + q
}

// declaringSQL is the table's CREATE statement with every column name
// quoted the adapter's way and the table name in backquotes.
func (a *SqliteAdapter) declaringSQL(ctx context.Context, table string) (string, error) {
	rows, err := fetchAll(ctx, a.conn, `SELECT tbl_name, sql FROM sqlite_master WHERE "type" = 'table'`)
	if err != nil {
		return "", err
	}
	createSQL := ""
	for _, row := range rows {
		if row["tbl_name"].String == table {
			createSQL = row["sql"].String
		}
	}
	columns, err := a.dialect.DescribeColumns(ctx, table)
	if err != nil {
		return "", err
	}
	for _, c := range columns {
		pattern := regexp.MustCompile(`(?i)([(,]+?\s*?)(` + possiblyQuoted(c.Name) + `)(\s)`)
		quoted := a.QuoteColumnName(c.Name)
		createSQL = replaceAll(pattern, createSQL, func(m []string) string {
			return m[1] + quoted + m[3]
		})
	}
	tablePattern := regexp.MustCompile(`(?i)^(CREATE TABLE)\s*?(` + possiblyQuoted(table) + `)\s*?(\()`)
	return replaceFirst(tablePattern, createSQL, func(m []string) string {
		return m[1] + " `" + table + "` " + m[3]
	}), nil
}

var createTableHead = regexp.MustCompile(`(?i)^CREATE TABLE .*? \(`)

// beginAlterByCopyTable starts the create-copy-drop alter: the state gets
// the CREATE statement of the table, renamed to tmp_<table>.
func (a *SqliteAdapter) beginAlterByCopyTable(table string) alterInstructions {
	var ins alterInstructions
	ins.step(func(ctx context.Context, st *alterState) error {
		tmp := "tmp_" + table
		createSQL, err := a.declaringSQL(ctx, table)
		if err != nil {
			return err
		}
		createSQL = createTableHead.ReplaceAllString(createSQL, "")
		st.createSQL = "CREATE TABLE " + a.QuoteTableName(tmp) + " (" + createSQL
		st.tmpTableName = tmp
		return nil
	})
	return ins
}

// calculateNewTableColumns sets the columns the data is copied from and
// to. Unless column is "", it (compared exactly) is written as newName, or
// left out when newName is "", and must exist.
func (a *SqliteAdapter) calculateNewTableColumns(ctx context.Context, st *alterState, table, column, newName string) error {
	columns, err := a.dialect.DescribeColumns(ctx, table)
	if err != nil {
		return err
	}
	st.selectColumns, st.writeColumns = nil, nil
	found := false
	for _, c := range columns {
		selectName, writeName := c.Name, c.Name
		if column != "" && c.Name == column {
			found = true
			writeName = newName
			if newName == "" {
				selectName = ""
			}
		}
		if selectName != "" {
			st.selectColumns = append(st.selectColumns, a.QuoteColumnName(selectName))
		}
		if writeName != "" {
			st.writeColumns = append(st.writeColumns, a.QuoteColumnName(writeName))
		}
	}
	if column != "" && !found {
		return fmt.Errorf("%w: the specified column doesn't exist: %s", ErrInvalidArgument, column)
	}
	return nil
}

// endAlterByCopyTable finishes the create-copy-drop alter: it keeps the
// table's indexes and triggers (renaming a renamed column in, or dropping,
// the indexes on renamedOrRemoved), copies the data, drops the old table,
// renames the copy and creates the indexes and triggers again. With
// foreign keys enforced it turns them off around the copy and checks them
// afterwards; validate false leaves the check of the table and its children
// to the whole-database check before commit (a dropped primary key leaves
// the children's references without a key until the next step adds one).
func (a *SqliteAdapter) endAlterByCopyTable(ctx context.Context, ins alterInstructions, table, renamedOrRemoved, newName string, validate bool) (alterInstructions, error) {
	a.bufferIndicesAndTriggers(&ins, table)
	if renamedOrRemoved != "" {
		if newName != "" {
			a.updateIndicesForRenamedColumn(&ins, renamedOrRemoved, newName)
		} else {
			filterIndicesForRemovedColumn(&ins, renamedOrRemoved)
		}
	}
	enforced, err := a.foreignKeysEnforced(ctx)
	if err != nil {
		return alterInstructions{}, err
	}
	if enforced {
		children, err := a.referencingTables(ctx, table)
		if err != nil {
			return alterInstructions{}, err
		}
		if len(children) > 0 {
			return alterInstructions{}, fmt.Errorf("alter table %q: %w", table, ErrForeignKeysEnforced)
		}
	}
	a.copyAndDropTmpTable(&ins, table)
	ins.step(func(ctx context.Context, st *alterState) error {
		for _, index := range st.indices {
			if _, err := a.conn.Execute(ctx, index.sql); err != nil {
				return err
			}
		}
		for _, trigger := range st.triggers {
			if _, err := a.conn.Execute(ctx, trigger); err != nil {
				return err
			}
		}
		return nil
	})
	if suspended, _ := ctx.Value(fkSuspendedKey{a}).(bool); suspended && validate {
		ins.step(func(ctx context.Context, _ *alterState) error { return a.validateForeignKeys(ctx, table) })
	}
	return ins, nil
}

// bufferIndicesAndTriggers keeps the CREATE statements of the table's
// indexes and triggers (not the ones SQLite makes itself).
func (a *SqliteAdapter) bufferIndicesAndTriggers(ins *alterInstructions, table string) {
	ins.step(func(ctx context.Context, st *alterState) error {
		st.indices, st.triggers = nil, nil
		rows, err := fetchAll(ctx, a.conn, `SELECT "type", name, sql FROM sqlite_master
			WHERE ("type" = 'index' OR "type" = 'trigger') AND tbl_name = ? AND sql IS NOT NULL`, table)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row["type"].String == "trigger" {
				st.triggers = append(st.triggers, row["sql"].String)
				continue
			}
			columns, err := a.indexColumns(ctx, row["name"].String)
			if err != nil {
				return err
			}
			st.indices = append(st.indices, bufferedIndex{
				sql: row["sql"].String, columns: columns, hasExpressions: slices.Contains(columns, ""),
			})
		}
		return nil
	})
}

// indexColumns lists an index's columns, lower-cased, with "" for an
// expression.
func (a *SqliteAdapter) indexColumns(ctx context.Context, index string) ([]string, error) {
	rows, err := fetchAll(ctx, a.conn, "PRAGMA index_info("+a.QuoteColumnName(index)+")")
	if err != nil {
		return nil, err
	}
	columns := make([]string, len(rows))
	for i, row := range rows {
		columns[i] = strings.ToLower(row["name"].String)
	}
	return columns, nil
}

// filterIndicesForRemovedColumn forgets the indexes on a removed column,
// except those on expressions (creating them again then fails).
func filterIndicesForRemovedColumn(ins *alterInstructions, column string) {
	ins.step(func(_ context.Context, st *alterState) error {
		st.indices = slices.DeleteFunc(st.indices, func(index bufferedIndex) bool {
			return !index.hasExpressions && slices.Contains(index.columns, strings.ToLower(column))
		})
		return nil
	})
}

// updateIndicesForRenamedColumn renames the column in the CREATE
// statements of the indexes on it (not of those on expressions).
func (a *SqliteAdapter) updateIndicesForRenamedColumn(ins *alterInstructions, column, newName string) {
	ins.step(func(_ context.Context, st *alterState) error {
		pattern := regexp.MustCompile("(?is)(INDEX.+?ON\\s.+?)(\\(\\s*|,\\s*)(?:`|\"|\\[)?(" + regexp.QuoteMeta(column) +
			")(?:`|\"|\\])?(\\s+COLLATE\\s+.+?)?(\\s+(?:ASC|DESC))?(\\s*,|\\s*\\))")
		quoted := a.QuoteColumnName(newName)
		for i, index := range st.indices {
			if index.hasExpressions || !slices.Contains(index.columns, strings.ToLower(column)) {
				continue
			}
			st.indices[i].sql = replaceAll(pattern, index.sql, func(m []string) string {
				return m[1] + m[2] + quoted + m[4] + m[5] + m[6]
			})
		}
		return nil
	})
}

// copyAndDropTmpTable copies the rows into the new table, drops the old
// one and gives the new one its name.
func (a *SqliteAdapter) copyAndDropTmpTable(ins *alterInstructions, table string) {
	ins.step(func(ctx context.Context, st *alterState) error {
		statements := []string{
			fmt.Sprintf("INSERT INTO %s(%s) SELECT %s FROM %s", a.QuoteTableName(st.tmpTableName),
				strings.Join(st.writeColumns, ", "), strings.Join(st.selectColumns, ", "), a.QuoteTableName(table)),
			"DROP TABLE " + a.QuoteTableName(table),
			"ALTER TABLE " + a.QuoteTableName(st.tmpTableName) + " RENAME TO " + a.QuoteTableName(table),
		}
		for _, s := range statements {
			if _, err := a.conn.Execute(ctx, s); err != nil {
				return err
			}
		}
		return nil
	})
}

// referencingTables lists, lower-cased, the tables whose foreign keys
// reference table, table itself included when it references itself.
func (a *SqliteAdapter) referencingTables(ctx context.Context, table string) ([]string, error) {
	tables, err := fetchAll(ctx, a.conn, "SELECT name FROM sqlite_master WHERE type = 'table'")
	if err != nil {
		return nil, err
	}
	var children []string
	for _, other := range tables {
		keys, err := a.dialect.DescribeForeignKeys(ctx, other["name"].String)
		if err != nil {
			return nil, err
		}
		for _, key := range keys {
			if strings.EqualFold(key.ReferencedTable, table) {
				children = append(children, strings.ToLower(other["name"].String))
				break
			}
		}
	}
	return children, nil
}

// validateForeignKeys checks the foreign keys of the table and of the
// tables whose foreign keys point at it.
func (a *SqliteAdapter) validateForeignKeys(ctx context.Context, table string) error {
	children, err := a.referencingTables(ctx, table)
	if err != nil {
		return err
	}
	check := []string{strings.ToLower(table)}
	for _, child := range children {
		if !slices.Contains(check, child) {
			check = append(check, child)
		}
	}
	for _, name := range check {
		rows, err := fetchAll(ctx, a.conn, "PRAGMA "+a.schemaPrefix(name)+"foreign_key_check("+a.QuoteTableName(name)+")")
		if err != nil {
			return err
		}
		if len(rows) > 0 {
			return fmt.Errorf("integrity constraint violation: FOREIGN KEY constraint on `%s` failed", name)
		}
	}
	return nil
}

// HasForeignKey implements Adapter as the plugin's SQLite adapter does: a
// key matches by its name, or by exactly columns compared
// case-insensitively.
func (a *SqliteAdapter) HasForeignKey(ctx context.Context, table string, columns []string, constraint string) (bool, error) {
	return hasForeignKey(ctx, a.dialect, table, columns, constraint, foreignKeyMatch{fold: true, orColumns: true})
}

// renameColumnInCreateSQL writes newQuoted for every identifier token equal
// to oldQuoted in the column definitions and constraints of a CREATE TABLE
// statement. The plugin replaces the quoted name everywhere in the text;
// this skips the table name before the first "(", string literals,
// comments, and the table and columns of a REFERENCES clause naming
// another table, so renaming "id" does not retarget a foreign key to
// posts("id") (REV-40). A REFERENCES clause naming table itself (a
// self-reference) has its columns renamed.
func renameColumnInCreateSQL(sql, table, oldQuoted, newQuoted string) string {
	if dot := strings.LastIndexByte(table, '.'); dot >= 0 {
		table = table[dot+1:]
	}
	const (
		refNone     = iota
		refTable    // after REFERENCES: the referenced table comes next
		refColumns  // after the referenced table: "(" opens its columns
		refInColumn // inside the referenced columns
	)
	var b strings.Builder
	head, ref, self := true, refNone, false
	identifier := func(tok, name string) {
		switch {
		case head:
		case ref == refTable:
			self = strings.EqualFold(name, table)
			ref = refColumns
		case ref == refColumns:
			ref = refNone
		case ref == refInColumn && !self:
		default:
			if tok == oldQuoted {
				tok = newQuoted
			}
		}
		b.WriteString(tok)
	}
	for i := 0; i < len(sql); {
		c := sql[i]
		switch {
		case c == '\'' || c == '"' || c == '`':
			j := endOfQuoted(sql, i)
			if c == '\'' {
				b.WriteString(sql[i:j])
			} else {
				tok := sql[i:j]
				identifier(tok, strings.ReplaceAll(tok[1:len(tok)-1], string(c)+string(c), string(c)))
			}
			i = j
		case c == '[':
			j := strings.IndexByte(sql[i:], ']')
			j = endAt(sql, i, j, 1)
			identifier(sql[i:j], strings.TrimSuffix(sql[i+1:j], "]"))
			i = j
		case strings.HasPrefix(sql[i:], "--"):
			j := endAt(sql, i, strings.IndexByte(sql[i:], '\n'), 1)
			b.WriteString(sql[i:j])
			i = j
		case strings.HasPrefix(sql[i:], "/*"):
			j := endAt(sql, i, strings.Index(sql[i:], "*/"), 2)
			b.WriteString(sql[i:j])
			i = j
		case isSQLWordByte(c):
			j := i
			for j < len(sql) && isSQLWordByte(sql[j]) {
				j++
			}
			word := sql[i:j]
			if !head && strings.EqualFold(word, "REFERENCES") {
				b.WriteString(word)
				ref = refTable
			} else {
				identifier(word, word)
			}
			i = j
		default:
			switch c {
			case '(':
				if head {
					head = false
				} else if ref == refColumns {
					ref = refInColumn
				}
			case ')':
				if ref == refInColumn {
					ref = refNone
				}
			case ' ', '\t', '\n', '\r':
			default:
				if ref == refColumns {
					ref = refNone
				}
			}
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

// endOfQuoted is the index after the quote closing the quoted token that
// starts at i (a doubled quote inside it is part of it), or len(s).
func endOfQuoted(s string, i int) int {
	q := s[i]
	for j := i + 1; j < len(s); j++ {
		if s[j] != q {
			continue
		}
		if j+1 < len(s) && s[j+1] == q {
			j++
			continue
		}
		return j + 1
	}
	return len(s)
}

// endAt is the index after a terminator of length n found at offset off
// from i, or len(s) when it was not found (off < 0).
func endAt(s string, i, off, n int) int {
	if off < 0 {
		return len(s)
	}
	return i + off + n
}

// isSQLWordByte reports whether c can be part of a bare SQL word (multibyte
// UTF-8 included).
func isSQLWordByte(c byte) bool {
	return c == '_' || c == '$' || c >= 0x80 || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}
