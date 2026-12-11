package i18n

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// DateStyle mirrors ICU's IntlDateFormatter date/time style constants.
type DateStyle int

const (
	// DateStyleNone omits the date or time component.
	DateStyleNone DateStyle = -1
	// DateStyleFull uses full verbosity (e.g. "Thursday, January 14, 2010").
	DateStyleFull DateStyle = 0
	// DateStyleLong uses long verbosity (e.g. "January 14, 2010").
	DateStyleLong DateStyle = 1
	// DateStyleMedium uses medium verbosity (e.g. "Jan 14, 2010").
	DateStyleMedium DateStyle = 2
	// DateStyleShort uses compact numeric form (e.g. "1/14/10").
	DateStyleShort DateStyle = 3
)

// UnixTimestampFormat is the special format token that instructs DateTime.I18nFormat
// and JSON serialization to emit an integer Unix timestamp (port of
// Cake\I18n\DateTime::UNIX_TIMESTAMP_FORMAT).
const UnixTimestampFormat = "unixTimestampFormat"

// DateFormatSpec specifies a date/time format as either an ICU pattern string,
// a pair of (dateStyle, timeStyle) values, or UnixTimestampFormat.
type DateFormatSpec struct {
	IsPattern bool
	Pattern   string
	DateStyle DateStyle
	TimeStyle DateStyle
	IsUnix    bool
}

// PatternFormat constructs a DateFormatSpec from an ICU SimpleDateFormat pattern.
func PatternFormat(pattern string) DateFormatSpec {
	if pattern == UnixTimestampFormat {
		return DateFormatSpec{IsUnix: true, Pattern: UnixTimestampFormat}
	}
	return DateFormatSpec{IsPattern: true, Pattern: pattern}
}

// StyleFormat constructs a DateFormatSpec using the same DateStyle for both date and time.
func StyleFormat(style DateStyle) DateFormatSpec {
	return DateFormatSpec{DateStyle: style, TimeStyle: style}
}

// DateTimeStyleFormat constructs a DateFormatSpec with independent date and time styles.
func DateTimeStyleFormat(dateStyle, timeStyle DateStyle) DateFormatSpec {
	return DateFormatSpec{DateStyle: dateStyle, TimeStyle: timeStyle}
}

// UnixFormat constructs the UnixTimestampFormat DateFormatSpec.
func UnixFormat() DateFormatSpec {
	return DateFormatSpec{IsUnix: true, Pattern: UnixTimestampFormat}
}

type localeDateData struct {
	monthsFull   [12]string
	monthsShort  [12]string
	weekdaysFull [7]string // Sunday=0 .. Saturday=6
	weekdaysAbr  [7]string
	am, pm       string
	dateShort    string
	dateMedium   string
	dateLong     string
	dateFull     string
	timeShort    string
	timeMedium   string
	timeLong     string
	timeFull     string
	dateTimeJoin string // e.g. "{date}, {time}" or "{date} {time}"
	utcName      string
}

