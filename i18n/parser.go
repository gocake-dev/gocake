package i18n

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/leonelquinteros/gotext"
)

const (
	// PluralPrefix is prepended to msgid_plural keys parsed from PO files so
	// plural entries do not collide with singular entries sharing the same text
	// (mirrors CakePHP's Translator::PLURAL_PREFIX).
	PluralPrefix = "p:"

	moHeaderSize = 28
)

// FileParser parses a translation catalog file into Package message entries.
type FileParser interface {
	Parse(ctx context.Context, path string) (map[string]MessageEntry, error)
}

// PoFileParser parses GNU gettext .po files using github.com/leonelquinteros/gotext.
type PoFileParser struct{}

// Parse reads and parses the .po file at path.
func (PoFileParser) Parse(ctx context.Context, path string) (map[string]MessageEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%w: cannot open resource `%s`: %w", ErrInvalidResource, path, err)
	}
	return parsePOBytes(data), nil
}

// parsePOBytes parses PO data via gotext.NewPo and converts the resulting
// gotext Domain entries into CakePHP-compatible MessageEntry maps.
func parsePOBytes(data []byte) map[string]MessageEntry {
	po := gotext.NewPo()
	po.Parse(data)
	dom := po.GetDomain()
	return domainToMessages(dom, true)
}

// MoFileParser parses compiled GNU gettext .mo binary files using
// github.com/leonelquinteros/gotext.
type MoFileParser struct{}

// Parse reads and parses the .mo file at path.
func (MoFileParser) Parse(ctx context.Context, path string) (map[string]MessageEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%w: cannot open resource `%s`: %w", ErrInvalidResource, path, err)
	}
	if err := validateMOHeader(data); err != nil {
		return nil, err
	}
	mo := gotext.NewMo()
	mo.Parse(data)
	dom := mo.GetDomain()
	return domainToMessages(dom, false), nil
}

func validateMOHeader(data []byte) error {
	if len(data) < moHeaderSize {
		return fmt.Errorf("%w: invalid format for MO translations file", ErrInvalidResource)
	}
	magic := binary.LittleEndian.Uint32(data[:4])
	if magic != gotext.MoMagicLittleEndian && magic != gotext.MoMagicBigEndian {
		return fmt.Errorf("%w: invalid format for MO translations file", ErrInvalidResource)
	}
	return nil
}

// domainToMessages converts a parsed gotext.Domain into CakePHP MessageEntry maps.
// When prefixPlurals is true (PO files), plural keys are stored under PluralPrefix + pluralID.
func domainToMessages(dom *gotext.Domain, prefixPlurals bool) map[string]MessageEntry {
	messages := make(map[string]MessageEntry)

	// Collect bare (uncontextualized) translations first in deterministic key order.
	bare := dom.GetTranslations()
	bareKeys := make([]string, 0, len(bare))
	for k := range bare {
		bareKeys = append(bareKeys, k)
	}
	slices.Sort(bareKeys)
	for _, k := range bareKeys {
		addGotextTranslation(messages, "", bare[k], prefixPlurals)
	}

	// Collect contextualized translations in deterministic order.
	ctxMap := dom.GetCtxTranslations()
	ctxNames := make([]string, 0, len(ctxMap))
	for c := range ctxMap {
		ctxNames = append(ctxNames, c)
	}
	slices.Sort(ctxNames)
	for _, ctxName := range ctxNames {
		entries := ctxMap[ctxName]
		keys := make([]string, 0, len(entries))
		for k := range entries {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			addGotextTranslation(messages, ctxName, entries[k], prefixPlurals)
		}
	}

	return messages
}

func addGotextTranslation(messages map[string]MessageEntry, msgCtx string, tr *gotext.Translation, prefixPlurals bool) {
	if tr == nil || (tr.ID == "" && tr.PluralID == "") {
		return
	}

	singularKey := tr.ID
	singularVal := tr.Trs[0]

	entry := messages[singularKey]
	entry.setContext(msgCtx, ContextValue{Singular: singularVal}, false)
	messages[singularKey] = entry

	if tr.PluralID != "" {
		maxIdx := 0
		for idx := range tr.Trs {
			if idx > maxIdx {
				maxIdx = idx
			}
		}
		forms := make([]string, maxIdx+1)
		for idx, val := range tr.Trs {
			if idx >= 0 && idx < len(forms) {
				forms[idx] = val
			}
		}
		pluralKey := tr.PluralID
		if prefixPlurals {
			pluralKey = PluralPrefix + pluralKey
		}
		pEntry := messages[pluralKey]
		pEntry.setContext(msgCtx, ContextValue{Plural: forms, IsPlural: true}, true)
		messages[pluralKey] = pEntry
	}
}

// ParseFile parses a .po or .mo file inferred from its extension ("po" or "mo").
func ParseFile(ctx context.Context, path, ext string) (map[string]MessageEntry, error) {
	switch strings.ToLower(strings.TrimPrefix(ext, ".")) {
	case "po":
		return PoFileParser{}.Parse(ctx, path)
	case "mo":
		return MoFileParser{}.Parse(ctx, path)
	default:
		return nil, fmt.Errorf("%w: unknown parser extension `%s`", ErrNotFound, ext)
	}
}
