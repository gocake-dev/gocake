package view

import (
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // matches CakePHP placeholder HMAC-SHA1
	"encoding/hex"
	"html"
	"maps"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/gocake-dev/gocake/utility"
)

// TextHelper provides text formatting and auto-linking utilities for views,
// CakePHP's TextHelper.
type TextHelper struct {
	*BaseHelper
}

// NewTextHelper creates a TextHelper bound to v.
func NewTextHelper(v *View, config ...map[string]any) *TextHelper {
	var cfg map[string]any
	if len(config) > 0 {
		cfg = config[0]
	}
	h := &TextHelper{BaseHelper: NewBaseHelper(v, nil, cfg)}
	h.SetDependentHelpers(map[string]map[string]any{"Html": {}})
	return h
}

func (h *TextHelper) htmlHelper() *HtmlHelper {
	if h.view != nil {
		return h.view.Html()
	}
	return NewHtmlHelper(nil)
}

type linkPlaceholder struct {
	content  string
	envelope [2]string
}

func placeholderHash(s string) string {
	salt, _ := utility.Salt()
	mac := hmac.New(sha1.New, []byte(salt))
	_, _ = mac.Write([]byte(s))
	return "PLH_" + hex.EncodeToString(mac.Sum(nil)) + "_PLH"
}

var (
	reSchemeURL = regexp.MustCompile(`(?i)(?:https?|ftp|nntp)://[\p{L}0-9.\-_:]+(?:[/?][\p{L}0-9.\-_:/?=&>\[\]()#@+~!;,%]*)?`)
	reWwwURL    = regexp.MustCompile(`(?i)www\.[^\s\n% <]+`)
	reHasScheme = regexp.MustCompile(`(?i)^[a-z]+://`)
	reStripHTTP = regexp.MustCompile(`(?i)^https?://`)
	reEmailAddr = regexp.MustCompile(`(?i)[\p{L}0-9!#$%&'*+/=?^_` + "`" + `{|}~-]+(?:\.[\p{L}0-9!#$%&'*+/=?^_` + "`" + `{|}~-]+)*@[\p{L}0-9-]+(?:\.[\p{L}0-9-]+)+`)
	reDoubleBR  = regexp.MustCompile(`(?i)<br[^>]*>\s*<br[^>]*>`)
	reMultiNL   = regexp.MustCompile(`\n\n+`)
	reParaSplit = regexp.MustCompile(`\n\s*\n`)
	reEmptyPara = regexp.MustCompile(`<p>\s*</p>`)
)

func trimTrailingURLPunct(u string) (string, string) {
	// Match CakePHP's trailing char exclusion: [^-_:?>\[\(\@\+~!;<,.%\s]
	// and balanced parentheses/brackets.
	const badTrail = "-_:?>[(@+~!;<,.%"
	end := len(u)
	for end > 0 {
		c := u[end-1]
		if strings.IndexByte(badTrail, c) >= 0 {
			end--
			continue
		}
		if c == ')' && strings.Count(u[:end], "(") < strings.Count(u[:end], ")") {
			end--
			continue
		}
		if c == ']' && strings.Count(u[:end], "[") < strings.Count(u[:end], "]") {
			end--
			continue
		}
		if c == '>' {
			end--
			continue
		}
		break
	}
	return u[:end], u[end:]
}

func precededByAttrOrTag(text string, start int) bool {
	if start >= 6 && strings.EqualFold(text[start-6:start], `href="`) {
		return true
	}
	if start >= 5 && strings.EqualFold(text[start-5:start], `src="`) {
		return true
	}
	if start >= 2 && text[start-2:start] == `">` {
		return true
	}
	return false
}

