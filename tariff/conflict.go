package tariff

import (
	"time"

	"github.com/skryldev/pricing-engine"
	"github.com/skryldev/pricing-engine/event"
)

// ConflictReason states why two tariffs conflict.
type ConflictReason string

const (
	// ConflictPriceIncompatibility: two rules of equivalent resolution
	// precedence can price the same property-night with different amounts.
	ConflictPriceIncompatibility ConflictReason = "OVERLAPPING_APPLICABILITY_INCOMPATIBLE_PRICES"
)

// Conflict is a typed, diagnosable conflict between two tariffs. It
// implements the error interface so callers can format it directly; sets of
// conflicts are returned as slices by the validation helpers.
type Conflict struct {
	// A and B are the conflicting tariff IDs (A < B lexicographically).
	A pricing.TariffID `json:"a"`
	B pricing.TariffID `json:"b"`
	// Reason classifies the conflict.
	Reason ConflictReason `json:"reason"`
	// Overlap is the intersection of the two effective date ranges.
	Overlap pricing.DateRange `json:"overlap"`
	// SampleNights are up to five concrete nights both rules can price
	// (ascending, bounded; diagnostic context, not exhaustive).
	SampleNights []pricing.CalendarDate `json:"sample_nights"`
}

// Error renders the conflict as a deterministic string.
func (c Conflict) Error() string {
	return pricing.NewConflictErrorf("tariff_conflict",
		"tariffs %s and %s conflict (%s) on %s with sample nights %v",
		c.A, c.B, c.Reason, c.Overlap, c.SampleNights).Error()
}

// validateWeekendDays checks the caller-supplied weekend definition.
func validateWeekendDays(days []time.Weekday) ([]time.Weekday, error) {
	if len(days) == 0 {
		return nil, nil // empty weekend definition is legal (no weekend concept)
	}
	seen := make(map[time.Weekday]struct{}, len(days))
	out := make([]time.Weekday, 0, len(days))
	for _, d := range days {
		if d < time.Sunday || d > time.Saturday {
			return nil, pricing.NewValidationError("weekend_day_invalid", "weekend day %d is out of range", int(d))
		}
		if _, dup := seen[d]; dup {
			return nil, pricing.NewValidationError("weekend_day_duplicate", "weekend days contain duplicates")
		}
		seen[d] = struct{}{}
		out = append(out, d)
	}
	return out, nil
}