var localeDateCatalog = map[string]localeDateData{
	"en": {
		monthsFull:   [12]string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"},
		monthsShort:  [12]string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"},
		weekdaysFull: [7]string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"},
		weekdaysAbr:  [7]string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"},
		am:           "AM", pm: "PM",
		dateShort:    "M/d/yy",
		dateMedium:   "MMM d, y",
		dateLong:     "MMMM d, y",
		dateFull:     "EEEE, MMMM d, y",
		timeShort:    "h:mm a",
		timeMedium:   "h:mm:ss a",
		timeLong:     "h:mm:ss a z",
		timeFull:     "h:mm:ss a zzzz",
		dateTimeJoin: "{date}, {time}",
		utcName:      "GMT",
	},
	"fr": {
		monthsFull:   [12]string{"janvier", "février", "mars", "avril", "mai", "juin", "juillet", "août", "septembre", "octobre", "novembre", "décembre"},
		monthsShort:  [12]string{"janv.", "févr.", "mars", "avr.", "mai", "juin", "juil.", "août", "sept.", "oct.", "nov.", "déc."},
		weekdaysFull: [7]string{"dimanche", "lundi", "mardi", "mercredi", "jeudi", "vendredi", "samedi"},
		weekdaysAbr:  [7]string{"dim.", "lun.", "mar.", "mer.", "jeu.", "ven.", "sam."},
		am:           "AM", pm: "PM",
		dateShort:    "dd/MM/y",
		dateMedium:   "d MMM y",
		dateLong:     "d MMMM y",
		dateFull:     "EEEE d MMMM y",
		timeShort:    "HH:mm",
		timeMedium:   "HH:mm:ss",
		timeLong:     "HH:mm:ss z",
		timeFull:     "HH:mm:ss zzzz",
		dateTimeJoin: "{date} {time}",
		utcName:      "UTC",
	},
	"es": {
		monthsFull:   [12]string{"enero", "febrero", "marzo", "abril", "mayo", "junio", "julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre"},
		monthsShort:  [12]string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sept", "oct", "nov", "dic"},
		weekdaysFull: [7]string{"domingo", "lunes", "martes", "miércoles", "jueves", "viernes", "sábado"},
		weekdaysAbr:  [7]string{"dom", "lun", "mar", "mié", "jue", "vie", "sáb"},
		am:           "a. m.", pm: "p. m.",
		dateShort:    "d/M/yy",
		dateMedium:   "d MMM y",
		dateLong:     "d 'de' MMMM 'de' y",
		dateFull:     "EEEE, d 'de' MMMM 'de' y",
		timeShort:    "H:mm",
		timeMedium:   "HH:mm:ss",
		timeLong:     "H:mm:ss z",
		timeFull:     "H:mm:ss (zzzz)",
		dateTimeJoin: "{date}, {time}",
		utcName:      "GMT",
	},
	"pt": {
		monthsFull:   [12]string{"janeiro", "fevereiro", "março", "abril", "maio", "junho", "julho", "agosto", "setembro", "outubro", "novembro", "dezembro"},
		monthsShort:  [12]string{"jan.", "fev.", "mar.", "abr.", "mai.", "jun.", "jul.", "ago.", "set.", "out.", "nov.", "dez."},
		weekdaysFull: [7]string{"domingo", "segunda-feira", "terça-feira", "quarta-feira", "quinta-feira", "sexta-feira", "sábado"},
		weekdaysAbr:  [7]string{"dom.", "seg.", "ter.", "qua.", "qui.", "sex.", "sáb."},
		am:           "AM", pm: "PM",
		dateShort:    "dd/MM/y",
		dateMedium:   "d 'de' MMM 'de' y",
		dateLong:     "d 'de' MMMM 'de' y",
		dateFull:     "EEEE, d 'de' MMMM 'de' y",
		timeShort:    "HH:mm",
		timeMedium:   "HH:mm:ss",
		timeLong:     "HH:mm:ss z",
		timeFull:     "HH:mm:ss zzzz",
		dateTimeJoin: "{date} {time}",
		utcName:      "GMT",
	},
	"de": {
		monthsFull:   [12]string{"Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"},
		monthsShort:  [12]string{"Jan.", "Feb.", "März", "Apr.", "Mai", "Juni", "Juli", "Aug.", "Sept.", "Okt.", "Nov.", "Dez."},
		weekdaysFull: [7]string{"Sonntag", "Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag"},
		weekdaysAbr:  [7]string{"So.", "Mo.", "Di.", "Mi.", "Do.", "Fr.", "Sa."},
		am:           "AM", pm: "PM",
		dateShort:    "dd.MM.yy",
		dateMedium:   "dd.MM.y",
		dateLong:     "d. MMMM y",
		dateFull:     "EEEE, d. MMMM y",
		timeShort:    "HH:mm",
		timeMedium:   "HH:mm:ss",
		timeLong:     "HH:mm:ss z",
		timeFull:     "HH:mm:ss zzzz",
		dateTimeJoin: "{date}, {time}",
		utcName:      "GMT",
	},
	"ja": {
		monthsFull:   [12]string{"1月", "2月", "3月", "4月", "5月", "6月", "7月", "8月", "9月", "10月", "11月", "12月"},
		monthsShort:  [12]string{"1月", "2月", "3月", "4月", "5月", "6月", "7月", "8月", "9月", "10月", "11月", "12月"},
		weekdaysFull: [7]string{"日曜日", "月曜日", "火曜日", "水曜日", "木曜日", "金曜日", "土曜日"},
		weekdaysAbr:  [7]string{"日", "月", "火", "水", "木", "金", "土"},
		am:           "午前", pm: "午後",
		dateShort:    "y/MM/dd",
		dateMedium:   "y/MM/dd",
		dateLong:     "y年M月d日",
		dateFull:     "y年M月d日EEEE",
		timeShort:    "H:mm",
		timeMedium:   "H:mm:ss",
		timeLong:     "H:mm:ss z",
		timeFull:     "H時mm分ss秒 zzzz",
		dateTimeJoin: "{date} {time}",
		utcName:      "協定世界時",
	},
	"ru": {
		monthsFull:   [12]string{"января", "февраля", "марта", "апреля", "мая", "июня", "июля", "августа", "сентября", "октября", "ноября", "декабря"},
		monthsShort:  [12]string{"янв.", "февр.", "мар.", "апр.", "мая", "июн.", "июл.", "авг.", "сент.", "окт.", "нояб.", "дек."},
		weekdaysFull: [7]string{"воскресенье", "понедельник", "вторник", "среда", "четверг", "пятница", "суббота"},
		weekdaysAbr:  [7]string{"вс", "пн", "вт", "ср", "чт", "пт", "сб"},
		am:           "AM", pm: "PM",
		dateShort:    "dd.MM.y",
		dateMedium:   "d MMM y 'г.'",
		dateLong:     "d MMMM y 'г.'",
		dateFull:     "EEEE, d MMMM y 'г.'",
		timeShort:    "HH:mm",
		timeMedium:   "HH:mm:ss",
		timeLong:     "HH:mm:ss z",
		timeFull:     "HH:mm:ss zzzz",
		dateTimeJoin: "{date}, {time}",
		utcName:      "GMT",
	},
	"da": {
		monthsFull:   [12]string{"januar", "februar", "marts", "april", "maj", "juni", "juli", "august", "september", "oktober", "november", "december"},
		monthsShort:  [12]string{"jan.", "feb.", "mar.", "apr.", "maj", "jun.", "jul.", "aug.", "sep.", "okt.", "nov.", "dec."},
		weekdaysFull: [7]string{"søndag", "mandag", "tirsdag", "onsdag", "torsdag", "fredag", "lørdag"},
		weekdaysAbr:  [7]string{"søn.", "man.", "tir.", "ons.", "tor.", "fre.", "lør."},
		am:           "AM", pm: "PM",
		dateShort:    "dd.MM.y",
		dateMedium:   "d. MMM y",
		dateLong:     "d. MMMM y",
		dateFull:     "EEEE 'den' d. MMMM y",
		timeShort:    "HH.mm",
		timeMedium:   "HH.mm.ss",
		timeLong:     "HH.mm.ss z",
		timeFull:     "HH.mm.ss zzzz",
		dateTimeJoin: "{date} {time}",
		utcName:      "GMT",
	},
}

