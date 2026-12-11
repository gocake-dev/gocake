package migrations

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Additional MySQL size and display-width constants of the plugin's
// MysqlAdapter.
const (
	MysqlTextSmall        = MysqlTextTiny
	MysqlBlobSmall        = MysqlBlobTiny
	MysqlIntTiny          = 255
	MysqlIntSmall         = 65535
	MysqlIntMedium        = 16777215
	MysqlIntRegular       = 4294967295
	MysqlIntDisplayTiny   = 4
	MysqlIntDisplaySmall  = 6
	MysqlIntDisplayMedium = 8
	MysqlIntDisplayReg    = 11
	MysqlIntDisplayBig    = 20
)

// mysqlPhinxTypeSpec is the result of MysqlAdapter.PhinxType, extending
// phinxTypeSpec with enum/set values.
type mysqlPhinxTypeSpec struct {
	Name    string
	Literal bool
	Limit   *int
	Scale   *int
	Values  []string
}

// sqlType ports MysqlAdapter::getSqlType.
func (a *MysqlAdapter) sqlType(typ string, limit *int) (sqlTypeSpec, error) {
	switch typ {
	case TypeFloat, TypeDouble, TypeDecimal, TypeDate, TypeEnum, TypeSet, TypeJSON,
		TypeGeometry, TypePoint, TypeLinestring, TypePolygon:
		return sqlTypeSpec{Name: typ}, nil
	case TypeDatetime, TypeTimestamp, TypeTime:
		return sqlTypeSpec{Name: typ, Limit: limit}, nil
	case TypeString:
		lim := 255
		if limit != nil && *limit != 0 {
			lim = *limit
		}
		return sqlTypeSpec{Name: "varchar", Limit: &lim}, nil
	case TypeChar:
		lim := 255
		if limit != nil && *limit != 0 {
			lim = *limit
		}
		return sqlTypeSpec{Name: "char", Limit: &lim}, nil
	case TypeText:
		if limit != nil && *limit != 0 {
			sizes := []struct {
				name   string
				length int
			}{
				{"longtext", MysqlTextLong},
				{"mediumtext", MysqlTextMedium},
				{"text", MysqlTextRegular},
				{"tinytext", MysqlTextSmall},
			}
			for _, sz := range sizes {
				if *limit >= sz.length {
					return sqlTypeSpec{Name: sz.name}, nil
				}
			}
		}
		return sqlTypeSpec{Name: "text"}, nil
	case TypeBinary:
		lim := 255
		if limit != nil {
			lim = *limit
		}
		if lim > 255 {
			return a.sqlType(TypeBlob, &lim)
		}
		return sqlTypeSpec{Name: "binary", Limit: &lim}, nil
	case TypeBinaryUUID:
		lim := 16
		return sqlTypeSpec{Name: "binary", Limit: &lim}, nil
	case TypeVarbinary:
		lim := 255
		if limit != nil {
			lim = *limit
		}
		if lim > 255 {
			return a.sqlType(TypeBlob, &lim)
		}
		return sqlTypeSpec{Name: "varbinary", Limit: &lim}, nil
	case TypeBlob:
		if limit != nil {
			sizes := []struct {
				name   string
				length int
			}{
				{"tinyblob", MysqlBlobSmall},
				{"blob", MysqlBlobRegular},
				{"mediumblob", MysqlBlobMedium},
			}
			for _, sz := range sizes {
				if *limit <= sz.length {
					return sqlTypeSpec{Name: sz.name}, nil
				}
			}
			return sqlTypeSpec{Name: "longblob"}, nil
		}
		return sqlTypeSpec{Name: "blob"}, nil
	case TypeTinyBlob:
		lim := MysqlBlobTiny
		if limit != nil && *limit != 0 {
			lim = *limit
		}
		return a.sqlType(TypeBlob, &lim)
	case TypeMediumBlob:
		lim := MysqlBlobMedium
		if limit != nil && *limit != 0 {
			lim = *limit
		}
		return a.sqlType(TypeBlob, &lim)
	case TypeLongBlob:
		lim := MysqlBlobLong
		if limit != nil && *limit != 0 {
			lim = *limit
		}
		return a.sqlType(TypeBlob, &lim)
	case TypeBit:
		lim := 64
		if limit != nil && *limit != 0 {
			lim = *limit
		}
		return sqlTypeSpec{Name: "bit", Limit: &lim}, nil
	case TypeBigInteger:
		lim := MysqlIntDisplayBig
		if limit != nil && *limit != 0 {
			if *limit == MysqlIntBig {
				lim = MysqlIntDisplayBig
			} else {
				lim = *limit
			}
		}
		return sqlTypeSpec{Name: "bigint", Limit: &lim}, nil
	case TypeMediumInteger:
		lim := MysqlIntDisplayMedium
		if limit != nil && *limit != 0 {
			if *limit == MysqlIntMedium {
				lim = MysqlIntDisplayMedium
			} else {
				lim = *limit
			}
		}
		return sqlTypeSpec{Name: "mediumint", Limit: &lim}, nil
	case TypeSmallInteger:
		lim := MysqlIntDisplaySmall
		if limit != nil && *limit != 0 {
			if *limit == MysqlIntSmall {
				lim = MysqlIntDisplaySmall
			} else {
				lim = *limit
			}
		}
		return sqlTypeSpec{Name: "smallint", Limit: &lim}, nil
	case TypeTinyInteger:
		lim := MysqlIntDisplayTiny
		if limit != nil && *limit != 0 {
			if *limit == MysqlIntTiny {
				lim = MysqlIntDisplayTiny
			} else {
				lim = *limit
			}
		}
		return sqlTypeSpec{Name: "tinyint", Limit: &lim}, nil
	case TypeInteger:
		if limit != nil && *limit >= MysqlIntTiny {
			// Match MysqlAdapter::getSqlType order: largest first.
			switch {
			case *limit >= MysqlIntBig:
				lim := MysqlIntDisplayBig
				return sqlTypeSpec{Name: "bigint", Limit: &lim}, nil
			case *limit >= MysqlIntMedium:
				lim := MysqlIntDisplayMedium
				return sqlTypeSpec{Name: "mediumint", Limit: &lim}, nil
			case *limit >= MysqlIntSmall:
				lim := MysqlIntDisplaySmall
				return sqlTypeSpec{Name: "smallint", Limit: &lim}, nil
			default:
				lim := MysqlIntDisplayTiny
				return sqlTypeSpec{Name: "tinyint", Limit: &lim}, nil
			}
		}
		lim := MysqlIntDisplayReg
		if limit != nil && *limit != 0 {
			lim = *limit
		}
		return sqlTypeSpec{Name: "int", Limit: &lim}, nil
	case TypeBoolean:
		lim := 1
		return sqlTypeSpec{Name: "tinyint", Limit: &lim}, nil
	case TypeUUID:
		lim := 36
		return sqlTypeSpec{Name: "char", Limit: &lim}, nil
	case TypeNativeUUID:
		if !a.hasNativeUUID() {
			return sqlTypeSpec{}, fmt.Errorf("%w: column type %q is not supported by this version of MySQL", ErrUnsupportedColumnType, typ)
		}
		return sqlTypeSpec{Name: "uuid"}, nil
	case TypeYear:
		lim := 4
		if limit != nil && *limit != 0 && *limit != 2 && *limit != 4 {
			lim = *limit
		}
		return sqlTypeSpec{Name: "year", Limit: &lim}, nil
	default:
		return sqlTypeSpec{}, fmt.Errorf("%w: column type %q is not supported by MySQL", ErrUnsupportedColumnType, typ)
	}
}

