package validation

import "testing"

// Stored identifiers must have the complete hexadecimal groups and valid variant.
// Ports: Validation/ValidationTest::testUuid
func TestUUID(t *testing.T) {
	checkAll(t, "UUID", UUID, true,
		"00000000-0000-0000-0000-000000000000",
		"550e8400-e29b-11d4-a716-446655440000",
		"550E8400-e29b-11D4-A716-446655440000",
		"5b79da75-e0d7-4059-a759-ad6c20684376",
		"01989013-1fe3-702f-9c63-d4e051daa3d9",
	)
	checkAll(t, "UUID", UUID, false,
		"BRAP-e29b-11d4-a716-446655440000",
		"550e8400-e29b11d4-a716-446655440000",
		"550e8400-e29b-11d4-a716-4466440000",
		"550e8400-e29b-11d4-a71-446655440000",
		"550e8400-e29b-11d-a716-446655440000",
		"550e8400-e29-11d4-a716-446655440000",
	)
}

// Form colors use six hexadecimal digits prefixed by a hash.
// Ports: Validation/ValidationTest::testHexColor
func TestHexColor(t *testing.T) {
	checkAll(t, "HexColor", HexColor, true,
		"#F01234",
		"#F56789",
		"#abcdef",
		"#ABCDEF",
	)
	checkAll(t, "HexColor", HexColor, false,
		"#fff",
		"ffffff",
	)
}

// IBAN checksums catch transcription errors across numeric and alphanumeric account formats.
// Ports: Validation/ValidationTest::testIban
func TestIBAN(t *testing.T) {
	checkAll(t, "IBAN", IBAN, true,
		"AD1200012030200359100100",
		"BA391290079401028494",
		"BE68539007547034",
		"LC55HEMM000100010012001200023015",
		"AL35202111090000000001234567",
		"AD1400080001001234567890",
		"AT483200000012345864",
		"AZ96AZEJ00000000001234567890",
		"BH02CITI00001077181611",
		"BY86AKBB10100000002966000000",
		"BE71096123456769",
		"BA275680000123456789",
		"BR1500000000000010932840814P2",
		"BG18RZBB91550123456789",
		"CR37012600000123456789",
		"HR1723600001101234565",
		"CY21002001950000357001234567",
		"CZ5508000000001234567899",
		"DK9520000123456789",
		"DO22ACAU00000000000123456789",
		"SV43ACAT00000000000000123123",
		"EE471000001020145685",
		"FO9264600123456789",
		"FI1410093000123458",
		"FR7630006000011234567890189",
		"GE60NB0000000123456789",
		"DE91100000000123456789",
		"GI04BARC000001234567890",
		"GR9608100010000001234567890",
		"GL8964710123456789",
		"GT20AGRO00000000001234567890",
		"HU93116000060000000012345676",
		"IS030001121234561234567890",
		"IQ20CBIQ861800101010500",
		"IE64IRCE92050112345678",
		"IL170108000000012612345",
		"IT60X0542811101000000123456",
		"JO71CBJO0000000000001234567890",
		"KZ563190000012344567",
		"XK051212012345678906",
		"KW81CBKU0000000000001234560101",
		"LV97HABA0012345678910",
		"LB92000700000000123123456123",
		"LI7408806123456789012",
		"LT601010012345678901",
		"LU120010001234567891",
		"MK07200002785123453",
		"MT31MALT01100000000000000000123",
		"MR1300020001010000123456753",
		"MU43BOMM0101123456789101000MUR",
		"MD21EX000000000001234567",
		"MC5810096180790123456789085",
		"ME25505000012345678951",
		"NL02ABNA0123456789",
		"NO8330001234567",
		"PK36SCBL0000001123456702",
		"PS92PALS000000000400123456702",
		"PL10105000997603123456789123",
		"PT50002700000001234567833",
		"QA54QNBA000000000000693123456",
		"RO09BCYP0000001234567890",
		"LC14BOSL123456789012345678901234",
		"SM76P0854009812123456789123",
		"ST23000200000289355710148",
		"SA4420000001234567891234",
		"RS35105008123123123173",
		"SC52BAHL01031234567890123456USD",
		"SK8975000000000012345671",
		"SI56192001234567892",
		"ES7921000813610123456789",
		"SE1412345678901234567890",
		"CH5604835012345678009",
		"TL380080012345678910157",
		"TN4401000067123456789123",
		"TR320010009999901234567890",
		"TR320010009999901234567890",
		"AE460090000000123456789",
		"GB98MIDL07009312345678",
		"VG21PACG0000000123456789",
	)
	checkAll(t, "IBAN", IBAN, false,
		"AD1200012030200359100101",
		"BE68539007547032",
		"LC55HEMM000100010012001200023014",
	)
}