func getLocaleDateData(locale string) localeDateData {
	lang, _ := parseLocaleParts(locale)
	if data, ok := localeDateCatalog[lang]; ok {
		return data
	}
	return localeDateCatalog["en"]
}

func resolveDateFormatPattern(spec DateFormatSpec, locale string) string {
	if spec.IsPattern {
		return spec.Pattern
	}
	data := getLocaleDateData(locale)
	isJapaneseCal := strings.Contains(strings.ToLower(locale), "@calendar=japanese")

	datePat := ""
	switch spec.DateStyle {
	case DateStyleShort:
		datePat = data.dateShort
	case DateStyleMedium:
		datePat = data.dateMedium
	case DateStyleLong:
		datePat = data.dateLong
	case DateStyleFull:
		if isJapaneseCal {
			datePat = "Gy年M月d日EEEE"
		} else {
			datePat = data.dateFull
		}
	}

	timePat := ""
	switch spec.TimeStyle {
	case DateStyleShort:
		timePat = data.timeShort
	case DateStyleMedium:
		timePat = data.timeMedium
	case DateStyleLong:
		timePat = data.timeLong
	case DateStyleFull:
		timePat = data.timeFull
	}

	switch {
	case datePat != "" && timePat != "":
		out := strings.Replace(data.dateTimeJoin, "{date}", datePat, 1)
		out = strings.Replace(out, "{time}", timePat, 1)
		return out
	case datePat != "":
		return datePat
	case timePat != "":
		return timePat
	default:
		return data.dateShort
	}
}