// AutoLinkUrls turns URLs (http/https/ftp/nntp and www.*) in text into HTML
// anchor tags, TextHelper::autoLinkUrls.
func (h *TextHelper) AutoLinkUrls(text string, options ...map[string]any) string {
	opts := map[string]any{"escape": true}
	if len(options) > 0 {
		maps.Copy(opts, options[0])
	}
	placeholders := map[string]linkPlaceholder{}

	// 1. Replace scheme URLs (respecting href="/src="/"> and optional [<( ... ])> envelopes).
	var b strings.Builder
	pos := 0
	for _, loc := range reSchemeURL.FindAllStringIndex(text, -1) {
		start, end := loc[0], loc[1]
		if start < pos {
			continue
		}
		if precededByAttrOrTag(text, start) {
			continue
		}
		raw := text[start:end]
		// Check for left/right envelope like [http://...], (http://...), <http://...>
		var env [2]string
		envStart := start
		envEnd := end
		if start > pos {
			prev := text[start-1]
			var matchRight byte
			switch prev {
			case '[':
				matchRight = ']'
			case '(':
				matchRight = ')'
			case '<':
				matchRight = '>'
			}
			if matchRight != 0 && !precededByAttrOrTag(text, start-1) {
				if idx := strings.IndexByte(raw, matchRight); idx > 0 {
					env = [2]string{string(prev), string(matchRight)}
					envStart = start - 1
					envEnd = start + idx + 1
					raw = raw[:idx]
				} else if end < len(text) && text[end] == matchRight {
					env = [2]string{string(prev), string(matchRight)}
					envStart = start - 1
					envEnd = end + 1
				}
			}
		}
		var trail string
		if env[0] == "" {
			raw, trail = trimTrailingURLPunct(raw)
			envEnd = start + len(raw)
		}
		if raw == "" {
			continue
		}
		key := placeholderHash(raw)
		placeholders[key] = linkPlaceholder{content: raw, envelope: env}
		b.WriteString(text[pos:envStart])
		b.WriteString(key)
		_ = trail
		pos = envEnd
	}
	b.WriteString(text[pos:])
	text = b.String()

	// 2. Replace bare www.* URLs.
	b.Reset()
	pos = 0
	for _, loc := range reWwwURL.FindAllStringIndex(text, -1) {
		start, end := loc[0], loc[1]
		if start < pos {
			continue
		}
		if precededByAttrOrTag(text, start) {
			continue
		}
		// Skip if preceded by scheme or punctuation+word boundary.
		if start >= 7 && strings.EqualFold(text[start-7:start], "http://") ||
			start >= 8 && strings.EqualFold(text[start-8:start], "https://") ||
			start >= 6 && strings.EqualFold(text[start-6:start], "ftp://") ||
			start >= 7 && strings.EqualFold(text[start-7:start], "nntp://") {
			continue
		}
		if start > 0 {
			prev := text[start-1]
			if (prev >= 'a' && prev <= 'z') || (prev >= 'A' && prev <= 'Z') || (prev >= '0' && prev <= '9') || prev == '.' || prev == '@' || prev == '/' {
				continue
			}
		}
		raw := text[start:end]
		// Trim trailing punctuation (.,), etc.)
		for len(raw) > 0 {
			last := raw[len(raw)-1]
			if last == ',' || last == '.' || last == ')' || last == ';' || last == ':' || last == '!' || last == '?' {
				raw = raw[:len(raw)-1]
			} else {
				break
			}
		}
		if len(raw) <= 4 {
			continue
		}
		key := placeholderHash(raw)
		placeholders[key] = linkPlaceholder{content: raw}
		b.WriteString(text[pos:start])
		b.WriteString(key)
		pos = start + len(raw)
	}
	b.WriteString(text[pos:])
	text = b.String()

	escape, _ := opts["escape"].(bool)
	if escape {
		text = html.EscapeString(text)
	}

	return h.linkURLPlaceholders(text, placeholders, opts)
}

func (h *TextHelper) linkURLPlaceholders(text string, placeholders map[string]linkPlaceholder, htmlOpts map[string]any) string {
	if len(placeholders) == 0 {
		return text
	}
	htmlH := h.htmlHelper()
	linkOpts := maps.Clone(htmlOpts)
	delete(linkOpts, "maxLength")
	delete(linkOpts, "stripProtocol")
	delete(linkOpts, "ellipsis")

	pairs := make([]string, 0, len(placeholders)*2)
	for hash, item := range placeholders {
		label := prepareLinkLabel(item.content, htmlOpts)
		u := item.content
		if !reHasScheme.MatchString(u) {
			u = "http://" + u
		}
		anchor, _ := htmlH.Link(label, u, linkOpts)
		pairs = append(pairs, hash, item.envelope[0]+string(anchor)+item.envelope[1])
	}
	return strings.NewReplacer(pairs...).Replace(text)
}

func prepareLinkLabel(name string, opts map[string]any) string {
	if sp, ok := opts["stripProtocol"].(bool); ok && sp {
		name = reStripHTTP.ReplaceAllString(name, "")
	}
	if maxLen, ok := opts["maxLength"].(int); ok && maxLen > 0 {
		ellipsis := "…"
		if e, ok := opts["ellipsis"].(string); ok {
			ellipsis = e
		}
		limit := maxLen - utf8.RuneCountInString(ellipsis)
		runes := []rune(name)
		if len(runes) > limit && limit >= 0 {
			name = string(runes[:limit]) + ellipsis
		}
	}
	return name
}

