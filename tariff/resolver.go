package tariff

import (
	"sort"
	"time"

	"github.com/skryldev/pricing-engine"
	"github.com/skryldev/pricing-engine/event"
	"github.com/skryldev/pricing-engine/money"
)

// Sentinel errors of resolution.
var (
	// ErrNoApplicableTariff marks a night for which the supplied snapshot
	// contains no applicable tariff. Pricing cannot proceed: the engine
	// fails loudly instead of guessing.
	ErrNoApplicableTariff = pricing.NewValidationError("no_applicable_tariff",
		"the supplied snapshot contains no applicable tariff for a stay night")
	// ErrAmbiguousResolution marks a tie between equal-precedence tariffs
	// with different prices. It is a data defect: conflicts must be resolved
	// by the conflict-validation path before quoting.
	ErrAmbiguousResolution = pricing.NewAmbiguousError("tariff_resolution_ambiguous",
		"equal-precedence tariffs with different prices can price the same night")
)

// TraceStatus explains what happened to a candidate during resolution.
type TraceStatus string

const (
	// TraceSelected marks the winning tariff.
	TraceSelected TraceStatus = "SELECTED"
	// TraceTiedEqualPriceLost marks a candidate fully tied with the winner
	// but priced identically; the winner was chosen by the documented
	// smallest-ID tiebreak. This is not an ambiguity because the price is
	// identical either way.
	TraceTiedEqualPriceLost TraceStatus = "TIED_EQUAL_PRICE_LOST"
	// TraceEliminatedLowerPrecedence marks a matched candidate outranked by
	// the winner's precedence.
	TraceEliminatedLowerPrecedence TraceStatus = "ELIMINATED_LOWER_PRECEDENCE"
	// TraceEliminatedInactive marks an inactive tariff.
	TraceEliminatedInactive TraceStatus = "ELIMINATED_INACTIVE"
	// TraceEliminatedScope marks a tariff whose scope cannot target the
	// property.
	TraceEliminatedScope TraceStatus = "ELIMINATED_SCOPE_MISMATCH"
	// TraceEliminatedValidity marks a tariff outside its effective range.
	TraceEliminatedValidity TraceStatus = "ELIMINATED_OUTSIDE_VALIDITY"
	// TraceEliminatedMinStay marks a tariff whose minimum stay length is not
	// met by this stay.
	TraceEliminatedMinStay TraceStatus = "ELIMINATED_MIN_STAY"
	// TraceEliminatedCondition marks a tariff whose condition does not price
	// this night.
	TraceEliminatedCondition TraceStatus = "ELIMINATED_CONDITION_MISMATCH"
)

// TraceEntry is one line of the resolution explanation.
type TraceEntry struct {
	TariffID pricing.TariffID `json:"tariff_id"`
	Status   TraceStatus      `json:"status"`
	Detail   string           `json:"detail,omitempty"`
}

// Explanation is the complete, deterministic decision record of one night:
// who won, why, and what happened to every other candidate. Considered is
// sorted by TariffID; repeated evaluations of the same snapshot produce
// identical explanations.
type Explanation struct {
	Night            pricing.CalendarDate `json:"night"`
	SelectedID       pricing.TariffID     `json:"selected_id"`
	WinnerPrecedence Precedence           `json:"winner_precedence"`
	Considered       []TraceEntry         `json:"considered"`
}

// NightResolution is the outcome for one night.
type NightResolution struct {
	Night        pricing.CalendarDate `json:"night"`
	TariffID     pricing.TariffID     `json:"tariff_id"`
	TariffName   string               `json:"tariff_name"`
	NightlyPrice money.Money          `json:"nightly_price"`
	Explanation  Explanation          `json:"explanation"`
}

// StayInput is the pure, caller-supplied snapshot the resolver needs:
// property identity, the stay, every candidate tariff, the active event
// snapshot, and the platform weekend definition. Nothing is fetched, nothing
// is cached; the resolver is stateless.
type StayInput struct {
	PropertyID  pricing.PropertyID `json:"property_id"`
	HostID      pricing.HostID     `json:"host_id"`
	Stay        pricing.StayPeriod `json:"stay"`
	Tariffs     []Tariff           `json:"tariffs"`
	Events      []event.Event      `json:"events"`
	WeekendDays []time.Weekday     `json:"weekend_days"`
}