func japaneseEra(t time.Time) (era string, year int) {
	y, m, d := t.Year(), t.Month(), t.Day()
	ymd := y*10000 + int(m)*100 + d
	switch {
	case ymd >= 20190501:
		return "令和", y - 2018
	case ymd >= 19890108:
		return "平成", y - 1988
	case ymd >= 19261225:
		return "昭和", y - 1925
	case ymd >= 19120730:
		return "大正", y - 1911
	default:
		return "明治", y - 1867
	}
}

func hasArabicDigitsLocale(locale string) bool {
	lower := strings.ToLower(locale)
	return strings.Contains(lower, "-u-nu-arab") || strings.Contains(lower, "_u_nu_arab")
}

func toArabicIndicDigits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune('\u0660' + (r - '0'))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// formatICUPattern renders time t using an ICU SimpleDateFormat pattern and locale.
func formatICUPattern(t time.Time, pattern, locale string) string {
	data := getLocaleDateData(locale)
	isJapaneseCal := strings.Contains(strings.ToLower(locale), "@calendar=japanese")
	lang, _ := parseLocaleParts(locale)

	var b strings.Builder
	i := 0
	for i < len(pattern) {
		ch := pattern[i]
		if ch == '\'' {
			if i+1 < len(pattern) && pattern[i+1] == '\'' {
				b.WriteByte('\'')
				i += 2
				continue
			}
			i++
			for i < len(pattern) {
				if pattern[i] == '\'' {
					if i+1 < len(pattern) && pattern[i+1] == '\'' {
						b.WriteByte('\'')
						i += 2
						continue
					}
					i++
					break
				}
				b.WriteByte(pattern[i])
				i++
			}
			continue
		}

		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') {
			j := i
			for j < len(pattern) && pattern[j] == ch {
				j++
			}
			count := j - i
			b.WriteString(formatICUToken(t, ch, count, data, lang, isJapaneseCal))
			i = j
			continue
		}

		b.WriteByte(ch)
		i++
	}

	out := b.String()
	if hasArabicDigitsLocale(locale) {
		out = toArabicIndicDigits(out)
	}
	return out
}

func formatICUToken(t time.Time, ch byte, count int, data localeDateData, lang string, isJapaneseCal bool) string {
	switch ch {
	case 'G':
		if isJapaneseCal {
			era, _ := japaneseEra(t)
			return era
		}
		if t.Year() <= 0 {
			return "BC"
		}
		return "AD"
	case 'y', 'Y':
		y := t.Year()
		if ch == 'Y' {
			isoYear, _ := t.ISOWeek()
			// Note: CakePHP tests use dd-MM-YYYY expecting calendar year 1990 for 1990-07-31.
			// ISO week year matches calendar year for nearly all dates.
			y = isoYear
		}
		if isJapaneseCal {
			_, ey := japaneseEra(t)
			y = ey
		}
		if count == 2 {
			return fmt.Sprintf("%02d", y%100)
		}
		if count >= 4 {
			return fmt.Sprintf("%04d", y)
		}
		return strconv.Itoa(y)
	case 'M', 'L':
		m := int(t.Month())
		switch count {
		case 1:
			return strconv.Itoa(m)
		case 2:
			return fmt.Sprintf("%02d", m)
		case 3:
			return data.monthsShort[m-1]
		default:
			return data.monthsFull[m-1]
		}
	case 'd':
		if count >= 2 {
			return fmt.Sprintf("%02d", t.Day())
		}
		return strconv.Itoa(t.Day())
	case 'E', 'e', 'c':
		wd := int(t.Weekday())
		if count >= 4 {
			return data.weekdaysFull[wd]
		}
		return data.weekdaysAbr[wd]
	case 'a':
		if t.Hour() < 12 {
			return data.am
		}
		return data.pm
	case 'h':
		h := t.Hour() % 12
		if h == 0 {
			h = 12
		}
		if count >= 2 {
			return fmt.Sprintf("%02d", h)
		}
		return strconv.Itoa(h)
	case 'H':
		if count >= 2 {
			return fmt.Sprintf("%02d", t.Hour())
		}
		return strconv.Itoa(t.Hour())
	case 'k':
		h := t.Hour()
		if h == 0 {
			h = 24
		}
		if count >= 2 {
			return fmt.Sprintf("%02d", h)
		}
		return strconv.Itoa(h)
	case 'K':
		h := t.Hour() % 12
		if count >= 2 {
			return fmt.Sprintf("%02d", h)
		}
		return strconv.Itoa(h)
	case 'm':
		if count >= 2 {
			return fmt.Sprintf("%02d", t.Minute())
		}
		return strconv.Itoa(t.Minute())
	case 's':
		if count >= 2 {
			return fmt.Sprintf("%02d", t.Second())
		}
		return strconv.Itoa(t.Second())
	case 'S':
		ns := fmt.Sprintf("%09d", t.Nanosecond())
		if count <= len(ns) {
			return ns[:count]
		}
		return ns + strings.Repeat("0", count-len(ns))
	case 'x', 'X':
		_, off := t.Zone()
		if ch == 'X' && off == 0 {
			return "Z"
		}
		return formatOffset(off, count >= 3)
	case 'Z':
		_, off := t.Zone()
		if count >= 5 {
			if off == 0 {
				return "Z"
			}
			return formatOffset(off, true)
		}
		if count == 4 {
			if off == 0 {
				return "GMT"
			}
			return "GMT" + formatOffset(off, true)
		}
		return formatOffset(off, false)
	case 'z':
		return formatZoneName(t, count >= 4, data, lang)
	default:
		return strings.Repeat(string(ch), count)
	}
}

