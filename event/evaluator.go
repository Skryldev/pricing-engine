package event

import (
	"sort"

	"github.com/skryldev/pricing-engine"
)

// Windows returns the concrete occurrence windows of the event that intersect
// horizon, in ascending order. For RecurrenceNone this is the intersection of
// the period with the horizon; for yearly recurrence it is one window per
// anchor year (plus wrap neighbors). Windows are pure calendar computation.
func (e Event) Windows(horizon pricing.DateRange) ([]pricing.DateRange, error) {
	if err := horizon.Validate(); err != nil {
		return nil, err
	}
	var out []pricing.DateRange
	switch e.Recurrence.Kind {
	case RecurrenceNone:
		if ix, ok := e.Period.Intersection(horizon); ok {
			out = append(out, ix)
		}
	case RecurrenceYearlyGregorian:
		span := e.Period.Days() - 1
		for y := horizon.From.Year - 1; y <= horizon.To.Year+1; y++ {
			from := pricing.CalendarDate{Year: y, Month: e.Period.From.Month, Day: e.Period.From.Day}
			if !isRealDate(from) {
				continue // February 29 anchor in a non-leap year
			}
			to, err := from.AddDays(int(span))
			if err != nil {
				continue
			}
			if e.Recurrence.HasUntil && to.After(e.Recurrence.Until) {
				// Clip windows that extend past the recurrence horizon.
				if e.Recurrence.Until.Before(from) {
					continue
				}
				to = e.Recurrence.Until
			}
			window, err := pricing.NewDateRange(from, to)
			if err != nil {
				continue
			}
			if w, ok := window.Intersection(horizon); ok {
				out = append(out, w)
			}
		}
	default:
		return nil, pricing.NewValidationError("recurrence_kind_invalid", "event %q has an undefined recurrence kind", e.ID)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].From.Before(out[j].From) })
	return out, nil
}

// CoversWindow reports whether the event covers at least one date of w and,
// when true, returns up to maxSamples concrete covered dates in ascending
// order (bounded work even for multi-year windows).
func (e Event) CoversWindow(w pricing.DateRange, maxSamples int) (bool, []pricing.DateRange, error) {
	windows, err := e.Windows(w)
	if err != nil {
		return false, nil, err
	}
	if len(windows) == 0 {
		return false, nil, nil
	}
	if maxSamples > 0 {
		var samples []pricing.DateRange
		for _, win := range windows {
			ix, ok := win.Intersection(w)
			if !ok {
				continue
			}
			d := ix.From
			for d.OnOrBefore(ix.To) && len(samples) < maxSamples {
				samples = append(samples, pricing.DateRange{From: d, To: d})
				next, err := d.AddDays(1)
				if err != nil {
					return false, nil, err
				}
				d = next
			}
			if len(samples) >= maxSamples {
				break
			}
		}
		return true, samples, nil
	}
	return true, nil, nil
}

// CalendarIndex is a precomputed, deterministic lookup of which active events
// cover which local dates within a bounded horizon (a stay). It turns
// per-night event evaluation into O(1) map lookups with fully ordered output.
type CalendarIndex struct {
	horizon pricing.DateRange
	byDate  map[pricing.CalendarDate][]pricing.EventID
	ids     []pricing.EventID
}

// BuildCalendarIndex expands every active event over the horizon and builds
// the per-date coverage index. Duplicate event identifiers and invalid events
// are rejected; horizons longer than pricing.MaxExpandDays are rejected to
// bound expansion work. The input slice is never mutated.
func BuildCalendarIndex(events []Event, horizon pricing.DateRange) (*CalendarIndex, error) {
	if err := horizon.Validate(); err != nil {
		return nil, err
	}
	if horizon.Days() > pricing.MaxExpandDays {
		return nil, pricing.ErrDateRangeTooLarge
	}
	if err := ValidateEvents(events); err != nil {
		return nil, err
	}
	ix := &CalendarIndex{
		horizon: horizon,
		byDate:  make(map[pricing.CalendarDate][]pricing.EventID),
	}
	for _, e := range FilterActive(events) {
		windows, err := e.Windows(horizon)
		if err != nil {
			return nil, err
		}
		for _, w := range windows {
			d := w.From
			for d.OnOrBefore(w.To) {
				ix.byDate[d] = append(ix.byDate[d], e.ID)
				next, err := d.AddDays(1)
				if err != nil {
					return nil, err
				}
				d = next
			}
		}
		ix.ids = append(ix.ids, e.ID)
	}
	sort.Slice(ix.ids, func(i, j int) bool { return ix.ids[i] < ix.ids[j] })
	for d := range ix.byDate {
		sort.Slice(ix.byDate[d], func(i, j int) bool { return ix.byDate[d][i] < ix.byDate[d][j] })
	}
	return ix, nil
}

// Horizon returns the horizon the index was built for.
func (ix *CalendarIndex) Horizon() pricing.DateRange { return ix.horizon }

// EventsOn returns the sorted event IDs covering d (empty when none). The
// returned slice is a copy and safe to retain.
func (ix *CalendarIndex) EventsOn(d pricing.CalendarDate) []pricing.EventID {
	ids := ix.byDate[d]
	if len(ids) == 0 {
		return nil
	}
	out := make([]pricing.EventID, len(ids))
	copy(out, ids)
	return out
}

// Covers reports whether the event with the given ID covers d. Events that
// are inactive or unknown never cover any date.
func (ix *CalendarIndex) Covers(id pricing.EventID, d pricing.CalendarDate) bool {
	for _, e := range ix.byDate[d] {
		if e == id {
			return true
		}
	}
	return false
}

// CoversAny reports whether any of the given event IDs covers d.
func (ix *CalendarIndex) CoversAny(ids []pricing.EventID, d pricing.CalendarDate) bool {
	for _, id := range ids {
		if ix.Covers(id, d) {
			return true
		}
	}
	return false
}

// CoversAnyNight reports whether any of the given event IDs covers at least
// one night of the stay the index was built for.
func (ix *CalendarIndex) CoversAnyNight(ids []pricing.EventID) bool {
	for _, d := range sortedKeys(ix.byDate) {
		if ix.CoversAny(ids, d) {
			return true
		}
	}
	return false
}

// ActiveEventIDs returns all active event IDs present in the index, sorted.
func (ix *CalendarIndex) ActiveEventIDs() []pricing.EventID {
	out := make([]pricing.EventID, len(ix.ids))
	copy(out, ix.ids)
	return out
}

// sortedKeys returns the index's covered dates in ascending order so callers
// iterate deterministically.
func sortedKeys(m map[pricing.CalendarDate][]pricing.EventID) []pricing.CalendarDate {
	keys := make([]pricing.CalendarDate, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].Before(keys[j]) })
	return keys
}
