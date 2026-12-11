package view

import (
	"fmt"
	"maps"
	"strconv"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/i18n"
)

// TimeHelper formats and queries dates and times in views, CakePHP's
// TimeHelper.
type TimeHelper struct {
	*BaseHelper
}

// NewTimeHelper creates a TimeHelper bound to v. Config supports
// "outputTimezone" (*time.Location or IANA timezone string).
func NewTimeHelper(v *View, config ...map[string]any) *TimeHelper {
	var cfg map[string]any
	if len(config) > 0 {
		cfg = config[0]
	}
	return &TimeHelper{
		BaseHelper: NewBaseHelper(v, map[string]any{"outputTimezone": nil}, cfg),
	}
}

func (h *TimeHelper) resolveTZ(tz any) (*time.Location, error) {
	if tz == nil || tz == "" {
		tz = h.GetConfig("outputTimezone")
	}
	if tz == nil || tz == "" {
		return nil, nil
	}
	switch v := tz.(type) {
	case *time.Location:
		return v, nil
	case string:
		return time.LoadLocation(v)
	default:
		return nil, fmt.Errorf("time: invalid timezone %T", tz)
	}
}

func parseTimeInput(input any, tz *time.Location) (i18n.DateTime, error) {
	switch v := input.(type) {
	case nil:
		return i18n.Now(tz), nil
	case i18n.DateTime:
		if tz != nil {
			return v.In(tz), nil
		}
		return v, nil
	case *i18n.DateTime:
		if v == nil {
			return i18n.Now(tz), nil
		}
		if tz != nil {
			return v.In(tz), nil
		}
		return *v, nil
	case time.Time:
		dt := i18n.DateTimeFromTime(v)
		if tz != nil {
			return dt.In(tz), nil
		}
		return dt, nil
	case *time.Time:
		if v == nil {
			return i18n.Now(tz), nil
		}
		dt := i18n.DateTimeFromTime(*v)
		if tz != nil {
			return dt.In(tz), nil
		}
		return dt, nil
	case i18n.Date:
		t := time.Date(v.Year(), v.Month(), v.Day(), 0, 0, 0, 0, tzOrDefault(tz))
		return i18n.DateTimeFromTime(t), nil
	case database.Date:
		t := time.Date(v.Year, v.Month, v.Day, 0, 0, 0, 0, tzOrDefault(tz))
		return i18n.DateTimeFromTime(t), nil
	case int:
		return i18n.DateTimeFromTime(time.Unix(int64(v), 0).In(tzOrDefault(tz))), nil
	case int64:
		return i18n.DateTimeFromTime(time.Unix(v, 0).In(tzOrDefault(tz))), nil
	case string:
		if v == "" {
			return i18n.Now(tz), nil
		}
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return i18n.DateTimeFromTime(time.Unix(n, 0).In(tzOrDefault(tz))), nil
		}
		if tz != nil {
			return i18n.NewDateTime(v, tz)
		}
		return i18n.NewDateTime(v)
	default:
		return i18n.DateTime{}, fmt.Errorf("time: unsupported date value %T", input)
	}
}

func tzOrDefault(tz *time.Location) *time.Location {
	if tz != nil {
		return tz
	}
	return i18n.DefaultTimezone()
}

// FromString parses dateInput into an i18n.DateTime, optionally converting
// to timezone, TimeHelper::fromString.
func (h *TimeHelper) FromString(dateInput any, timezone ...any) (i18n.DateTime, error) {
	dt, err := parseTimeInput(dateInput, nil)
	if err != nil {
		return i18n.DateTime{}, err
	}
	if len(timezone) > 0 && timezone[0] != nil && timezone[0] != "" {
		loc, err := h.resolveTZ(timezone[0])
		if err != nil {
			return i18n.DateTime{}, err
		}
		if loc != nil {
			dt = dt.In(loc)
		}
	}
	return dt, nil
}

// Nice formats dateInput in a human-friendly localized format, TimeHelper::nice.
func (h *TimeHelper) Nice(dateInput any, timezone any, locale ...string) (string, error) {
	loc, err := h.resolveTZ(timezone)
	if err != nil {
		return "", err
	}
	dt, err := parseTimeInput(dateInput, nil)
	if err != nil {
		return "", err
	}
	l := ""
	if len(locale) > 0 {
		l = locale[0]
	}
	return dt.Nice(loc, l), nil
}