var mysqlSQLTypeRe = regexp.MustCompile(`^(\w+)(?:\((\d+)?(?:,(\d+))?\))?(.*)$`)

// phinxType ports MysqlAdapter::getPhinxType.
func (a *MysqlAdapter) phinxType(sqlTypeDef string) (mysqlPhinxTypeSpec, error) {
	m := mysqlSQLTypeRe.FindStringSubmatch(sqlTypeDef)
	if m == nil {
		return mysqlPhinxTypeSpec{}, fmt.Errorf("%w: column type %q is not supported by MySQL", ErrUnsupportedColumnType, sqlTypeDef)
	}
	typ := m[1]
	limit := sqliteTypeNumber(m[2])
	scale := sqliteTypeNumber(m[3])
	rest := m[4]

	if typ == "tinyint" && limit != nil && *limit == 1 {
		typ = TypeBoolean
		limit = nil
	}
	switch typ {
	case "varchar":
		typ = TypeString
		if limit != nil && *limit == 255 {
			limit = nil
		}
	case "char":
		typ = TypeChar
		if limit != nil && *limit == 255 {
			limit = nil
		}
		if limit != nil && *limit == 36 {
			typ = TypeUUID
		}
	case "tinyint":
		typ = TypeTinyInteger
	case "smallint":
		typ = TypeSmallInteger
	case "mediumint":
		typ = TypeMediumInteger
	case "int":
		typ = TypeInteger
	case "bigint":
		typ = TypeBigInteger
	case "bit":
		typ = TypeBit
		if limit != nil && *limit == 64 {
			limit = nil
		}
	case "blob":
		typ = TypeBlob
		lim := MysqlBlobRegular
		limit = &lim
	case "tinyblob":
		typ = TypeTinyBlob
		lim := MysqlBlobTiny
		limit = &lim
	case "mediumblob":
		typ = TypeMediumBlob
		lim := MysqlBlobMedium
		limit = &lim
	case "longblob":
		typ = TypeLongBlob
		lim := MysqlBlobLong
		limit = &lim
	case "tinytext":
		typ = TypeText
		lim := MysqlTextTiny
		limit = &lim
	case "mediumtext":
		typ = TypeText
		lim := MysqlTextMedium
		limit = &lim
	case "longtext":
		typ = TypeText
		lim := MysqlTextLong
		limit = &lim
	case "binary":
		if limit == nil {
			lim := 255
			limit = &lim
		}
		if *limit > 255 {
			typ = TypeBlob
		} else if *limit == 16 {
			typ = TypeBinaryUUID
		}
	case "uuid":
		typ = TypeNativeUUID
		limit = nil
	}

	isLiteral := false
	if _, err := a.sqlType(typ, limit); err != nil {
		isLiteral = true
	}

	out := mysqlPhinxTypeSpec{
		Name:    typ,
		Literal: isLiteral,
		Limit:   limit,
		Scale:   scale,
	}
	if typ == TypeEnum || typ == TypeSet {
		out.Values = parseMysqlEnumValues(rest)
	}
	return out, nil
}