// matchedTariff is a candidate that survived all applicability gates.
type matchedTariff struct {
	t Tariff
	p Precedence
}

// ResolveStay prices every night of the stay deterministically.
//
// Semantics (documented precedence model):
//
//  1. Ownership/scope class: platform-mandatory > property > host >
//     platform-default. Priorities are never compared across classes.
//  2. Scope specificity inside one class: property-targeted > host-targeted
//     > global.
//  3. Condition specificity: specific date > event > date range > weekend >
//     weekday > base.
//  4. Numeric priority, only after class and specificities tie.
//  5. Remaining ties: tariffs priced identically are resolved by the
//     documented smallest-ID tiebreak (the price is identical either way, so
//     no business ambiguity exists); ties with different prices return
//     ErrAmbiguousResolution - the caller must resolve the data defect via
//     conflict validation.
//
// The stay is validated first; every night must receive exactly one winning
// tariff or the resolution fails. All explanation slices are deterministic.
func ResolveStay(in StayInput) ([]NightResolution, error) {
	if err := in.Stay.Validate(); err != nil {
		return nil, err
	}
	weekend, err := validateWeekendDays(in.WeekendDays)
	if err != nil {
		return nil, err
	}
	if err := event.ValidateEvents(in.Events); err != nil {
		return nil, err
	}
	if err := validateEventReferences(in.Tariffs, in.Events); err != nil {
		return nil, err
	}
	// Defensive validation of every candidate; duplicates make the snapshot
	// ambiguous and are rejected.
	seen := make(map[pricing.TariffID]struct{}, len(in.Tariffs))
	tariffs := make([]Tariff, 0, len(in.Tariffs))
	for _, t := range in.Tariffs {
		if err := t.Validate(); err != nil {
			return nil, err
		}
		if _, dup := seen[t.ID]; dup {
			return nil, pricing.NewValidationError("duplicate_tariff_id",
				"tariff snapshot contains duplicate id %q", t.ID)
		}
		seen[t.ID] = struct{}{}
		tariffs = append(tariffs, t)
	}
	// Deterministic processing order: the outcome must not depend on input
	// order. Sorting by ID makes every downstream loop reproducible.
	sort.Slice(tariffs, func(i, j int) bool { return tariffs[i].ID < tariffs[j].ID })

	nights, err := in.Stay.NightDates()
	if err != nil {
		return nil, err
	}
	horizon, err := in.Stay.NightRange()
	if err != nil {
		return nil, err
	}
	index, err := event.BuildCalendarIndex(in.Events, horizon)
	if err != nil {
		return nil, err
	}

	nightsCount := int(in.Stay.Nights())
	out := make([]NightResolution, 0, len(nights))
	for _, night := range nights {
		var candidates []matchedTariff
		trace := make([]TraceEntry, 0, len(tariffs))
		for _, t := range tariffs {
			switch {
			case !t.Active:
				trace = append(trace, TraceEntry{TariffID: t.ID, Status: TraceEliminatedInactive})
				continue
			case !t.Scope.MatchesProperty(in.PropertyID, in.HostID):
				trace = append(trace, TraceEntry{TariffID: t.ID, Status: TraceEliminatedScope})
				continue
			case !t.Validity.Contains(night):
				trace = append(trace, TraceEntry{TariffID: t.ID, Status: TraceEliminatedValidity})
				continue
			case t.MinStayNights > nightsCount:
				trace = append(trace, TraceEntry{TariffID: t.ID, Status: TraceEliminatedMinStay,
					Detail: itoa(t.MinStayNights) + " nights required"})
				continue
			}
			if !conditionMatchesNight(t.Condition, night, weekend, index) {
				trace = append(trace, TraceEntry{TariffID: t.ID, Status: TraceEliminatedCondition})
				continue
			}
			candidates = append(candidates, matchedTariff{t: t, p: precedenceOf(t)})
		}
		if len(candidates) == 0 {
			return nil, pricing.NewValidationErrorf("no_applicable_tariff",
				"no applicable tariff prices the night %s of stay %s", night, in.Stay)
		}
		// Highest precedence wins; ties need an explicit, documented rule.
		winner := candidates[0]
		for _, c := range candidates[1:] {
			if c.p.Compare(winner.p) > 0 {
				winner = c
			}
		}
		tied := 0
		for _, c := range candidates {
			if c.t.ID == winner.t.ID {
				continue
			}
			if c.p.Equal(winner.p) {
				tied++
			}
		}
		if tied > 0 {
			if !samePriceAll(candidates, winner.p) {
				ids := make([]pricing.TariffID, 0, len(candidates))
				for _, c := range candidates {
					if c.p.Equal(winner.p) {
						ids = append(ids, c.t.ID)
					}
				}
				sortTariffIDs(ids)
				return nil, pricing.NewAmbiguousErrorf("tariff_resolution_ambiguous",
					"night %s: equal-precedence tariffs with different prices: %v", night, ids)
			}
			// Equal price: choose the smallest ID deterministically and
			// explain the tie.
			for _, c := range candidates {
				if c.p.Equal(winner.p) && c.t.ID < winner.t.ID {
					winner = c
				}
			}
			for _, c := range candidates {
				if c.p.Equal(winner.p) && c.t.ID != winner.t.ID {
					trace = append(trace, TraceEntry{TariffID: c.t.ID, Status: TraceTiedEqualPriceLost,
						Detail: "identical price; selected by documented smallest-id tiebreak"})
				}
			}
		}
		for _, c := range candidates {
			if c.t.ID == winner.t.ID {
				continue
			}
			if c.p.Equal(winner.p) {
				continue // already traced as tied
			}
			trace = append(trace, TraceEntry{TariffID: c.t.ID, Status: TraceEliminatedLowerPrecedence,
				Detail: "precedence " + precedenceString(c.p) + " lost to " + precedenceString(winner.p)})
		}
		trace = append(trace, TraceEntry{TariffID: winner.t.ID, Status: TraceSelected,
			Detail: "precedence " + precedenceString(winner.p)})
		sort.Slice(trace, func(i, j int) bool { return trace[i].TariffID < trace[j].TariffID })
		out = append(out, NightResolution{
			Night:        night,
			TariffID:     winner.t.ID,
			TariffName:   winner.t.Name,
			NightlyPrice: winner.t.NightlyPrice,
			Explanation: Explanation{
				Night:            night,
				SelectedID:       winner.t.ID,
				WinnerPrecedence: winner.p,
				Considered:       trace,
			},
		})
	}
	return out, nil
}