// IsToday reports whether dateInput is today, TimeHelper::isToday.
func (h *TimeHelper) IsToday(dateInput any, timezone ...any) (bool, error) {
	var tz any
	if len(timezone) > 0 {
		tz = timezone[0]
	}
	loc, err := h.resolveTZ(tz)
	if err != nil {
		return false, err
	}
	dt, err := parseTimeInput(dateInput, loc)
	if err != nil {
		return false, err
	}
	now := i18n.Now(dt.Location())
	return dt.Time().Year() == now.Time().Year() && dt.Time().YearDay() == now.Time().YearDay(), nil
}

// IsFuture reports whether dateInput is in the future, TimeHelper::isFuture.
func (h *TimeHelper) IsFuture(dateInput any, timezone ...any) (bool, error) {
	var tz any
	if len(timezone) > 0 {
		tz = timezone[0]
	}
	loc, err := h.resolveTZ(tz)
	if err != nil {
		return false, err
	}
	dt, err := parseTimeInput(dateInput, loc)
	if err != nil {
		return false, err
	}
	return dt.Time().After(i18n.Now(dt.Location()).Time()), nil
}

// IsPast reports whether dateInput is in the past, TimeHelper::isPast.
func (h *TimeHelper) IsPast(dateInput any, timezone ...any) (bool, error) {
	var tz any
	if len(timezone) > 0 {
		tz = timezone[0]
	}
	loc, err := h.resolveTZ(tz)
	if err != nil {
		return false, err
	}
	dt, err := parseTimeInput(dateInput, loc)
	if err != nil {
		return false, err
	}
	return dt.Time().Before(i18n.Now(dt.Location()).Time()), nil
}

// IsThisWeek reports whether dateInput falls in the current ISO week,
// TimeHelper::isThisWeek.
func (h *TimeHelper) IsThisWeek(dateInput any, timezone ...any) (bool, error) {
	var tz any
	if len(timezone) > 0 {
		tz = timezone[0]
	}
	loc, err := h.resolveTZ(tz)
	if err != nil {
		return false, err
	}
	dt, err := parseTimeInput(dateInput, loc)
	if err != nil {
		return false, err
	}
	y1, w1 := dt.Time().ISOWeek()
	y2, w2 := i18n.Now(dt.Location()).Time().ISOWeek()
	return y1 == y2 && w1 == w2, nil
}

// IsThisMonth reports whether dateInput falls in the current month,
// TimeHelper::isThisMonth.
func (h *TimeHelper) IsThisMonth(dateInput any, timezone ...any) (bool, error) {
	var tz any
	if len(timezone) > 0 {
		tz = timezone[0]
	}
	loc, err := h.resolveTZ(tz)
	if err != nil {
		return false, err
	}
	dt, err := parseTimeInput(dateInput, loc)
	if err != nil {
		return false, err
	}
	now := i18n.Now(dt.Location()).Time()
	return dt.Time().Year() == now.Year() && dt.Time().Month() == now.Month(), nil
}

// IsThisYear reports whether dateInput falls in the current year,
// TimeHelper::isThisYear.
func (h *TimeHelper) IsThisYear(dateInput any, timezone ...any) (bool, error) {
	var tz any
	if len(timezone) > 0 {
		tz = timezone[0]
	}
	loc, err := h.resolveTZ(tz)
	if err != nil {
		return false, err
	}
	dt, err := parseTimeInput(dateInput, loc)
	if err != nil {
		return false, err
	}
	return dt.Time().Year() == i18n.Now(dt.Location()).Time().Year(), nil
}

// WasYesterday reports whether dateInput was yesterday, TimeHelper::wasYesterday.
func (h *TimeHelper) WasYesterday(dateInput any, timezone ...any) (bool, error) {
	var tz any
	if len(timezone) > 0 {
		tz = timezone[0]
	}
	loc, err := h.resolveTZ(tz)
	if err != nil {
		return false, err
	}
	dt, err := parseTimeInput(dateInput, loc)
	if err != nil {
		return false, err
	}
	y := i18n.Now(dt.Location()).Time().AddDate(0, 0, -1)
	return dt.Time().Year() == y.Year() && dt.Time().YearDay() == y.YearDay(), nil
}