// AutoLinkEmails converts email addresses in text into mailto: anchor tags,
// TextHelper::autoLinkEmails.
func (h *TextHelper) AutoLinkEmails(text string, options ...map[string]any) string {
	opts := map[string]any{"escape": true}
	if len(options) > 0 {
		maps.Copy(opts, options[0])
	}
	placeholders := map[string]linkPlaceholder{}
	var b strings.Builder
	pos := 0
	for _, loc := range reEmailAddr.FindAllStringIndex(text, -1) {
		start, end := loc[0], loc[1]
		if start < pos {
			continue
		}
		if start > 0 {
			prev := text[start-1]
			if prev != ' ' && prev != '\t' && prev != '\n' && prev != '\r' && prev != '(' && prev != '>' && prev != ';' {
				continue
			}
		}
		email := text[start:end]
		key := placeholderHash(email)
		placeholders[key] = linkPlaceholder{content: email}
		b.WriteString(text[pos:start])
		b.WriteString(key)
		pos = end
	}
	b.WriteString(text[pos:])
	text = b.String()

	if esc, _ := opts["escape"].(bool); esc {
		text = html.EscapeString(text)
	}
	if len(placeholders) == 0 {
		return text
	}
	htmlH := h.htmlHelper()
	pairs := make([]string, 0, len(placeholders)*2)
	for hash, item := range placeholders {
		anchor, _ := htmlH.Link(item.content, "mailto:"+item.content, opts)
		pairs = append(pairs, hash, item.envelope[0]+string(anchor)+item.envelope[1])
	}
	return strings.NewReplacer(pairs...).Replace(text)
}

// AutoLink converts both URLs and email addresses in text into anchor tags,
// TextHelper::autoLink.
func (h *TextHelper) AutoLink(text string, options ...map[string]any) string {
	var opts map[string]any
	if len(options) > 0 {
		opts = maps.Clone(options[0])
	} else {
		opts = map[string]any{}
	}
	text = h.AutoLinkUrls(text, opts)
	emailOpts := maps.Clone(opts)
	emailOpts["escape"] = false
	return h.AutoLinkEmails(text, emailOpts)
}

// AutoParagraph wraps double-newline-separated blocks in <p> tags and turns
// single line breaks into <br />\n, TextHelper::autoParagraph.
func (h *TextHelper) AutoParagraph(text string) string {
	if strings.TrimSpace(text) == "" {
		return text
	}
	t := reDoubleBR.ReplaceAllString(text+"\n", "\n\n")
	t = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(t)
	t = reMultiNL.ReplaceAllString(t, "\n\n")
	parts := reParaSplit.Split(t, -1)
	var out strings.Builder
	for _, p := range parts {
		if p == "" {
			continue
		}
		trimmed := strings.Trim(p, "\n")
		out.WriteString("<p>")
		out.WriteString(strings.ReplaceAll(trimmed, "\n", "<br />\n"))
		out.WriteString("</p>\n")
	}
	return reEmptyPara.ReplaceAllString(out.String(), "")
}

// Delegated Text utility methods matching CakePHP's TextHelper::__call.

// Truncate delegates to utility.Truncate.
func (h *TextHelper) Truncate(text string, length int, opts ...utility.TruncateOption) string {
	return utility.Truncate(text, length, opts...)
}

// Tail delegates to utility.Tail.
func (h *TextHelper) Tail(text string, length int, opts ...utility.TruncateOption) string {
	return utility.Tail(text, length, opts...)
}

// Excerpt delegates to utility.Excerpt.
func (h *TextHelper) Excerpt(text, phrase string, radius int, ellipsis string) string {
	return utility.Excerpt(text, phrase, radius, ellipsis)
}

// Highlight delegates to utility.Highlight.
func (h *TextHelper) Highlight(text string, phrases []string, opts ...utility.HighlightOption) (string, error) {
	return utility.Highlight(text, phrases, opts...)
}

// ToList delegates to utility.ToList.
func (h *TextHelper) ToList(list []string, and, separator string) string {
	return utility.ToList(list, and, separator)
}

// Slug delegates to utility.Slug.
func (h *TextHelper) Slug(s string, opts ...utility.SlugOption) string {
	return utility.Slug(s, opts...)
}