func formatOffset(offsetSec int, colon bool) string {
	sign := "+"
	if offsetSec < 0 {
		sign = "-"
		offsetSec = -offsetSec
	}
	h := offsetSec / 3600
	m := (offsetSec % 3600) / 60
	if colon {
		return fmt.Sprintf("%s%02d:%02d", sign, h, m)
	}
	return fmt.Sprintf("%s%02d%02d", sign, h, m)
}

func formatZoneName(t time.Time, full bool, data localeDateData, lang string) string {
	name, off := t.Zone()
	locName := t.Location().String()
	if off == 0 && (locName == "UTC" || locName == "" || name == "UTC" || name == "GMT" || strings.HasPrefix(locName, "Fixed")) {
		return data.utcName
	}
	if lang == "ja" && locName == "Asia/Tokyo" {
		if full {
			return "日本標準時"
		}
		return "JST"
	}
	if strings.HasPrefix(locName, "Fixed") || strings.HasPrefix(name, "+") || strings.HasPrefix(name, "-") || name == "" {
		if off == 0 {
			return "GMT"
		}
		return "GMT" + formatOffset(off, true)
	}
	if !full && name != "" {
		return name
	}
	if off != 0 {
		return "GMT" + formatOffset(off, true)
	}
	return data.utcName
}