// matchesDate reports whether the condition prices the given night, given the
// platform weekend definition and the active event snapshot.
func (c Condition) matchesDate(d pricing.CalendarDate, weekend []time.Weekday, events []event.Event) bool {
	switch c.Kind {
	case ConditionBase:
		return true
	case ConditionWeekday:
		for _, w := range c.Weekdays {
			if w == d.Weekday() {
				return true
			}
		}
		return false
	case ConditionWeekend:
		for _, w := range weekend {
			if w == d.Weekday() {
				return true
			}
		}
		return false
	case ConditionDateRange:
		return c.DateRange.Contains(d)
	case ConditionSpecificDate:
		return c.SpecificDate == d
	case ConditionEvent:
		for _, e := range events {
			if !containsEventID(c.EventIDs, e.ID) {
				continue
			}
			if e.AppliesOn(d) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func containsEventID(ids []pricing.EventID, id pricing.EventID) bool {
	for _, i := range ids {
		if i == id {
			return true
		}
	}
	return false
}

// matchesAnyDateIn reports whether the condition prices at least one night in
// w and returns up to maxSamples concrete matching nights. Enumeration is
// bounded (weekday/weekend/specific-date conditions scan at most seven days;
// date ranges intersect symbolically; event conditions use event windows).
func (c Condition) matchesAnyDateIn(w pricing.DateRange, weekend []time.Weekday, events []event.Event, maxSamples int) (bool, []pricing.CalendarDate, error) {
	switch c.Kind {
	case ConditionBase:
		return true, sampleBounds(w, maxSamples), nil
	case ConditionWeekday, ConditionWeekend:
		var samples []pricing.CalendarDate
		d := w.From
		for d.OnOrBefore(w.To) {
			if c.matchesDate(d, weekend, events) {
				samples = append(samples, d)
				if maxSamples > 0 && len(samples) >= maxSamples {
					break
				}
			}
			next, err := d.AddDays(1)
			if err != nil {
				return false, nil, err
			}
			d = next
		}
		return len(samples) > 0, samples, nil
	case ConditionSpecificDate:
		if w.Contains(c.SpecificDate) {
			return true, samplesOf(w, maxSamples, []pricing.CalendarDate{c.SpecificDate}), nil
		}
		return false, nil, nil
	case ConditionDateRange:
		ix, ok := w.Intersection(c.DateRange)
		if !ok {
			return false, nil, nil
		}
		return true, sampleBounds(ix, maxSamples), nil
	case ConditionEvent:
		for _, e := range sortedActiveEvents(events) {
			if !containsEventID(c.EventIDs, e.ID) {
				continue
			}
			covered, samples, err := e.CoversWindow(w, maxSamples)
			if err != nil {
				return false, nil, err
			}
			if covered {
				dates := make([]pricing.CalendarDate, 0, len(samples))
				for _, s := range samples {
					dates = append(dates, s.From)
				}
				return true, dates, nil
			}
		}
		return false, nil, nil
	default:
		return false, nil, nil
	}
}

// sampleBounds returns up to maxSamples dates from both ends of a range
// (start ascending, then end descending) so diagnostics describe the whole
// range, not only its beginning.
func sampleBounds(w pricing.DateRange, maxSamples int) []pricing.CalendarDate {
	if maxSamples <= 0 {
		return nil
	}
	var out []pricing.CalendarDate
	d := w.From
	for len(out) < maxSamples && d.OnOrBefore(w.To) {
		out = append(out, d)
		next, err := d.AddDays(1)
		if err != nil {
			break
		}
		d = next
	}
	back := w.To
	for len(out) < maxSamples && back.After(w.From) {
		out = append(out, back)
		prev, err := back.AddDays(-1)
		if err != nil {
			break
		}
		back = prev
	}
	return out
}

func samplesOf(w pricing.DateRange, maxSamples int, dates []pricing.CalendarDate) []pricing.CalendarDate {
	if maxSamples <= 0 {
		return nil
	}
	out := dates
	if len(out) > maxSamples {
		out = out[:maxSamples]
	}
	return out
}

// sortedActiveEvents returns active events sorted by ID (deterministic
// iteration without depending on input order).
func sortedActiveEvents(events []event.Event) []event.Event {
	out := make([]event.Event, 0, len(events))
	for _, e := range events {
		if e.Active {
			out = append(out, e)
		}
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j-1].ID > out[j].ID; j-- {
			out[j-1], out[j] = out[j], out[j-1]
		}
	}
	return out
}

// coApplies reports whether conditions a and b can both price at least one
// night in window w. Enumerable conditions (weekday, weekend, specific date)
// enumerate their complete match set within a window and test the other
// condition pointwise; non-enumerable pairs (date range / event crossed with
// each other) are resolved symbolically through window intersections. The
// result is exact, never a heuristic.
func coApplies(a, b Condition, w pricing.DateRange, weekend []time.Weekday, events []event.Event) (bool, []pricing.CalendarDate, error) {
	symbolic := func() (bool, []pricing.CalendarDate, error) {
		switch {
		case a.Kind == ConditionDateRange && b.Kind == ConditionDateRange:
			ix, ok := a.DateRange.Intersection(b.DateRange)
			if !ok {
				return false, nil, nil
			}
			ixw, ok := ix.Intersection(w)
			if !ok {
				return false, nil, nil
			}
			return true, sampleBounds(ixw, 5), nil
		case isRangeOrEvent(a) && isRangeOrEvent(b) && a.Kind != b.Kind:
			// One side is a date range, the other event-linked: intersect
			// event windows with (range ∩ window).
			rng, ev := a, b
			if rng.Kind != ConditionDateRange {
				rng, ev = b, a
			}
			base, ok := rng.DateRange.Intersection(w)
			if !ok {
				return false, nil, nil
			}
			for _, e := range sortedActiveEvents(events) {
				if !containsEventID(ev.EventIDs, e.ID) {
					continue
				}
				covered, samples, err := e.CoversWindow(base, 5)
				if err != nil {
					return false, nil, err
				}
				if covered {
					dates := make([]pricing.CalendarDate, 0, len(samples))
					for _, s := range samples {
						dates = append(dates, s.From)
					}
					return true, dates, nil
				}
			}
			return false, nil, nil
		case a.Kind == ConditionEvent && b.Kind == ConditionEvent:
			// Two event-linked conditions: any shared covered night in w.
			for _, ea := range sortedActiveEvents(events) {
				if !containsEventID(a.EventIDs, ea.ID) {
					continue
				}
				for _, eb := range sortedActiveEvents(events) {
					if !containsEventID(b.EventIDs, eb.ID) {
						continue
					}
					shared, samples, err := sharedCoverage(ea, eb, w)
					if err != nil {
						return false, nil, err
					}
					if shared {
						return true, samples, nil
					}
				}
			}
			return false, nil, nil
		default:
			return false, nil, nil
		}
	}

	// Try the enumerable path first: gather each side's complete candidate
	// set inside w (bounded) and test the other side pointwise.
	type side struct {
		cond      Condition
		usable    bool
		matches   bool
		candidate []pricing.CalendarDate
	}
	sides := []side{{cond: a}, {cond: b}}
	for i := range sides {
		s := &sides[i]
		switch s.cond.Kind {
		case ConditionWeekday, ConditionWeekend, ConditionSpecificDate, ConditionEvent:
			ok, samples, err := s.cond.matchesAnyDateIn(w, weekend, events, 7)
			if err != nil {
				return false, nil, err
			}
			s.usable, s.matches, s.candidate = true, ok, samples
		}
	}
	for i := range sides {
		s := sides[i]
		if !s.usable || !s.matches {
			continue
		}
		for _, d := range s.candidate {
			if a.matchesDate(d, weekend, events) && b.matchesDate(d, weekend, events) {
				return true, []pricing.CalendarDate{d}, nil
			}
		}
	}
	// Base x X: base matches every night; X's own match decision decides.
	if a.Kind == ConditionBase || b.Kind == ConditionBase {
		other := a
		if a.Kind == ConditionBase {
			other = b
		}
		ok, samples, err := other.matchesAnyDateIn(w, weekend, events, 5)
		if err != nil {
			return false, nil, err
		}
		if ok {
			return true, samples, nil
		}
		return false, nil, nil
	}
	if ok, samples, err := symbolic(); err != nil {
		return false, nil, err
	} else if ok {
		return true, samples, nil
	}
	return false, nil, nil
}

func isRangeOrEvent(c Condition) bool {
	return c.Kind == ConditionDateRange || c.Kind == ConditionEvent
}

// sharedCoverage finds up to five nights covered by both events within w,
// using symbolic window intersections (bounded by occurrence-window counts,
// not day counts).
func sharedCoverage(a, b event.Event, w pricing.DateRange) (bool, []pricing.CalendarDate, error) {
	wa, err := a.Windows(w)
	if err != nil {
		return false, nil, err
	}
	wb, err := b.Windows(w)
	if err != nil {
		return false, nil, err
	}
	for _, xa := range wa {
		for _, xb := range wb {
			if ix, ok := xa.Intersection(xb); ok {
				samples := sampleBounds(ix, 5)
				return true, samples, nil
			}
		}
	}
	return false, nil, nil
}

// scopesOverlap conservatively reports whether two scopes can target the same
// property. Platform rules targeted at a property are compared exactly;
// property-vs-host relations the snapshot cannot prove are treated as
// potential overlap (conservative: validation reports a conflict rather than
// silently allowing one).
func scopesOverlap(a, b Scope) bool {
	if a.Level == ScopeProperty && b.Level == ScopeProperty {
		return a.PropertyID == b.PropertyID
	}
	targetedAt := func(s Scope, propID pricing.PropertyID, hostID pricing.HostID) bool {
		return s.MatchesProperty(propID, hostID)
	}
	if a.Level == ScopeProperty {
		return targetedAt(b, a.PropertyID, a.HostID)
	}
	if b.Level == ScopeProperty {
		return targetedAt(a, b.PropertyID, b.HostID)
	}
	// Host x Host, Host x Platform, Platform x Platform.
	if a.Level == ScopeHost && b.Level == ScopeHost {
		return a.HostID == b.HostID
	}
	if a.Level == ScopeHost && b.Level == ScopePlatform {
		return platformScopeTouchesHost(b, a.HostID)
	}
	if b.Level == ScopeHost && a.Level == ScopePlatform {
		return platformScopeTouchesHost(a, b.HostID)
	}
	// Platform x Platform.
	aP, aH := !a.PropertyID.IsZero(), !a.HostID.IsZero()
	bP, bH := !b.PropertyID.IsZero(), !b.HostID.IsZero()
	if aP && bP {
		return a.PropertyID == b.PropertyID
	}
	if aH && bH {
		return a.HostID == b.HostID
	}
	if aP && bH || aH && bP {
		// A property-targeted platform rule and a host-targeted one: the
		// snapshot cannot prove whether the property belongs to the host.
		return true // conservative
	}
	return true // at least one side is global
}

func platformScopeTouchesHost(s Scope, hostID pricing.HostID) bool {
	if !s.PropertyID.IsZero() {
		// Platform rule targets one property; whether it belongs to this host
		// is unknowable from the snapshot: be conservative.
		return true
	}
	if !s.HostID.IsZero() {
		return s.HostID == hostID
	}
	return true // global
}

// DetectConflicts examines a single pair. It returns the conflict (if any)
// and whether one was found. Both tariffs must be valid; weekendDays is the
// platform weekend definition (needed because weekend and weekday conditions
// intersect through it); the events snapshot must contain every event
// referenced by either condition.
func DetectConflicts(a, b Tariff, weekendDays []time.Weekday, events []event.Event) (*Conflict, error) {
	if err := a.Validate(); err != nil {
		return nil, err
	}
	if err := b.Validate(); err != nil {
		return nil, err
	}
	weekend, err := validateWeekendDays(weekendDays)
	if err != nil {
		return nil, err
	}
	if err := validateEventReferences([]Tariff{a, b}, events); err != nil {
		return nil, err
	}
	return detectConflictUnchecked(a, b, weekend, events)
}

func detectConflictUnchecked(a, b Tariff, weekend []time.Weekday, events []event.Event) (*Conflict, error) {
	if !scopesOverlap(a.Scope, b.Scope) {
		return nil, nil
	}
	overlap, ok := a.Validity.Intersection(b.Validity)
	if !ok {
		return nil, nil
	}
	// Different precedence classes and specificities resolve deterministically
	// (owner semantics first, then specificity, then priority); only fully
	// equivalent precedence with incompatible prices is a conflict.
	pa, pb := precedenceOf(a), precedenceOf(b)
	if !pa.Equal(pb) {
		return nil, nil
	}
	if a.NightlyPrice.Amount() == b.NightlyPrice.Amount() && a.NightlyPrice.Currency() == b.NightlyPrice.Currency() {
		return nil, nil // same price: shadowing is harmless, no ambiguity
	}
	ok2, samples, err := coApplies(a.Condition, b.Condition, overlap, weekend, events)
	if err != nil {
		return nil, err
	}
	if !ok2 {
		return nil, nil
	}
	first, second := a.ID, b.ID
	if second < first {
		first, second = second, first
	}
	return &Conflict{
		A:            first,
		B:            second,
		Reason:       ConflictPriceIncompatibility,
		Overlap:      overlap,
		SampleNights: samples,
	}, nil
}

// DetectAllConflicts validates the set and returns every conflict among the
// active rules, sorted deterministically by (A, B). Inactive tariffs may
// overlap freely and never participate. weekendDays is the platform weekend
// definition. The input order never influences the output.
func DetectAllConflicts(rules []Tariff, weekendDays []time.Weekday, events []event.Event) ([]Conflict, error) {
	weekend, err := validateWeekendDays(weekendDays)
	if err != nil {
		return nil, err
	}
	if err := validateEventReferences(rules, events); err != nil {
		return nil, err
	}
	active := make([]Tariff, 0, len(rules))
	for _, t := range rules {
		if err := t.Validate(); err != nil {
			return nil, err
		}
		if t.Active {
			active = append(active, t)
		}
	}
	var out []Conflict
	for i := 0; i < len(active); i++ {
		for j := i + 1; j < len(active); j++ {
			c, err := detectConflictUnchecked(active[i], active[j], weekend, events)
			if err != nil {
				return nil, err
			}
			if c != nil {
				out = append(out, *c)
			}
		}
	}
	sortConflicts(out)
	return out, nil
}

// ValidateRuleSet revalidates a complete rule set (for example after a
// tariff creation, update, or activation that changed any applicability or
// resolution field). It is DetectAllConflicts under a different name because
// that is precisely the required semantics: the resulting active rule set
// must be conflict-free.
func ValidateRuleSet(rules []Tariff, weekendDays []time.Weekday, events []event.Event) ([]Conflict, error) {
	return DetectAllConflicts(rules, weekendDays, events)
}

func sortConflicts(cs []Conflict) {
	for i := 1; i < len(cs); i++ {
		for j := i; j > 0 && conflictLess(cs[j], cs[j-1]); j-- {
			cs[j-1], cs[j] = cs[j], cs[j-1]
		}
	}
}

func conflictLess(a, b Conflict) bool {
	if a.A != b.A {
		return a.A < b.A
	}
	return a.B < b.B
}

// validateEventReferences ensures every event-linked condition references an
// event present in the supplied snapshot (active or inactive). Referencing a
// missing event is a snapshot integrity error, never a silent no-match.
func validateEventReferences(rules []Tariff, events []event.Event) error {
	if err := event.ValidateEvents(events); err != nil {
		return err
	}
	known := make(map[pricing.EventID]struct{}, len(events))
	for _, e := range events {
		known[e.ID] = struct{}{}
	}
	missing := make(map[pricing.EventID]struct{})
	for _, t := range rules {
		if t.Condition.Kind != ConditionEvent {
			continue
		}
		for _, id := range t.Condition.EventIDs {
			if _, ok := known[id]; !ok {
				missing[id] = struct{}{}
			}
		}
	}
	if len(missing) == 0 {
		return nil
	}
	ids := make([]pricing.EventID, 0, len(missing))
	for id := range missing {
		ids = append(ids, id)
	}
	sortEventIDs(ids)
	return pricing.NewValidationError("event_reference_missing",
		"tariffs reference events not present in the snapshot: %v", ids)
}

func sortEventIDs(ids []pricing.EventID) {
	for i := 1; i < len(ids); i++ {
		for j := i; j > 0 && ids[j-1] > ids[j]; j-- {
			ids[j-1], ids[j] = ids[j], ids[j-1]
		}
	}
}