// parseMysqlEnumValues extracts the quoted values of an enum(...) or
// set(...) SQL type definition, unescaping ” and backslash sequences as
// MysqlAdapter::getPhinxType does.
func parseMysqlEnumValues(raw string) []string {
	values := strings.Trim(raw, "()")
	out := []string{}
	opened, escaped, wasEscaped := false, false, false
	var buf strings.Builder
	for i := 0; i < len(values); i++ {
		ch := values[i]
		switch {
		case ch == '\'' && !opened:
			opened = true
		case !escaped && i+1 < len(values) && ((ch == '\'' && values[i+1] == '\'') || (ch == '\\' && values[i+1] == '\\')):
			escaped = true
		case ch == '\'' && opened && !escaped:
			out = append(out, buf.String())
			buf.Reset()
			opened = false
		case (ch == '\'' || ch == '\\') && opened && escaped:
			buf.WriteByte(ch)
			escaped = false
			wasEscaped = true
		case opened:
			if i > 0 && values[i-1] == '\\' && !wasEscaped {
				var rep byte
				switch ch {
				case 'n':
					rep = '\n'
				case 'r':
					rep = '\r'
				case 't':
					rep = '\t'
				}
				if rep != 0 {
					s := buf.String()
					buf.Reset()
					buf.WriteString(s[:len(s)-1])
					buf.WriteByte(rep)
					wasEscaped = false
					continue
				}
			}
			buf.WriteByte(ch)
			wasEscaped = false
		}
	}
	return out
}

// hasNativeUUID reports whether the connected server is MariaDB 10.7+ with
// native UUID support.
func (a *MysqlAdapter) hasNativeUUID() bool {
	if a.conn == nil {
		return false
	}
	v := a.nativeUUIDVersion
	if v == "" {
		return false
	}
	return isMariaDBNativeUUID(v)
}

func isMariaDBNativeUUID(version string) bool {
	lower := strings.ToLower(version)
	if !strings.Contains(lower, "mariadb") {
		return false
	}
	parts := strings.Split(strings.SplitN(version, "-", 2)[0], ".")
	if len(parts) < 2 {
		return false
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return false
	}
	return major > 10 || (major == 10 && minor >= 7)
}