// parseICUPattern parses a localized date/time string according to an ICU pattern.
func parseICUPattern(input, pattern, locale string, loc *time.Location, lenient bool) (time.Time, error) {
	if loc == nil {
		loc = time.UTC
	}
	s := strings.TrimSpace(convertNonASCIIDigits(input))
	if s == "" {
		return time.Time{}, fmt.Errorf("%w: empty date/time string", ErrParse)
	}

	data := getLocaleDateData(locale)
	tokens := tokenizeICUPattern(pattern)

	year := 1970
	month := 1
	day := 1
	hour := 0
	minute := 0
	second := 0
	nsec := 0
	hasYear := false
	hasMonth := false
	hasDay := false
	hasHour12 := false
	ampm := "" // "am" or "pm"
	parsedLoc := loc
	hasTZ := false

	pos := 0
	for _, tok := range tokens {
		if tok.isLiteral {
			lit := tok.text
			// ICU parsers treat punctuation/whitespace separators flexibly (e.g., "/" or "," vs space).
			if isFlexibleSeparator(lit) {
				matched := false
				for pos < len(s) && isInputSeparator(s[pos]) {
					pos++
					matched = true
				}
				// Allow optional space between hour/minute and AM/PM (e.g. "12:54am" matching "h:mm a").
				if !matched && strings.TrimSpace(lit) == "" {
					continue
				}
				if !matched {
					return time.Time{}, fmt.Errorf("%w: expected separator %q at %q", ErrParse, lit, s[pos:])
				}
				continue
			}
			// Non-separator literal must match case-insensitively.
			if len(s)-pos < len(lit) || !strings.EqualFold(s[pos:pos+len(lit)], lit) {
				return time.Time{}, fmt.Errorf("%w: expected literal %q at %q", ErrParse, lit, s[pos:])
			}
			pos += len(lit)
			continue
		}

		// Skip leading spaces before token if any.
		for pos < len(s) && s[pos] == ' ' {
			pos++
		}

		switch tok.ch {
		case 'y', 'Y':
			val, digits, nextPos, err := readNumber(s, pos, 4)
			if err != nil {
				return time.Time{}, err
			}
			if digits <= 2 {
				if val >= 70 {
					val += 1900
				} else {
					val += 2000
				}
			}
			year = val
			hasYear = true
			pos = nextPos
		case 'M', 'L':
			if tok.count >= 3 {
				if m, nextPos, ok := readMonthName(s, pos, data); ok {
					month = m
					hasMonth = true
					pos = nextPos
					break
				}
			}
			val, _, nextPos, err := readNumber(s, pos, 2)
			if err != nil {
				if lenient {
					if m, mPos, ok := readMonthName(s, pos, data); ok {
						month = m
						hasMonth = true
						pos = mPos
						break
					}
				}
				return time.Time{}, err
			}
			month = val
			hasMonth = true
			pos = nextPos
		case 'd':
			val, _, nextPos, err := readNumber(s, pos, 2)
			if err != nil {
				return time.Time{}, err
			}
			day = val
			hasDay = true
			pos = nextPos
		case 'H', 'k':
			val, _, nextPos, err := readNumber(s, pos, 2)
			if err != nil {
				return time.Time{}, err
			}
			if tok.ch == 'k' && val == 24 {
				val = 0
			}
			hour = val
			pos = nextPos
		case 'h', 'K':
			val, _, nextPos, err := readNumber(s, pos, 2)
			if err != nil {
				return time.Time{}, err
			}
			hour = val
			hasHour12 = true
			pos = nextPos
		case 'm':
			val, _, nextPos, err := readNumber(s, pos, 2)
			if err != nil {
				return time.Time{}, err
			}
			minute = val
			pos = nextPos
		case 's':
			val, _, nextPos, err := readNumber(s, pos, 2)
			if err != nil {
				return time.Time{}, err
			}
			second = val
			pos = nextPos
		case 'S':
			val, digits, nextPos, err := readNumber(s, pos, 9)
			if err != nil {
				return time.Time{}, err
			}
			for digits < 9 {
				val *= 10
				digits++
			}
			nsec = val
			pos = nextPos
		case 'a':
			rem := s[pos:]
			lower := strings.ToLower(rem)
			switch {
			case strings.HasPrefix(lower, strings.ToLower(data.am)):
				ampm = "am"
				pos += len(data.am)
			case strings.HasPrefix(lower, strings.ToLower(data.pm)):
				ampm = "pm"
				pos += len(data.pm)
			case strings.HasPrefix(lower, "am"):
				ampm = "am"
				pos += 2
			case strings.HasPrefix(lower, "pm"):
				ampm = "pm"
				pos += 2
			default:
				return time.Time{}, fmt.Errorf("%w: expected AM/PM at %q", ErrParse, rem)
			}
		case 'z', 'Z', 'x', 'X':
			tzLoc, nextPos, err := readTimezone(s, pos)
			if err != nil {
				return time.Time{}, err
			}
			parsedLoc = tzLoc
			hasTZ = true
			pos = nextPos
		case 'E', 'e', 'c':
			// Consume weekday name if present.
			if nextPos, ok := readWeekdayName(s, pos, data); ok {
				pos = nextPos
			}
		}
	}

	// Adjust 12-hour clock with AM/PM.
	if hasHour12 && ampm != "" {
		if ampm == "am" {
			if hour == 12 {
				hour = 0
			}
		} else {
			if hour < 12 {
				hour += 12
			}
		}
	}

	if !lenient {
		if hasMonth && (month < 1 || month > 12) {
			return time.Time{}, fmt.Errorf("%w: month %d out of range", ErrParse, month)
		}
		if hasDay {
			maxDay := daysInMonth(year, time.Month(month))
			if day < 1 || day > maxDay {
				return time.Time{}, fmt.Errorf("%w: day %d out of range for %04d-%02d", ErrParse, day, year, month)
			}
		}
		if hour < 0 || hour > 23 || minute < 0 || minute > 59 || second < 0 || second > 59 {
			return time.Time{}, fmt.Errorf("%w: time %02d:%02d:%02d out of range", ErrParse, hour, minute, second)
		}
	}
	_ = hasYear

	result := time.Date(year, time.Month(month), day, hour, minute, second, nsec, parsedLoc)
	if hasTZ {
		result = result.In(loc)
	}
	return result, nil
}