// Latitude may include fractional degrees up to either pole.
// Ports: Validation/ValidationTest::testLatitude
func TestLatitude(t *testing.T) {
	checkAll(t, "Latitude", func(value any) bool { return Latitude(value) }, true,
		"0",
		"0.000000",
		"51.165691",
	)
	checkAll(t, "Latitude", func(value any) bool { return Latitude(value) }, false,
		"200.23552",
	)
}

// Longitude text must represent a position within the antimeridians.
// Ports: Validation/ValidationTest::testLongitude
func TestLongitude(t *testing.T) {
	checkAll(t, "Longitude", func(value any) bool { return Longitude(value) }, true,
		"0",
		"0.000000",
		"0.123456",
		"10.451526",
	)
	checkAll(t, "Longitude", func(value any) bool { return Longitude(value) }, false,
		"-190.52236",
	)
}

// Location fields may hold an entire coordinate or a single component.
// Ports: Validation/ValidationTest::testGeoCoordinate
func TestGeoCoordinate(t *testing.T) {
	cases := []struct {
		value  any
		format string
		want   bool
	}{
		{"51.165691, 10.451526", "", true},
		{"-25.274398, 133.775136", "", true},
		{"51.165691 10.451526", "", false},
		{"-245.274398, -133.775136", "", false},
		{"51.165691", "lat", true},
		{"10.451526", "long", true},
		{[]any{}, "", false},
	}
	for _, tc := range cases {
		if got := GeoCoordinate(tc.value, CoordinateOptions{Format: tc.format}); got != tc.want {
			t.Errorf("GeoCoordinate(%+v) = %v, want %v", tc, got, tc.want)
		}
	}
}

// Currency symbols and grouping separators must fit the chosen monetary notation.
// Ports: Validation/ValidationTest::testMoney
func TestMoney(t *testing.T) {
	cases := []struct {
		value    string
		position string
		want     bool
	}{
		{"100", "left", true},
		{"100.11", "left", true},
		{"100.112", "left", true},
		{"100.1", "left", true},
		{"100.111,1", "left", true},
		{"100.111,11", "left", true},
		{"100.111,111", "left", false},
		{"$100", "left", true},
		{"$100.11", "left", true},
		{"$100.112", "left", true},
		{"$100.1", "left", true},
		{"$100.1111", "left", false},
		{"text", "left", false},
		{"100", "right", true},
		{"100.11$", "right", true},
		{"100.112$", "right", true},
		{"100.1$", "right", true},
		{"100.1111$", "right", false},
		{"€100", "left", true},
		{"€100.11", "left", true},
		{"€100.112", "left", true},
		{"€100.1", "left", true},
		{"€100.1111", "left", false},
		{"100", "right", true},
		{"100.11€", "right", true},
		{"100.112€", "right", true},
		{"100.1€", "right", true},
		{"100.1111€", "right", false},
	}
	for _, tc := range cases {
		if got := Money(tc.value, tc.position); got != tc.want {
			t.Errorf("Money(%+v) = %v, want %v", tc, got, tc.want)
		}
	}
}
