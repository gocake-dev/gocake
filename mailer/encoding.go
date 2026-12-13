package mailer

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/ianaindex"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/transform"
)

// necSpecialRow13 maps Unicode runes in CP50220 / ISO-2022-JP-MS NEC special
// characters (JIS X 0208 row 13, 0x2D 0x21..0x2D 0x7E) to their 7-bit JIS
// second byte. Strict ISO-2022-JP does not include these characters.
var necSpecialRow13 = map[rune]byte{
	'①': 0x21, '②': 0x22, '③': 0x23, '④': 0x24, '⑤': 0x25,
	'⑥': 0x26, '⑦': 0x27, '⑧': 0x28, '⑨': 0x29, '⑩': 0x2A,
	'⑪': 0x2B, '⑫': 0x2C, '⑬': 0x2D, '⑭': 0x2E, '⑮': 0x2F,
	'⑯': 0x30, '⑰': 0x31, '⑱': 0x32, '⑲': 0x33, '⑳': 0x34,
	'Ⅰ': 0x35, 'Ⅱ': 0x36, 'Ⅲ': 0x37, 'Ⅳ': 0x38, 'Ⅴ': 0x39,
	'Ⅵ': 0x3A, 'Ⅶ': 0x3B, 'Ⅷ': 0x3C, 'Ⅸ': 0x3D, 'Ⅹ': 0x3E,
	'㍉': 0x40, '㌔': 0x41, '㌢': 0x42, '㍍': 0x43, '㌘': 0x44,
	'㌧': 0x45, '㌃': 0x46, '㌶': 0x47, '㍑': 0x48, '㍗': 0x49,
	'㌍': 0x4A, '㌦': 0x4B, '㌣': 0x4C, '㌫': 0x4D, '㍊': 0x4E,
	'㌻': 0x4F, '㎜': 0x50, '㎝': 0x51, '㎞': 0x52, '㎎': 0x53,
	'㎏': 0x54, '㏄': 0x55, '㎡': 0x56, '㍻': 0x5E, '〝': 0x5F,
	'〟': 0x60, '№': 0x61, '㏍': 0x62, '℡': 0x63, '㊤': 0x64,
	'㊥': 0x65, '㊦': 0x66, '㊧': 0x67, '㊨': 0x68, '㈱': 0x6A,
	'㈲': 0x6B, '㈹': 0x6C, '㍾': 0x6D, '㍽': 0x6E, '㍼': 0x6F,
	'≒': 0x70, '≡': 0x71, '∫': 0x72, '∮': 0x73, '∑': 0x74,
	'√': 0x75, '⊥': 0x76, '∠': 0x77, '∟': 0x78, '⊿': 0x79,
	'∵': 0x7A, '∩': 0x7B, '∪': 0x7C,
}

var necSpecialRow13Rev map[byte]rune

func init() {
	necSpecialRow13Rev = make(map[byte]rune, len(necSpecialRow13))
	for r, b := range necSpecialRow13 {
		necSpecialRow13Rev[b] = r
	}
}

func isUTF8Charset(cs string) bool {
	u := strings.ToUpper(strings.TrimSpace(cs))
	return u == "" || u == "UTF-8" || u == "UTF8"
}

func isISO2022JP(cs string) bool {
	return strings.EqualFold(strings.TrimSpace(cs), "ISO-2022-JP")
}

func isISO2022JPMS(cs string) bool {
	u := strings.ToUpper(strings.TrimSpace(cs))
	return u == "ISO-2022-JP-MS" || u == "CP50220" || u == "CP50221"
}

func mimeHeaderCharsetName(cs string) string {
	u := strings.ToUpper(strings.TrimSpace(cs))
	if u == "ISO-2022-JP-MS" || u == "CP50220" || u == "CP50221" {
		return "ISO-2022-JP"
	}
	if u == "UTF8" {
		return "UTF-8"
	}
	return u
}

func lookupEncoding(charset string) encoding.Encoding {
	u := strings.ToUpper(strings.TrimSpace(charset))
	switch u {
	case "ISO-2022-JP":
		return japanese.ISO2022JP
	case "SHIFT_JIS", "SJIS", "SHIFT-JIS", "WINDOWS-31J", "CP932":
		return japanese.ShiftJIS
	case "EUC-JP", "EUCJP":
		return japanese.EUCJP
	}
	enc, err := ianaindex.MIME.Encoding(charset)
	if err == nil && enc != nil {
		return enc
	}
	enc, err = ianaindex.IANA.Encoding(charset)
	if err == nil && enc != nil {
		return enc
	}
	return nil
}