// IsTomorrow reports whether dateInput is tomorrow, TimeHelper::isTomorrow.
func (h *TimeHelper) IsTomorrow(dateInput any, timezone ...any) (bool, error) {
	var tz any
	if len(timezone) > 0 {
		tz = timezone[0]
	}
	loc, err := h.resolveTZ(tz)
	if err != nil {
		return false, err
	}
	dt, err := parseTimeInput(dateInput, loc)
	if err != nil {
		return false, err
	}
	tm := i18n.Now(dt.Location()).Time().AddDate(0, 0, 1)
	return dt.Time().Year() == tm.Year() && dt.Time().YearDay() == tm.YearDay(), nil
}

// ToQuarter returns the calendar quarter (1-4), TimeHelper::toQuarter.
func (h *TimeHelper) ToQuarter(dateInput any) (int, error) {
	dt, err := parseTimeInput(dateInput, nil)
	if err != nil {
		return 0, err
	}
	return dt.ToQuarter(), nil
}

// ToQuarterRange returns [startDate, endDate] in YYYY-MM-DD for the quarter,
// TimeHelper::toQuarterRange.
func (h *TimeHelper) ToQuarterRange(dateInput any) ([2]string, error) {
	dt, err := parseTimeInput(dateInput, nil)
	if err != nil {
		return [2]string{}, err
	}
	return dt.ToQuarterRange(), nil
}

// ToUnix returns the UNIX timestamp as a string, TimeHelper::toUnix.
func (h *TimeHelper) ToUnix(dateInput any, timezone ...any) (string, error) {
	var tz any
	if len(timezone) > 0 {
		tz = timezone[0]
	}
	loc, err := h.resolveTZ(tz)
	if err != nil {
		return "", err
	}
	dt, err := parseTimeInput(dateInput, loc)
	if err != nil {
		return "", err
	}
	return dt.ToUnixString(), nil
}

// ToAtom formats dateInput in RFC3339/Atom format, TimeHelper::toAtom.
func (h *TimeHelper) ToAtom(dateInput any, timezone ...any) (string, error) {
	var tz any
	if len(timezone) > 0 {
		tz = timezone[0]
	}
	loc, err := h.resolveTZ(tz)
	if err != nil {
		return "", err
	}
	dt, err := parseTimeInput(dateInput, nil)
	if err != nil {
		return "", err
	}
	if loc == nil {
		loc = i18n.DefaultTimezone()
	}
	return dt.In(loc).Time().Format(time.RFC3339), nil
}

// ToRss formats dateInput in RFC1123Z/RSS format, TimeHelper::toRss.
func (h *TimeHelper) ToRss(dateInput any, timezone ...any) (string, error) {
	var tz any
	if len(timezone) > 0 {
		tz = timezone[0]
	}
	loc, err := h.resolveTZ(tz)
	if err != nil {
		return "", err
	}
	dt, err := parseTimeInput(dateInput, nil)
	if err != nil {
		return "", err
	}
	if loc == nil {
		loc = i18n.DefaultTimezone()
	}
	return dt.In(loc).Time().Format("Mon, 02 Jan 2006 15:04:05 -0700"), nil
}

// GMT returns the UNIX timestamp string for dateInput, TimeHelper::gmt.
func (h *TimeHelper) GMT(dateInput ...any) (string, error) {
	var in any
	if len(dateInput) > 0 {
		in = dateInput[0]
	}
	dt, err := parseTimeInput(in, nil)
	if err != nil {
		return "", err
	}
	return dt.ToUnixString(), nil
}

// WasWithinLast reports whether dateInput fell within the last timeInterval
// (e.g. "6 hours", "2 days"), TimeHelper::wasWithinLast.
func (h *TimeHelper) WasWithinLast(timeInterval string, dateInput any, timezone ...any) (bool, error) {
	var tz any
	if len(timezone) > 0 {
		tz = timezone[0]
	}
	loc, err := h.resolveTZ(tz)
	if err != nil {
		return false, err
	}
	dt, err := parseTimeInput(dateInput, loc)
	if err != nil {
		return false, err
	}
	now := i18n.Now(dt.Location())
	past, err := i18n.NewDateTime("-"+timeInterval, dt.Location())
	if err != nil {
		return false, err
	}
	return !dt.Time().Before(past.Time()) && !dt.Time().After(now.Time()), nil
}

// IsWithinNext reports whether dateInput falls within the next timeInterval,
// TimeHelper::isWithinNext.
func (h *TimeHelper) IsWithinNext(timeInterval string, dateInput any, timezone ...any) (bool, error) {
	var tz any
	if len(timezone) > 0 {
		tz = timezone[0]
	}
	loc, err := h.resolveTZ(tz)
	if err != nil {
		return false, err
	}
	dt, err := parseTimeInput(dateInput, loc)
	if err != nil {
		return false, err
	}
	now := i18n.Now(dt.Location())
	future, err := i18n.NewDateTime("+"+timeInterval, dt.Location())
	if err != nil {
		return false, err
	}
	return !dt.Time().Before(now.Time()) && !dt.Time().After(future.Time()), nil
}

