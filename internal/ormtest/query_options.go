package ormtest

import (
	"strings"
)

// Unquoted is sql without the drivers' identifier quotes.
func Unquoted(sql string) string {
	return strings.NewReplacer(`"`, "", "`", "").Replace(sql)
}
