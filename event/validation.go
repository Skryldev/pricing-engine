package event

import (
	"sort"

	"github.com/skryldev/pricing-engine"
)

// ValidateEvents validates a snapshot of events as a whole: every event must
// be individually valid and identifiers must be unique. It is the engine's
// defense against ambiguous snapshots - duplicates are never silently
// collapsed.
func ValidateEvents(events []Event) error {
	seen := make(map[pricing.EventID]struct{}, len(events))
	for _, e := range events {
		if err := e.Validate(); err != nil {
			return err
		}
		if _, dup := seen[e.ID]; dup {
			return pricing.NewValidationError("duplicate_event_id",
				"event snapshot contains duplicate id %q", e.ID)
		}
		seen[e.ID] = struct{}{}
	}
	return nil
}

// FilterActive returns the active events in a deterministic order (sorted by
// ID). The input slice is never mutated.
func FilterActive(events []Event) []Event {
	out := make([]Event, 0, len(events))
	for _, e := range events {
		if e.Active {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