// TimeAgoInWords formats dateInput as a relative phrase, optionally wrapped
// in an HTML element when options["element"] is set, TimeHelper::timeAgoInWords.
func (h *TimeHelper) TimeAgoInWords(dateInput any, options ...map[string]any) (string, error) {
	opts := map[string]any{}
	if len(options) > 0 && options[0] != nil {
		maps.Copy(opts, options[0])
	}
	loc, err := h.resolveTZ(opts["timezone"])
	if err != nil {
		return "", err
	}
	dt, err := parseTimeInput(dateInput, nil)
	if err != nil {
		return "", err
	}
	if loc != nil {
		dt = dt.In(loc)
	}

	var elem map[string]any
	if rawElem := opts["element"]; rawElem != nil && rawElem != false && rawElem != "" {
		title := fmt.Sprint(dateInput)
		if s, ok := dateInput.(fmt.Stringer); ok {
			title = s.String()
		}
		elem = map[string]any{
			"tag":   "span",
			"class": "time-ago-in-words",
			"title": title,
		}
		switch e := rawElem.(type) {
		case string:
			elem["tag"] = e
		case map[string]any:
			maps.Copy(elem, e)
		}
	}

	var tao i18n.TimeAgoOptions
	if from, ok := opts["from"]; ok && from != nil {
		fdt, err := parseTimeInput(from, loc)
		if err != nil {
			return "", err
		}
		tao.From = &fdt
	}
	if end, ok := opts["end"].(string); ok {
		tao.End = end
	}
	if rel, ok := opts["relativeString"].(string); ok {
		tao.RelativeString = rel
	}
	if abs, ok := opts["absoluteString"].(string); ok {
		tao.AbsoluteString = abs
	}
	if acc, ok := opts["accuracy"].(string); ok {
		tao.AccuracyAll = acc
	} else if accMap, ok := opts["accuracy"].(map[string]string); ok {
		tao.Accuracy = accMap
	}
	if fmtSpec, ok := opts["format"].(i18n.DateFormatSpec); ok {
		tao.Format = &fmtSpec
	} else if fmtStr, ok := opts["format"].(string); ok && fmtStr != "" {
		spec := i18n.PatternFormat(fmtStr)
		tao.Format = &spec
	}

	relative := dt.TimeAgoInWords(tao)
	if elem != nil {
		tag, _ := elem["tag"].(string)
		if tag == "" {
			tag = "span"
		}
		return fmt.Sprintf("<%s%s>%s</%s>", tag, FormatAttributesMap(elem, "tag"), relative, tag), nil
	}
	return relative, nil
}

// Format is an alias for I18nFormat, TimeHelper::format.
func (h *TimeHelper) Format(date any, format any, invalid string, timezone ...any) (string, error) {
	return h.I18nFormat(date, format, invalid, timezone...)
}

// I18nFormat formats date with an Intl pattern or DateFormatSpec, returning
// invalid when date is nil or unparseable (if invalid != ""),
// TimeHelper::i18nFormat.
func (h *TimeHelper) I18nFormat(date any, format any, invalid string, timezone ...any) (string, error) {
	if date == nil {
		return invalid, nil
	}
	var tz any
	if len(timezone) > 0 {
		tz = timezone[0]
	}
	loc, err := h.resolveTZ(tz)
	if err != nil {
		if invalid != "" {
			return invalid, nil
		}
		return "", err
	}
	dt, err := parseTimeInput(date, nil)
	if err != nil {
		if invalid != "" {
			return invalid, nil
		}
		return "", err
	}
	var spec i18n.DateFormatSpec
	switch f := format.(type) {
	case nil:
	case i18n.DateFormatSpec:
		spec = f
	case string:
		spec = i18n.PatternFormat(f)
	case [2]i18n.DateStyle:
		spec = i18n.DateFormatSpec{DateStyle: f[0], TimeStyle: f[1]}
	}
	out, err := dt.I18nFormat(spec, loc, "")
	if err != nil {
		if invalid != "" {
			return invalid, nil
		}
		return "", err
	}
	return out, nil
}
