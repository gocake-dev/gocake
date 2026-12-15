package view

import (
	"cmp"
	"context"
	"html/template"
	"slices"
	"strings"
)

// SlotContribution defines one fragment contributed to a named UI slot on
// Templates. Provide either Render (for a lightweight inline renderer) or
// Cell (a registered cell name such as "Billing.Sidebar"; Action defaults to
// "display").
type SlotContribution struct {
	// Priority orders contributions within a slot: lower values render first,
	// with ties broken by registration order.
	Priority int
	// Cell names a registered view cell (for example "Notes.Timeline" or
	// "Billing.Summary").
	Cell string
	// Action optionally names the cell action to execute (defaults to "display").
	Action string
	// Render is a lightweight inline alternative to a full Cell.
	Render func(ctx context.Context, v *View, args ...any) (template.HTML, error)
}

type slotEntry struct {
	contrib SlotContribution
	seq     uint64
}

// RegisterSlot registers contrib under slotName on s and returns s for
// chaining. Contributions are rendered in ascending Priority order with ties
// broken by registration order. RegisterSlot is safe for concurrent use.
func (s *Templates) RegisterSlot(slotName string, contrib SlotContribution) *Templates {
	if s == nil || slotName == "" {
		return s
	}
	if contrib.Render == nil && contrib.Cell == "" {
		return s
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.slots == nil {
		s.slots = map[string][]slotEntry{}
	}
	s.slotSeq++
	entries := append(s.slots[slotName], slotEntry{contrib: contrib, seq: s.slotSeq})
	slices.SortFunc(entries, func(a, b slotEntry) int {
		if c := cmp.Compare(a.contrib.Priority, b.contrib.Priority); c != 0 {
			return c
		}
		return cmp.Compare(a.seq, b.seq)
	})
	s.slots[slotName] = entries
	return s
}

// HasSlot reports whether slotName has at least one registered contribution.
func (s *Templates) HasSlot(slotName string) bool {
	if s == nil || slotName == "" {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.slots[slotName]) > 0
}

// SlotContributions returns a sorted copy of all contributions registered for
// slotName.
func (s *Templates) SlotContributions(slotName string) []SlotContribution {
	if s == nil || slotName == "" {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	entries := s.slots[slotName]
	if len(entries) == 0 {
		return nil
	}
	out := make([]SlotContribution, len(entries))
	for i, e := range entries {
		out[i] = e.contrib
	}
	return out
}

// HasSlot reports whether slotName has any registered contributions on v's
// Templates. Templates call it via {{hasSlot "name"}} to omit wrapper markup
// when a slot is empty.
func (v *View) HasSlot(slotName string) bool {
	if v == nil || v.templates == nil {
		return false
	}
	return v.templates.HasSlot(slotName)
}

// Slot renders all contributions registered for slotName in priority order
// and concatenates their HTML output. When nothing is registered for slotName,
// it returns empty HTML without error.
func (v *View) Slot(ctx context.Context, slotName string, args ...any) (template.HTML, error) {
	if v == nil || v.templates == nil || slotName == "" {
		return "", nil
	}
	contribs := v.templates.SlotContributions(slotName)
	if len(contribs) == 0 {
		return "", nil
	}
	var b strings.Builder
	for _, c := range contribs {
		var (
			part template.HTML
			err  error
		)
		if c.Render != nil {
			part, err = c.Render(ctx, v, args...)
		} else if c.Cell != "" {
			spec := c.Cell
			if c.Action != "" && !strings.Contains(spec, "::") {
				spec += "::" + c.Action
			}
			part, err = renderCellHTML(ctx, v, spec, args...)
		}
		if err != nil {
			return "", err
		}
		b.WriteString(string(part))
	}
	return template.HTML(b.String()), nil //nolint:gosec // concatenated from template.HTML slot contributions
}