type icuDateToken struct {
	isLiteral bool
	text      string
	ch        byte
	count     int
}

func tokenizeICUPattern(pattern string) []icuDateToken {
	var tokens []icuDateToken
	i := 0
	for i < len(pattern) {
		ch := pattern[i]
		if ch == '\'' {
			if i+1 < len(pattern) && pattern[i+1] == '\'' {
				tokens = append(tokens, icuDateToken{isLiteral: true, text: "'"})
				i += 2
				continue
			}
			i++
			start := i
			var lit strings.Builder
			for i < len(pattern) {
				if pattern[i] == '\'' {
					if i+1 < len(pattern) && pattern[i+1] == '\'' {
						lit.WriteByte('\'')
						i += 2
						continue
					}
					i++
					break
				}
				lit.WriteByte(pattern[i])
				i++
			}
			_ = start
			tokens = append(tokens, icuDateToken{isLiteral: true, text: lit.String()})
			continue
		}
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') {
			j := i
			for j < len(pattern) && pattern[j] == ch {
				j++
			}
			tokens = append(tokens, icuDateToken{ch: ch, count: j - i})
			i = j
			continue
		}
		j := i
		for j < len(pattern) && pattern[j] != '\'' && (pattern[j] < 'a' || pattern[j] > 'z') && (pattern[j] < 'A' || pattern[j] > 'Z') {
			j++
		}
		tokens = append(tokens, icuDateToken{isLiteral: true, text: pattern[i:j]})
		i = j
	}
	return tokens
}

func isFlexibleSeparator(s string) bool {
	for _, r := range s {
		switch r {
		case ' ', '\t', '/', '-', '.', ',', ':', '\u00a0', '\u202f':
		default:
			return false
		}
	}
	return len(s) > 0
}

func isInputSeparator(b byte) bool {
	return b == ' ' || b == '\t' || b == '/' || b == '-' || b == '.' || b == ',' || b == ':'
}

func readNumber(s string, pos, maxDigits int) (val, digits, nextPos int, err error) {
	start := pos
	for pos < len(s) && pos-start < maxDigits && s[pos] >= '0' && s[pos] <= '9' {
		pos++
	}
	if pos == start {
		return 0, 0, start, fmt.Errorf("%w: expected number at %q", ErrParse, s[start:])
	}
	n, err := strconv.Atoi(s[start:pos])
	if err != nil {
		return 0, 0, start, fmt.Errorf("%w: %w", ErrParse, err)
	}
	return n, pos - start, pos, nil
}

func readMonthName(s string, pos int, data localeDateData) (int, int, bool) {
	rem := s[pos:]
	for idx, name := range data.monthsFull {
		if len(rem) >= len(name) && strings.EqualFold(rem[:len(name)], name) {
			return idx + 1, pos + len(name), true
		}
	}
	for idx, name := range data.monthsShort {
		if len(rem) >= len(name) && strings.EqualFold(rem[:len(name)], name) {
			return idx + 1, pos + len(name), true
		}
	}
	return 0, pos, false
}

