package schema

import (
	"regexp"
	"strconv"
	"strings"
)

// sqliteChecks uses positions in a masked copy to skip quoted text and comments
// while retaining the original expression, at arbitrary parenthesis depth.
func sqliteChecks(sql string) []CheckConstraint {
	masked := maskSchemaSQL(sql)
	code := strings.ToUpper(string(masked))
	var out []CheckConstraint
	for pos := 0; pos < len(code); {
		found := strings.Index(code[pos:], "CHECK")
		if found < 0 {
			break
		}
		start := pos + found
		pos = start + 5
		if start > 0 && identifierByte(code[start-1]) || pos < len(code) && identifierByte(code[pos]) {
			continue
		}
		open := pos
		for open < len(code) && strings.ContainsRune(" \t\r\n", rune(code[open])) {
			open++
		}
		if open == len(code) || code[open] != '(' {
			continue
		}
		depth, end := 1, open+1
		for end < len(code) && depth > 0 {
			switch code[end] {
			case '(':
				depth++
			case ')':
				depth--
			}
			end++
		}
		if depth != 0 {
			break
		}
		name := "check_" + strconv.Itoa(len(out))
		// Constraint names may be quoted, so read the prefix from the original.
		prefix := sql[:start]
		if match := sqliteNamedCheck.FindStringSubmatch(prefix); match != nil {
			name = normalizePossiblyQuotedIdentifier(match[1])
		}
		out = append(out, CheckConstraint{Name: name, Expression: strings.TrimSpace(sql[open+1 : end-1])})
		pos = end
	}
	return out
}

func identifierByte(c byte) bool { return c == '_' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' }

var sqliteNamedCheck = regexp.MustCompile(`(?is)CONSTRAINT\s+("(?:[^"]|"")*"|` + "`(?:[^`]|``)*`" + `|\[[^\]]*\]|[^\s(),]+)\s*$`)

func maskSchemaSQL(sql string) []byte {
	masked := []byte(sql)
	for i := 0; i < len(sql); {
		end := i
		switch {
		case sql[i] == '\'' || sql[i] == '"' || sql[i] == '`' || sql[i] == '[':
			quote := sql[i]
			if quote == '[' {
				quote = ']'
			}
			end = i + 1
			for end < len(sql) {
				if sql[end] == quote {
					end++
					if end < len(sql) && sql[end] == quote {
						end++
						continue
					}
					break
				}
				end++
			}
		case strings.HasPrefix(sql[i:], "--"):
			end = len(sql)
			if n := strings.IndexByte(sql[i:], '\n'); n >= 0 {
				end = i + n
			}
		case strings.HasPrefix(sql[i:], "/*"):
			end = len(sql)
			if n := strings.Index(sql[i+2:], "*/"); n >= 0 {
				end = i + 2 + n + 2
			}
		}
		if end == i {
			i++
			continue
		}
		for j := i; j < end; j++ {
			masked[j] = ' '
		}
		i = end
	}
	return masked
}