// encodeToISO2022JP encodes UTF-8 text into ISO-2022-JP (or ISO-2022-JP-MS
// when allowMS is true). If text already contains ISO-2022-JP escape sequences
// (0x1B) and is pure 7-bit ASCII bytes, it is returned unchanged.
func encodeToISO2022JP(text string, allowMS bool) string {
	if strings.ContainsRune(text, 0x1b) && isPure7Bit(text) {
		return text
	}
	enc := japanese.ISO2022JP.NewEncoder()
	var out bytes.Buffer
	inJIS := false

	switchToASCII := func() {
		if inJIS {
			out.Write([]byte{0x1b, '(', 'B'})
			inJIS = false
		}
	}
	switchToJIS := func() {
		if !inJIS {
			out.Write([]byte{0x1b, '$', 'B'})
			inJIS = true
		}
	}

	for _, r := range text {
		if r >= 0 && r < utf8.RuneSelf {
			switchToASCII()
			out.WriteByte(byte(r))
			continue
		}
		if allowMS {
			if col, ok := necSpecialRow13[r]; ok {
				switchToJIS()
				out.Write([]byte{0x2d, col})
				continue
			}
		}
		enc.Reset()
		b, err := enc.Bytes([]byte(string(r)))
		if err != nil {
			// Character not representable in JIS X 0208 -> '?' like mb_convert_encoding.
			switchToASCII()
			out.WriteByte('?')
			continue
		}
		// Strip leading ESC $ B and trailing ESC ( B to merge contiguous JIS runs.
		if len(b) >= 8 && b[0] == 0x1b && b[1] == '$' && b[2] == 'B' &&
			b[len(b)-3] == 0x1b && b[len(b)-2] == '(' && b[len(b)-1] == 'B' {
			switchToJIS()
			out.Write(b[3 : len(b)-3])
		} else {
			switchToASCII()
			out.Write(b)
		}
	}
	switchToASCII()
	return out.String()
}

// decodeISO2022JP decodes ISO-2022-JP or ISO-2022-JP-MS bytes into UTF-8.
func decodeISO2022JP(data []byte) (string, error) {
	dec := japanese.ISO2022JP.NewDecoder()
	var out bytes.Buffer
	inJIS := false
	i := 0
	for i < len(data) {
		if data[i] == 0x1b && i+2 < len(data) {
			if data[i+1] == '$' && (data[i+2] == 'B' || data[i+2] == '@') {
				inJIS = true
				i += 3
				continue
			}
			if data[i+1] == '(' && (data[i+2] == 'B' || data[i+2] == 'J') {
				inJIS = false
				i += 3
				continue
			}
		}
		if !inJIS {
			out.WriteByte(data[i])
			i++
			continue
		}
		if i+1 >= len(data) {
			out.WriteByte(data[i])
			break
		}
		b1, b2 := data[i], data[i+1]
		if b1 == 0x2d {
			if r, ok := necSpecialRow13Rev[b2]; ok {
				out.WriteRune(r)
				i += 2
				continue
			}
		}
		dec.Reset()
		seq := []byte{0x1b, '$', 'B', b1, b2, 0x1b, '(', 'B'}
		decoded, err := dec.Bytes(seq)
		if err != nil {
			out.WriteRune(utf8.RuneError)
		} else {
			out.Write(decoded)
		}
		i += 2
	}
	return out.String(), nil
}