// conditionMatchesNight evaluates one condition for one night. Event-linked
// conditions go through the stay's coverage index, which was built from the
// active events only.
func conditionMatchesNight(c Condition, night pricing.CalendarDate, weekend []time.Weekday, index *event.CalendarIndex) bool {
	switch c.Kind {
	case ConditionBase:
		return true
	case ConditionWeekday:
		for _, w := range c.Weekdays {
			if w == night.Weekday() {
				return true
			}
		}
		return false
	case ConditionWeekend:
		for _, w := range weekend {
			if w == night.Weekday() {
				return true
			}
		}
		return false
	case ConditionDateRange:
		return c.DateRange.Contains(night)
	case ConditionSpecificDate:
		return c.SpecificDate == night
	case ConditionEvent:
		return index.CoversAny(c.EventIDs, night)
	default:
		return false
	}
}

// samePriceAll reports whether every candidate tied with the winner's
// precedence carries the identical nightly price.
func samePriceAll(candidates []matchedTariff, winner Precedence) bool {
	winnerPrice := money.Money{}
	for _, c := range candidates {
		if !c.p.Equal(winner) {
			continue
		}
		if winnerPrice.Currency() == "" {
			winnerPrice = c.t.NightlyPrice
			continue
		}
		if c.t.NightlyPrice != winnerPrice {
			return false
		}
	}
	return true
}

func precedenceString(p Precedence) string {
	return "class=" + itoa(p.Class) +
		",scope=" + itoa(p.ScopeSpecificity) +
		",condition=" + itoa(p.ConditionSpecificity) +
		",priority=" + itoa(int(p.Priority))
}

func sortTariffIDs(ids []pricing.TariffID) {
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
}
