package migrations

import "fmt"

// postgresSQLTypeSpec is the result of PostgresAdapter.sqlType.
type postgresSQLTypeSpec struct {
	Name      string
	Limit     *int
	Precision *int
	Scale     *int
	GeoType   string
	SRID      *int
}

// sqlType ports PostgresAdapter::getSqlType.
func (a *PostgresAdapter) sqlType(typ string, _ *int) (postgresSQLTypeSpec, error) {
	switch typ {
	case TypeText, TypeTime, TypeDate, TypeBoolean, TypeJSON, TypeJSONB,
		TypeUUID, TypeCIDR, TypeInet, TypeMacaddr, TypeTimestamp, TypeInteger, TypeInterval:
		return postgresSQLTypeSpec{Name: typ}, nil
	case TypeTinyInteger, TypeSmallInteger:
		return postgresSQLTypeSpec{Name: "smallint"}, nil
	case TypeDecimal:
		p, s := 18, 0
		return postgresSQLTypeSpec{Name: typ, Precision: &p, Scale: &s}, nil
	case TypeDouble:
		return postgresSQLTypeSpec{Name: "double precision"}, nil
	case TypeString:
		lim := 255
		return postgresSQLTypeSpec{Name: "character varying", Limit: &lim}, nil
	case TypeChar:
		lim := 255
		return postgresSQLTypeSpec{Name: "character", Limit: &lim}, nil
	case TypeBigInteger:
		return postgresSQLTypeSpec{Name: "bigint"}, nil
	case TypeFloat:
		return postgresSQLTypeSpec{Name: "real"}, nil
	case TypeDatetime:
		return postgresSQLTypeSpec{Name: "timestamp"}, nil
	case TypeBinaryUUID, TypeNativeUUID:
		return postgresSQLTypeSpec{Name: "uuid"}, nil
	case TypeBlob, TypeBinary:
		return postgresSQLTypeSpec{Name: "bytea"}, nil
	case TypeGeometry, TypePoint, TypeLinestring, TypePolygon:
		srid := 4326
		return postgresSQLTypeSpec{Name: "geography", GeoType: typ, SRID: &srid}, nil
	default:
		if postgresArrayType.MatchString(typ) {
			return postgresSQLTypeSpec{Name: typ}, nil
		}
		return postgresSQLTypeSpec{}, fmt.Errorf("%w: column type %q is not supported by Postgresql", ErrUnsupportedColumnType, typ)
	}
}

// phinxType ports PostgresAdapter::getPhinxType.
func (a *PostgresAdapter) phinxType(sqlType string) (string, error) {
	switch sqlType {
	case "character varying", "varchar":
		return TypeString, nil
	case "character", "char":
		return TypeChar, nil
	case "text":
		return TypeText, nil
	case "json":
		return TypeJSON, nil
	case "jsonb":
		return TypeJSONB, nil
	case "smallint":
		return TypeSmallInteger, nil
	case "int", "int4", "integer":
		return TypeInteger, nil
	case "decimal", "numeric":
		return TypeDecimal, nil
	case "bigint", "int8":
		return TypeBigInteger, nil
	case "real", "float4":
		return TypeFloat, nil
	case "double precision":
		return TypeDouble, nil
	case "bytea":
		return TypeBinary, nil
	case "interval":
		return TypeInterval, nil
	case "time", "timetz", "time with time zone", "time without time zone":
		return TypeTime, nil
	case "date":
		return TypeDate, nil
	case "timestamp", "timestamptz", "timestamp with time zone", "timestamp without time zone":
		return TypeDatetime, nil
	case "bool", "boolean":
		return TypeBoolean, nil
	case "uuid":
		return TypeUUID, nil
	case "cidr":
		return TypeCIDR, nil
	case "inet":
		return TypeInet, nil
	case "macaddr":
		return TypeMacaddr, nil
	default:
		return "", fmt.Errorf("%w: column type %q is not supported by Postgresql", ErrUnsupportedColumnType, sqlType)
	}
}
