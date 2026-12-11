package database

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// A condition key ("Users.id >=", "LOWER(title) LIKE") is written into the
// SQL, so it is held to a grammar instead of being copied as it is, as
// CakePHP does. The field is a name or a function call:
//
//	field    = name | call
//	name     = part { "." part }          part: letters, digits, _ and -, or a quoted name
//	call     = word "(" [ ["DISTINCT"] arith { "," arith } ] ")"
//	arith    = term { op term }           op: + - * / % ||
//	term     = ["-"] ( name | call | "(" arith ")" | "*" )
//
// and the operator is empty or one of conditionKeyOperators, or a run of
// operator symbols (PostgreSQL's @>, !~). Nothing in a key can end a
// comparison and start another (no "=", OR, ";", quotes or comments
// outside the operator), so a key cannot smuggle SQL even when it comes
// from somewhere it should not. specs/database.md records this deliberate
// hardening against CakePHP.

// conditionKeyOperators are the word operators a key may end in.
var conditionKeyOperators = map[string]bool{
	"IS": true, "IS NOT": true, "IN": true, "NOT IN": true,
	"LIKE": true, "NOT LIKE": true, "ILIKE": true, "NOT ILIKE": true,
	"RLIKE": true, "NOT RLIKE": true, "REGEXP": true, "NOT REGEXP": true,
	"SIMILAR TO": true, "NOT SIMILAR TO": true,
	"IS DISTINCT FROM": true, "IS NOT DISTINCT FROM": true,
}

// splitKey splits a condition key into its field and its upper-cased,
// space-normalised operator ("" for none). ok is false when the key does
// not follow the grammar above.
func splitKey(key string) (field, operator string, ok bool) {
	key = strings.TrimSpace(key)
	if strings.Contains(key, "--") || strings.Contains(key, "/*") || strings.Contains(key, "*/") {
		return "", "", false
	}
	p := &keyParser{s: key}
	if !p.field() {
		return "", "", false
	}
	field = key[:p.i]
	rest := key[p.i:]
	if rest != "" && !unicode.IsSpace(rune(rest[0])) {
		return "", "", false
	}
	operator = strings.ToUpper(strings.Join(strings.Fields(rest), " "))
	if operator == "" || conditionKeyOperators[operator] || symbolOperator(operator) {
		return field, operator, true
	}
	return "", "", false
}

// symbolOperator reports whether op is a run of operator symbols. "#"
// (a MySQL comment), quotes, ";" and ":" and "?" (casts and placeholders)
// are not among them; "--" and "/*" were refused with the key. Nor is "||":
// MySQL reads it as OR, which would end the comparison ("id || ? AND
// tenant_id = ?" is "id OR (...)") and widen the filter.
func symbolOperator(op string) bool {
	if op == "" || strings.Contains(op, "||") {
		return false
	}
	for _, r := range op {
		if !strings.ContainsRune(`=<>!~*@&|^%+-/\`, r) {
			return false
		}
	}
	return true
}

// keyParser is a recursive-descent reader of the grammar above.
type keyParser struct {
	s     string
	i     int
	depth int
}

func (p *keyParser) peek() byte {
	if p.i < len(p.s) {
		return p.s[p.i]
	}
	return 0
}

func (p *keyParser) spaces() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\t' || p.s[p.i] == '\n' || p.s[p.i] == '\r') {
		p.i++
	}
}

// word reads letters, digits, "_" and "-".
func (p *keyParser) word() bool {
	start := p.i
	for p.i < len(p.s) {
		r, size := utf8.DecodeRuneInString(p.s[p.i:])
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '-' {
			break
		}
		p.i += size
	}
	return p.i > start
}

// part reads a word or a name in quotes ("x", `x`, [x]) that holds no
// quote of either kind.
func (p *keyParser) part() bool {
	var end byte
	switch p.peek() {
	case '"':
		end = '"'
	case '`':
		end = '`'
	case '[':
		end = ']'
	default:
		return p.word()
	}
	j := p.i + 1
	for j < len(p.s) && p.s[j] != end {
		if strings.IndexByte("\"`'[]\\", p.s[j]) >= 0 {
			return false
		}
		j++
	}
	if j == len(p.s) || j == p.i+1 {
		return false
	}
	p.i = j + 1
	return true
}

// name reads part { "." part }.
func (p *keyParser) name() bool {
	if !p.part() {
		return false
	}
	for p.peek() == '.' {
		p.i++
		if !p.part() {
			return false
		}
	}
	return true
}

// field reads a name or a call, at the start of the key.
func (p *keyParser) field() bool {
	start := p.i
	if p.word() && p.peek() == '(' {
		return p.callArgs()
	}
	p.i = start
	return p.name()
}

// callArgs reads "(" [ ["DISTINCT"] arith { "," arith } ] ")".
func (p *keyParser) callArgs() bool {
	p.i++ // (
	p.spaces()
	if p.peek() == ')' {
		p.i++
		return true
	}
	if len(p.s)-p.i > 8 && strings.EqualFold(p.s[p.i:p.i+8], "DISTINCT") && unicode.IsSpace(rune(p.s[p.i+8])) {
		p.i += 8
	}
	for {
		if !p.arith() {
			return false
		}
		p.spaces()
		switch p.peek() {
		case ',':
			p.i++
		case ')':
			p.i++
			return true
		default:
			return false
		}
	}
}

// arith reads term { op term }.
func (p *keyParser) arith() bool {
	if !p.term() {
		return false
	}
	for {
		save := p.i
		p.spaces()
		if strings.HasPrefix(p.s[p.i:], "||") {
			p.i += 2
		} else if c := p.peek(); c != 0 && strings.IndexByte("+-*/%", c) >= 0 {
			p.i++
		} else {
			p.i = save
			return true
		}
		if !p.term() {
			return false
		}
	}
}

// term reads ["-"] ( name | call | "(" arith ")" | "*" ).
func (p *keyParser) term() bool {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > 128 {
		return false
	}
	p.spaces()
	if p.peek() == '-' {
		p.i++
		p.spaces()
	}
	switch p.peek() {
	case '*':
		p.i++
		return true
	case '(':
		p.i++
		if !p.arith() {
			return false
		}
		p.spaces()
		if p.peek() != ')' {
			return false
		}
		p.i++
		return true
	}
	start := p.i
	if p.word() && p.peek() == '(' {
		return p.callArgs()
	}
	p.i = start
	return p.name()
}

// columnName reports whether name may be a column an INSERT or an UPDATE's
// SET writes: parts joined by ".", each a quoted name or words of letters,
// digits, "_" and "-" separated by spaces ("Table.long name"). The
// quoter copies what follows a recognised name as it is ("things.title =
// (SELECT ...)" keeps its tail), so a name that does not follow this
// grammar is refused before it reaches the quoter, as condition keys are
// (REV-98, specs/database.md).
func columnName(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || strings.Contains(name, "--") || strings.Contains(name, "/*") || strings.Contains(name, "*/") {
		return false
	}
	p := &keyParser{s: name}
	for {
		if !p.columnPart() {
			return false
		}
		if p.peek() != '.' {
			return p.i == len(p.s)
		}
		p.i++
	}
}

// columnPart reads a quoted name, or words separated by spaces.
func (p *keyParser) columnPart() bool {
	switch p.peek() {
	case '"', '`', '[':
		return p.part()
	}
	if !p.word() {
		return false
	}
	for {
		save := p.i
		p.spaces()
		if p.i == save || !p.word() {
			p.i = save
			return true
		}
	}
}
