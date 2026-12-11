package database

import (
	"encoding/hex"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/gocake-dev/gocake/utility"
)

// BinaryUUIDType is a UUID stored as 16 bytes and read as its text form:
// CakePHP's BinaryUuidType, built for "binaryuuid". New rows get a
// random (version 4) UUID.
type BinaryUUIDType struct {
	NamedType
}

// NewBinaryUUIDType builds a BinaryUUIDType named name.
func NewBinaryUUIDType(name string) *BinaryUUIDType {
	return &BinaryUUIDType{NamedType: NewNamedType(name)}
}

// uuidHexGroups splits 32 hex digits into a UUID's five groups.
var uuidHexGroups = regexp.MustCompile(`([0-9a-f]{8})([0-9a-f]{4})([0-9a-f]{4})([0-9a-f]{4})([0-9a-f]{12})`)

// ToDatabase packs a UUID string, with or without its dashes (36 or 32
// characters), into its 16 bytes. Another string length is NULL; a
// string of the right length that is not hexadecimal is an error (PHP's
// pack warns and writes garbage). A value that is not a string (a []byte
// already packed, an io.Reader) is bound as it is.
func (t *BinaryUUIDType) ToDatabase(value any, _ Driver) (any, error) {
	s, ok := value.(string)
	if !ok {
		return value, nil
	}
	if len(s) != 36 && len(s) != 32 {
		return nil, nil
	}
	hexText := strings.ReplaceAll(s, "-", "")
	if len(hexText) != 32 {
		return nil, fmt.Errorf("%w: UUID needs 32 hexadecimal digits", ErrTypeConversion)
	}
	b, err := hex.DecodeString(hexText)
	if err != nil {
		return nil, fmt.Errorf("%w: `%s` is not a UUID", ErrTypeConversion, s)
	}
	return b, nil
}

// ToGo reads bytes (a []byte or string) as their hexadecimal text with
// each run of 32 digits written as a UUID; an io.Reader is kept, NULL is
// nil, anything else is an error.
func (t *BinaryUUIDType) ToGo(value any, _ Driver) (any, error) {
	var h string
	switch v := value.(type) {
	case nil:
		return nil, nil
	case []byte:
		h = hex.EncodeToString(v)
	case string:
		h = hex.EncodeToString([]byte(v))
	case io.Reader:
		return v, nil
	default:
		return nil, fmt.Errorf("%w: unable to convert `%T` into binary uuid", ErrTypeConversion, value)
	}
	return uuidHexGroups.ReplaceAllString(h, "$1-$2-$3-$4-$5"), nil
}

// Marshal keeps request data as it is.
func (t *BinaryUUIDType) Marshal(value any) any { return value }

// NewID returns a new random UUID.
func (t *BinaryUUIDType) NewID() any { return utility.UUID() }