func isPure7Bit(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// convertCharset converts text from fromCharset to toCharset.
func convertCharset(text, fromCharset, toCharset string) (string, error) {
	if strings.EqualFold(fromCharset, toCharset) {
		return text, nil
	}
	if isUTF8Charset(fromCharset) && isUTF8Charset(toCharset) {
		return text, nil
	}
	// First convert from fromCharset to UTF-8 if needed.
	utf8Text := text
	if !isUTF8Charset(fromCharset) {
		switch {
		case isISO2022JP(fromCharset) || isISO2022JPMS(fromCharset):
			d, err := decodeISO2022JP([]byte(text))
			if err != nil {
				return "", err
			}
			utf8Text = d
		default:
			if enc := lookupEncoding(fromCharset); enc != nil {
				d, err := enc.NewDecoder().String(text)
				if err != nil {
					return "", err
				}
				utf8Text = d
			}
		}
	}
	// Now convert from UTF-8 to toCharset.
	if isUTF8Charset(toCharset) {
		return utf8Text, nil
	}
	switch {
	case isISO2022JP(toCharset):
		return encodeToISO2022JP(utf8Text, false), nil
	case isISO2022JPMS(toCharset):
		return encodeToISO2022JP(utf8Text, true), nil
	default:
		enc := lookupEncoding(toCharset)
		if enc == nil {
			return utf8Text, nil
		}
		r, _, err := transform.String(encoding.ReplaceUnsupported(enc.NewEncoder()), utf8Text)
		if err != nil {
			return "", err
		}
		return r, nil
	}
}

// encodeMIMEHeader encodes text for an email header using RFC 2047 Base64
// ("B") encoded-words, mirroring PHP's mb_encode_mimeheader($text, $charset, 'B').
// Pure printable ASCII strings without non-ASCII bytes are returned unchanged.
func encodeMIMEHeader(text, targetCharset string) string {
	text = stripCRLF(text)
	if text == "" {
		return ""
	}
	hasNonASCII := false
	for i := 0; i < len(text); i++ {
		if text[i] >= utf8.RuneSelf || text[i] == 0x1b {
			hasNonASCII = true
			break
		}
	}
	if !hasNonASCII {
		return text
	}

	label := mimeHeaderCharsetName(targetCharset)
	prefix := "=?" + label + "?B?"
	suffix := "?="
	// PHP's mb_encode_mimeheader targets 74 chars per line (including leading space
	// on continuation lines; max raw bytes per base64 word is floor((74 - len(prefix) - len(suffix)) / 4) * 3).
	maxB64Chars := 74 - len(prefix) - len(suffix)
	maxRawBytes := (maxB64Chars / 4) * 3
	if maxRawBytes < 3 {
		maxRawBytes = 3
	}

	if isISO2022JP(targetCharset) || isISO2022JPMS(targetCharset) {
		return encodeMIMEHeaderISO2022JP(text, isISO2022JPMS(targetCharset), prefix, suffix, maxRawBytes)
	}

	// For UTF-8 and other encodings, chunk by rune boundaries so each encoded
	// chunk's encoded bytes fit within maxRawBytes.
	var words []string
	var cur []byte
	for _, r := range text {
		var chunk []byte
		if isUTF8Charset(targetCharset) {
			var buf [utf8.UTFMax]byte
			n := utf8.EncodeRune(buf[:], r)
			chunk = buf[:n]
		} else {
			s, err := convertCharset(string(r), "UTF-8", targetCharset)
			if err != nil {
				chunk = []byte{'?'}
			} else {
				chunk = []byte(s)
			}
		}
		if len(cur)+len(chunk) > maxRawBytes && len(cur) > 0 {
			words = append(words, prefix+base64.StdEncoding.EncodeToString(cur)+suffix)
			cur = cur[:0]
		}
		cur = append(cur, chunk...)
	}
	if len(cur) > 0 {
		words = append(words, prefix+base64.StdEncoding.EncodeToString(cur)+suffix)
	}
	return strings.Join(words, "\r\n ")
}

// encodeMIMEHeaderISO2022JP chunks ISO-2022-JP encoded bytes into self-contained
// RFC 2047 B-encoded words, matching PHP's mb_encode_mimeheader(..., 'ISO-2022-JP', 'B').
func encodeMIMEHeaderISO2022JP(text string, allowMS bool, prefix, suffix string, maxRawBytes int) string {
	var words []string
	var cur []byte
	inJIS := false

	flush := func() {
		if len(cur) == 0 {
			return
		}
		if inJIS {
			cur = append(cur, 0x1b, '(', 'B')
			inJIS = false
		}
		words = append(words, prefix+base64.StdEncoding.EncodeToString(cur)+suffix)
		cur = cur[:0]
	}

	enc := japanese.ISO2022JP.NewEncoder()
	for _, r := range text {
		if r >= 0 && r < utf8.RuneSelf {
			// Switching back to ASCII takes 3 bytes if currently in JIS, plus 1 byte for char.
			needed := 1
			if inJIS {
				needed += 3
			}
			if len(cur)+needed > maxRawBytes && len(cur) > 0 {
				flush()
			}
			if inJIS {
				cur = append(cur, 0x1b, '(', 'B')
				inJIS = false
			}
			cur = append(cur, byte(r))
			continue
		}

		// Encode single rune to 2-byte JIS X 0208 pair (or fallback '?').
		var jisPair [2]byte
		isJISChar := false
		if allowMS {
			if col, ok := necSpecialRow13[r]; ok {
				jisPair = [2]byte{0x2d, col}
				isJISChar = true
			}
		}
		if !isJISChar {
			enc.Reset()
			b, err := enc.Bytes([]byte(string(r)))
			if err == nil && len(b) == 8 && b[0] == 0x1b && b[1] == '$' && b[2] == 'B' &&
				b[5] == 0x1b && b[6] == '(' && b[7] == 'B' {
				jisPair = [2]byte{b[3], b[4]}
				isJISChar = true
			}
		}
		if !isJISChar {
			needed := 1
			if inJIS {
				needed += 3
			}
			if len(cur)+needed > maxRawBytes && len(cur) > 0 {
				flush()
			}
			if inJIS {
				cur = append(cur, 0x1b, '(', 'B')
				inJIS = false
			}
			cur = append(cur, '?')
			continue
		}

		// When in JIS, we must also reserve 3 bytes for the closing ESC ( B!
		needed := 2 + 3 // 2 bytes char + 3 bytes closing ESC ( B
		if !inJIS {
			needed += 3 // 3 bytes opening ESC $ B
		}
		if len(cur)+needed > maxRawBytes && len(cur) > 0 {
			flush()
		}
		if !inJIS {
			cur = append(cur, 0x1b, '$', 'B')
			inJIS = true
		}
		cur = append(cur, jisPair[0], jisPair[1])
	}
	flush()
	return strings.Join(words, "\r\n ")
}

// decodeMIMEHeader decodes RFC 2047 encoded-words (including folded multi-line
// headers) into UTF-8, mirroring PHP's mb_decode_mimeheader.
func decodeMIMEHeader(text string) string {
	if !strings.Contains(text, "=?") {
		return text
	}
	// Unfold CRLF + single space/tab between encoded words.
	unfolded := strings.ReplaceAll(text, "\r\n ", " ")
	unfolded = strings.ReplaceAll(unfolded, "\r\n\t", " ")
	unfolded = strings.ReplaceAll(unfolded, "\n ", " ")

	dec := &mime.WordDecoder{
		CharsetReader: func(charset string, input io.Reader) (io.Reader, error) {
			raw, err := io.ReadAll(input)
			if err != nil {
				return nil, err
			}
			if isUTF8Charset(charset) {
				return bytes.NewReader(raw), nil
			}
			if isISO2022JP(charset) || isISO2022JPMS(charset) {
				s, err := decodeISO2022JP(raw)
				if err != nil {
					return nil, err
				}
				return strings.NewReader(s), nil
			}
			if enc := lookupEncoding(charset); enc != nil {
				s, err := enc.NewDecoder().String(string(raw))
				if err != nil {
					return nil, err
				}
				return strings.NewReader(s), nil
			}
			return nil, fmt.Errorf("unsupported charset %q", charset)
		},
	}
	decoded, err := dec.DecodeHeader(unfolded)
	if err != nil {
		return text
	}
	return decoded
}

// chunkSplitBase64 base64-encodes data and splits into lines of lineLen bytes
// terminated by end (matching PHP's chunk_split(base64_encode($data), 76, "\r\n")).
func chunkSplitBase64(data []byte, lineLen int, end string) string {
	encoded := base64.StdEncoding.EncodeToString(data)
	if encoded == "" {
		return end
	}
	if lineLen <= 0 {
		lineLen = 76
	}
	var sb strings.Builder
	sb.Grow(len(encoded) + (len(encoded)/lineLen+1)*len(end))
	for i := 0; i < len(encoded); i += lineLen {
		j := i + lineLen
		if j > len(encoded) {
			j = len(encoded)
		}
		sb.WriteString(encoded[i:j])
		sb.WriteString(end)
	}
	return sb.String()
}

// encodeQuotedPrintable encodes wire bytes using Go's mime/quotedprintable.
func encodeQuotedPrintable(wire string) string {
	var buf bytes.Buffer
	w := quotedprintable.NewWriter(&buf)
	_, _ = io.WriteString(w, wire)
	_ = w.Close()
	return buf.String()
}