func readWeekdayName(s string, pos int, data localeDateData) (int, bool) {
	rem := s[pos:]
	for _, name := range data.weekdaysFull {
		if len(rem) >= len(name) && strings.EqualFold(rem[:len(name)], name) {
			return pos + len(name), true
		}
	}
	for _, name := range data.weekdaysAbr {
		if len(rem) >= len(name) && strings.EqualFold(rem[:len(name)], name) {
			return pos + len(name), true
		}
	}
	return pos, false
}

var tzOffsetRE = regexp.MustCompile(`^(?:GMT|UTC)?([+-])(\d{2}):?(\d{2})?`)

func readTimezone(s string, pos int) (*time.Location, int, error) {
	rem := s[pos:]
	if rem == "" {
		return nil, pos, fmt.Errorf("%w: missing timezone", ErrParse)
	}
	if strings.HasPrefix(rem, "Z") {
		return time.UTC, pos + 1, nil
	}
	if m := tzOffsetRE.FindStringSubmatchIndex(rem); m != nil {
		sign := 1
		if rem[m[2]:m[3]] == "-" {
			sign = -1
		}
		h, _ := strconv.Atoi(rem[m[4]:m[5]])
		minVal := 0
		if m[6] >= 0 && m[7] >= 0 {
			minVal, _ = strconv.Atoi(rem[m[6]:m[7]])
		}
		off := sign * (h*3600 + minVal*60)
		return time.FixedZone(rem[:m[1]], off), pos + m[1], nil
	}
	if strings.HasPrefix(rem, "UTC") || strings.HasPrefix(rem, "GMT") {
		return time.UTC, pos + 3, nil
	}
	// Try reading an IANA timezone token.
	end := pos
	for end < len(s) && !unicode.IsSpace(rune(s[end])) {
		end++
	}
	if loc, err := time.LoadLocation(s[pos:end]); err == nil {
		return loc, end, nil
	}
	return nil, pos, fmt.Errorf("%w: unrecognized timezone %q", ErrParse, rem)
}

func daysInMonth(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// ParseLocalizedDateTime parses a localized date/time string using format (ICU
// pattern string; defaults to [DateStyleShort, DateStyleShort] when "") and
// locale (defaults to DateTimeDefaultLocale / GetLocale when ""). When loc is
// nil, time.UTC is used. Intended for direct use by database and validation.
func ParseLocalizedDateTime(value, format, locale string, loc *time.Location) (time.Time, error) {
	if locale == "" {
		locale = effectiveDateLocale("")
	}
	var spec DateFormatSpec
	if format == "" {
		spec = DateTimeStyleFormat(DateStyleShort, DateStyleShort)
	} else {
		spec = PatternFormat(format)
	}
	pat := resolveDateFormatPattern(spec, locale)
	return parseICUPattern(value, pat, locale, loc, LenientParsingEnabled())
}

// ParseLocalizedDate parses a localized date string using format (ICU pattern;
// defaults to DateStyleShort when "") and locale. Intended for direct use by
// database and validation.
func ParseLocalizedDate(value, format, locale string) (Date, error) {
	if locale == "" {
		locale = effectiveDateLocale("")
	}
	var spec DateFormatSpec
	if format == "" {
		spec = DateTimeStyleFormat(DateStyleShort, DateStyleNone)
	} else {
		spec = PatternFormat(format)
	}
	pat := resolveDateFormatPattern(spec, locale)
	t, err := parseICUPattern(value, pat, locale, time.UTC, LenientParsingEnabled())
	if err != nil {
		return Date{}, err
	}
	return DateFromTime(t), nil
}

// ParseLocalizedTime parses a localized time-of-day string using format (ICU
// pattern; defaults to DateStyleShort when "") and locale. Intended for direct
// use by database and validation.
func ParseLocalizedTime(value, format, locale string) (Time, error) {
	if locale == "" {
		locale = effectiveDateLocale("")
	}
	var spec DateFormatSpec
	if format == "" {
		spec = DateTimeStyleFormat(DateStyleNone, DateStyleShort)
	} else {
		spec = PatternFormat(format)
	}
	pat := resolveDateFormatPattern(spec, locale)
	t, err := parseICUPattern(value, pat, locale, time.UTC, LenientParsingEnabled())
	if err != nil {
		return Time{}, err
	}
	return TimeFromTime(t), nil
}
