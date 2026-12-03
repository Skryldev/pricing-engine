package tariff

import (
	"errors"
	"math/rand"
	"reflect"
	"testing"
	"time"

	"github.com/skryldev/pricing-engine"
	"github.com/skryldev/pricing-engine/event"
	"github.com/skryldev/pricing-engine/money"
)

var weekendIR = []time.Weekday{time.Thursday, time.Friday}

func mustPrice(t *testing.T, amount int64) money.Money {
	t.Helper()
	m, err := money.NewToman(amount)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func mustTariff(t *testing.T, id string, price int64, mutate func(*Tariff)) Tariff {
	t.Helper()
	vr, err := pricing.NewDateRange(
		pricing.CalendarDate{Year: 2026, Month: time.March, Day: 1},
		pricing.CalendarDate{Year: 2026, Month: time.March, Day: 31})
	if err != nil {
		t.Fatal(err)
	}
	tr := Tariff{
		ID:           pricing.TariffID(id),
		Name:         "tariff-" + id,
		Scope:        Scope{Level: ScopeProperty, PropertyID: "prop-1", HostID: "host-1"},
		Condition:    Condition{Kind: ConditionBase},
		Priority:     0,
		Validity:     vr,
		NightlyPrice: mustPrice(t, price),
		Active:       true,
	}
	if mutate != nil {
		mutate(&tr)
	}
	if err := tr.Validate(); err != nil {
		t.Fatalf("tariff %s: %v", id, err)
	}
	return tr
}

func TestTariffValidation(t *testing.T) {
	// Scope shape rules.
	if err := (Tariff{ID: "x", Name: "n", Scope: Scope{Level: ScopeProperty},
		Condition: Condition{Kind: ConditionBase}, NightlyPrice: mustPrice(t, 1)}).Validate(); err == nil {
		t.Fatal("property scope without property id must fail")
	}
	if err := (Tariff{ID: "x", Name: "n", Scope: Scope{Level: ScopeProperty, PropertyID: "p"},
		Condition: Condition{Kind: ConditionBase}, NightlyPrice: mustPrice(t, 1)}).Validate(); err == nil {
		t.Fatal("property scope without host id must fail")
	}
	if err := (Tariff{ID: "x", Name: "n", Scope: Scope{Level: ScopeHost, PropertyID: "p", HostID: "h"},
		Condition: Condition{Kind: ConditionBase}, NightlyPrice: mustPrice(t, 1)}).Validate(); err == nil {
		t.Fatal("host scope with property targeting must fail")
	}
	if err := (Tariff{ID: "x", Name: "n", Scope: Scope{Level: ScopePlatform, Mandatory: true, PropertyID: "p", HostID: "h"},
		Condition: Condition{Kind: ConditionBase}, NightlyPrice: mustPrice(t, 1)}).Validate(); err == nil {
		t.Fatal("platform scope with both targets must fail")
	}
	if err := (Tariff{ID: "x", Name: "n", Scope: Scope{Level: ScopeHost, HostID: "h", Mandatory: true},
		Condition: Condition{Kind: ConditionBase}, NightlyPrice: mustPrice(t, 1)}).Validate(); err == nil {
		t.Fatal("mandatory host scope must fail")
	}

	// Condition strictness: fields outside the selected kind are rejected.
	baseWithWeekdays := Tariff{ID: "x", Name: "n",
		Scope:        Scope{Level: ScopeProperty, PropertyID: "p", HostID: "h"},
		Condition:    Condition{Kind: ConditionBase, Weekdays: []time.Weekday{time.Monday}},
		NightlyPrice: mustPrice(t, 1)}
	if err := baseWithWeekdays.Validate(); err == nil {
		t.Fatal("base condition with weekdays must fail")
	}
	weekdayWithoutDays := Tariff{ID: "x", Name: "n",
		Scope:        Scope{Level: ScopeProperty, PropertyID: "p", HostID: "h"},
		Condition:    Condition{Kind: ConditionWeekday},
		Validity:     mustDR(t, time.March, 1, time.March, 31),
		NightlyPrice: mustPrice(t, 1),
		Active:       true,
	}
	if err := weekdayWithoutDays.Validate(); err == nil {
		t.Fatal("weekday condition without weekdays must fail")
	}
	weekdayDup := Tariff{ID: "x", Name: "n",
		Scope:        Scope{Level: ScopeProperty, PropertyID: "p", HostID: "h"},
		Condition:    Condition{Kind: ConditionWeekday, Weekdays: []time.Weekday{time.Monday, time.Monday}},
		Validity:     mustDR(t, time.March, 1, time.March, 31),
		NightlyPrice: mustPrice(t, 1),
		Active:       true,
	}
	if err := weekdayDup.Validate(); err == nil {
		t.Fatal("duplicate weekdays must fail")
	}
	invalidEventWithRange := Tariff{ID: "x", Name: "n",
		Scope: Scope{Level: ScopeProperty, PropertyID: "p", HostID: "h"},
		Condition: Condition{Kind: ConditionEvent, EventIDs: []pricing.EventID{"e1"},
			DateRange: mustDR(t, time.March, 5, time.March, 10)},
		Validity:     mustDR(t, time.March, 1, time.March, 31),
		NightlyPrice: mustPrice(t, 1),
		Active:       true,
	}
	if err := invalidEventWithRange.Validate(); err == nil {
		t.Fatal("event condition with date range must fail")
	}
	invalidNoCurrency := Tariff{ID: "x", Name: "n",
		Scope:        Scope{Level: ScopeProperty, PropertyID: "p", HostID: "h"},
		Condition:    Condition{Kind: ConditionBase},
		Validity:     mustDR(t, time.March, 1, time.March, 31),
		NightlyPrice: money.Money{}, // no currency: invalid for domain use
		Active:       true,
	}
	if err := invalidNoCurrency.Validate(); err == nil {
		t.Fatal("currencyless price must fail")
	}
}

func mustDR(t *testing.T, fromM time.Month, fromD int, toM time.Month, toD int) pricing.DateRange {
	t.Helper()
	r, err := pricing.NewDateRange(
		pricing.CalendarDate{Year: 2026, Month: fromM, Day: fromD},
		pricing.CalendarDate{Year: 2026, Month: toM, Day: toD})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestPrecedenceOrdering(t *testing.T) {
	cases := []struct {
		a, b Precedence
		want int
	}{
		{Precedence{Class: 4}, Precedence{Class: 3}, 1},
		{Precedence{Class: 3, ScopeSpecificity: 1}, Precedence{Class: 3, ScopeSpecificity: 2}, -1},
		{Precedence{Class: 3, ConditionSpecificity: 10}, Precedence{Class: 3, ConditionSpecificity: 20}, -1},
		{Precedence{Class: 3, Priority: 5}, Precedence{Class: 3, Priority: 5}, 0},
		{Precedence{Class: 3, Priority: 7}, Precedence{Class: 3, Priority: 7}, 0},
	}
	// Priority-only comparison (same everything else).
	hi := Precedence{Class: 1, Priority: 9}
	lo := Precedence{Class: 1, Priority: 2}
	if hi.Compare(lo) <= 0 {
		t.Fatal("higher priority must win within equal class/specificity")
	}
	for i, c := range cases {
		if got := c.a.Compare(c.b); got != c.want && !(c.want == 0 && got == 0) {
			t.Errorf("case %d: %v vs %v -> %d, want %d", i, c.a, c.b, got, c.want)
		}
	}
}

func TestConflictDetectionBasics(t *testing.T) {
	// Same precedence, overlapping nights, different prices -> conflict.
	a := mustTariff(t, "a", 1_000_000, nil)
	b := mustTariff(t, "b", 1_200_000, nil)
	conflicts, err := DetectAllConflicts([]Tariff{a, b}, weekendIR, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) != 1 || conflicts[0].A != "a" || conflicts[0].B != "b" {
		t.Fatalf("conflicts = %+v", conflicts)
	}
	if conflicts[0].Reason != ConflictPriceIncompatibility {
		t.Fatalf("reason = %s", conflicts[0].Reason)
	}
	if len(conflicts[0].SampleNights) == 0 {
		t.Fatal("conflict must carry sample nights")
	}

	// Different priorities resolve deterministically -> no conflict.
	bPrio := mustTariff(t, "b", 1_200_000, func(tr *Tariff) { tr.Priority = 10 })
	conflicts, err = DetectAllConflicts([]Tariff{a, bPrio}, weekendIR, nil)
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("priority difference must not conflict: %v %v", conflicts, err)
	}

	// Identical price on equal precedence -> no conflict.
	bSame := mustTariff(t, "b", 1_000_000, nil)
	conflicts, err = DetectAllConflicts([]Tariff{a, bSame}, weekendIR, nil)
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("identical price must not conflict: %v %v", conflicts, err)
	}

	// Disjoint validity -> no conflict.
	c := mustTariff(t, "c", 1_500_000, func(tr *Tariff) {
		tr.Validity = mustDR(t, time.April, 1, time.April, 30)
	})
	conflicts, err = DetectAllConflicts([]Tariff{a, c}, weekendIR, nil)
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("disjoint validity must not conflict: %v %v", conflicts, err)
	}

	// Inactive tariffs may overlap.
	inactive := mustTariff(t, "b", 1_200_000, func(tr *Tariff) { tr.Active = false })
	conflicts, err = DetectAllConflicts([]Tariff{a, inactive}, weekendIR, nil)
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("inactive tariffs must not conflict: %v %v", conflicts, err)
	}
}

func TestConflictAcrossScopes(t *testing.T) {
	// Host vs property scope: property outranks host -> no conflict.
	host := mustTariff(t, "host", 900_000, func(tr *Tariff) {
		tr.Scope = Scope{Level: ScopeHost, HostID: "host-1"}
	})
	prop := mustTariff(t, "prop", 1_000_000, nil)
	conflicts, err := DetectAllConflicts([]Tariff{host, prop}, weekendIR, nil)
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("cross-level overlap is deterministic: %v %v", conflicts, err)
	}
	// Two property tariffs for different properties -> no conflict.
	other := mustTariff(t, "other", 2_000_000, func(tr *Tariff) {
		tr.Scope = Scope{Level: ScopeProperty, PropertyID: "prop-2", HostID: "host-1"}
	})
	conflicts, err = DetectAllConflicts([]Tariff{prop, other}, weekendIR, nil)
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("different properties must not conflict: %v %v", conflicts, err)
	}
	// Two host tariffs for the same host -> conflict.
	host2 := mustTariff(t, "host2", 950_000, func(tr *Tariff) {
		tr.Scope = Scope{Level: ScopeHost, HostID: "host-1"}
	})
	conflicts, err = DetectAllConflicts([]Tariff{host, host2}, weekendIR, nil)
	if err != nil || len(conflicts) != 1 {
		t.Fatalf("same-host tariffs must conflict: %v %v", conflicts, err)
	}
	// Platform mandatory vs property -> mandatory wins -> no conflict.
	mandatory := mustTariff(t, "cap", 3_000_000, func(tr *Tariff) {
		tr.Scope = Scope{Level: ScopePlatform, Mandatory: true}
	})
	conflicts, err = DetectAllConflicts([]Tariff{mandatory, prop}, weekendIR, nil)
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("mandatory platform constraint is deterministic: %v %v", conflicts, err)
	}
	// Two global platform rules -> conflict.
	platform2 := mustTariff(t, "platform2", 3_500_000, func(tr *Tariff) {
		tr.Scope = Scope{Level: ScopePlatform, Mandatory: true}
	})
	conflicts, err = DetectAllConflicts([]Tariff{mandatory, platform2}, weekendIR, nil)
	if err != nil || len(conflicts) != 1 {
		t.Fatalf("two mandatory platform rules must conflict: %v %v", conflicts, err)
	}
}

func TestConflictConditionSpecificity(t *testing.T) {
	// Specific date vs base: specificity resolves -> no conflict.
	specific := mustTariff(t, "specific", 2_500_000, func(tr *Tariff) {
		tr.Condition = Condition{Kind: ConditionSpecificDate, SpecificDate: pricing.CalendarDate{Year: 2026, Month: time.March, Day: 10}}
	})
	base := mustTariff(t, "base", 1_000_000, nil)
	conflicts, err := DetectAllConflicts([]Tariff{specific, base}, weekendIR, nil)
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("specificity must resolve: %v %v", conflicts, err)
	}
	// Two specific-date tariffs on the same date -> conflict.
	specific2 := mustTariff(t, "specific2", 2_700_000, func(tr *Tariff) {
		tr.Condition = Condition{Kind: ConditionSpecificDate, SpecificDate: pricing.CalendarDate{Year: 2026, Month: time.March, Day: 10}}
	})
	conflicts, err = DetectAllConflicts([]Tariff{specific, specific2}, weekendIR, nil)
	if err != nil || len(conflicts) != 1 {
		t.Fatalf("same specific date must conflict: %v %v", conflicts, err)
	}
	// Two specific-date tariffs on different dates -> no conflict.
	specific3 := mustTariff(t, "specific3", 2_700_000, func(tr *Tariff) {
		tr.Condition = Condition{Kind: ConditionSpecificDate, SpecificDate: pricing.CalendarDate{Year: 2026, Month: time.March, Day: 11}}
	})
	conflicts, err = DetectAllConflicts([]Tariff{specific, specific3}, weekendIR, nil)
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("different specific dates must not conflict: %v %v", conflicts, err)
	}
	// Weekday (Mon) vs weekday (Tue): disjoint nights -> no conflict.
	mon := mustTariff(t, "mon", 1_100_000, func(tr *Tariff) {
		tr.Condition = Condition{Kind: ConditionWeekday, Weekdays: []time.Weekday{time.Monday}}
	})
	tue := mustTariff(t, "tue", 1_100_001, func(tr *Tariff) {
		tr.Condition = Condition{Kind: ConditionWeekday, Weekdays: []time.Weekday{time.Tuesday}}
	})
	conflicts, err = DetectAllConflicts([]Tariff{mon, tue}, weekendIR, nil)
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("disjoint weekdays must not conflict: %v %v", conflicts, err)
	}
	// Weekday (Thu) vs weekend condition: Thursday is a policy weekend night,
	// but the weekend condition is MORE SPECIFIC (30 > 20), so precedence
	// resolves deterministically -> no conflict, weekend wins.
	thu := mustTariff(t, "thu", 1_200_000, func(tr *Tariff) {
		tr.Condition = Condition{Kind: ConditionWeekday, Weekdays: []time.Weekday{time.Thursday}}
	})
	wek := mustTariff(t, "wek", 1_300_000, func(tr *Tariff) {
		tr.Condition = Condition{Kind: ConditionWeekend}
	})
	conflicts, err = DetectAllConflicts([]Tariff{thu, wek}, weekendIR, nil)
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("specificity must resolve weekday vs weekend: %v %v", conflicts, err)
	}
	// Weekday (Sat) vs weekend: Saturday is not in the IR weekend set.
	sat := mustTariff(t, "sat", 1_400_000, func(tr *Tariff) {
		tr.Condition = Condition{Kind: ConditionWeekday, Weekdays: []time.Weekday{time.Saturday}}
	})
	conflicts, err = DetectAllConflicts([]Tariff{sat, wek}, weekendIR, nil)
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("saturday vs ir-weekend must not conflict: %v %v", conflicts, err)
	}
}

func TestConflictEventConditions(t *testing.T) {
	nowruz := mustEvent(t, "nowruz", time.March, 20, time.March, 24)
	yalda := mustEvent(t, "yalda", time.December, 20, time.December, 21)
	e1 := mustTariff(t, "e1", 3_000_000, func(tr *Tariff) {
		tr.Condition = Condition{Kind: ConditionEvent, EventIDs: []pricing.EventID{"nowruz"}}
	})
	e2 := mustTariff(t, "e2", 3_100_000, func(tr *Tariff) {
		tr.Condition = Condition{Kind: ConditionEvent, EventIDs: []pricing.EventID{"nowruz"}}
	})
	conflicts, err := DetectAllConflicts([]Tariff{e1, e2}, weekendIR, []event.Event{nowruz, yalda})
	if err != nil || len(conflicts) != 1 {
		t.Fatalf("same-event tariffs must conflict: %v %v", conflicts, err)
	}
	e3 := mustTariff(t, "e3", 3_200_000, func(tr *Tariff) {
		tr.Condition = Condition{Kind: ConditionEvent, EventIDs: []pricing.EventID{"yalda"}}
	})
	conflicts, err = DetectAllConflicts([]Tariff{e1, e3}, weekendIR, []event.Event{nowruz, yalda})
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("different-event tariffs with disjoint dates must not conflict: %v %v", conflicts, err)
	}
	// Missing event reference must be a loud error.
	ghost := mustTariff(t, "ghost", 1_000_000, func(tr *Tariff) {
		tr.Condition = Condition{Kind: ConditionEvent, EventIDs: []pricing.EventID{"ghost-event"}}
	})
	if _, err := DetectAllConflicts([]Tariff{e1, ghost}, weekendIR, []event.Event{nowruz}); err == nil {
		t.Fatal("missing event reference must be rejected")
	}
}

func mustEvent(t *testing.T, id string, fromM time.Month, fromD int, toM time.Month, toD int) event.Event {
	t.Helper()
	e, err := event.NewEvent(pricing.EventID(id), id, event.EventCustom,
		mustDR2(t, fromM, fromD, toM, toD), event.Recurrence{Kind: event.RecurrenceNone}, true)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func mustDR2(t *testing.T, fromM time.Month, fromD int, toM time.Month, toD int) pricing.DateRange {
	t.Helper()
	r, err := pricing.NewDateRange(
		pricing.CalendarDate{Year: 2026, Month: fromM, Day: fromD},
		pricing.CalendarDate{Year: 2026, Month: toM, Day: toD})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestBruteForceCoAppliesEquivalence(t *testing.T) {
	// Property test: for short windows, the symbolic coApplies decision must
	// equal a brute-force enumeration over every night of the window.
	rng := rand.New(rand.NewSource(987654321))
	events := []event.Event{
		mustEvent(t, "evA", time.March, 3, time.March, 12),
		mustEvent(t, "evB", time.March, 8, time.March, 20),
		mustEvent(t, "evC", time.March, 25, time.March, 31),
	}
	window := mustDR(t, time.March, 1, time.March, 31)
	nights, err := window.Dates()
	if err != nil {
		t.Fatal(err)
	}
	for iter := 0; iter < 4000; iter++ {
		a := randomCondition(rng, events)
		b := randomCondition(rng, events)
		got, _, err := coApplies(a, b, window, weekendIR, events)
		if err != nil {
			t.Fatalf("coApplies: %v", err)
		}
		want := false
		for _, d := range nights {
			if a.matchesDate(d, weekendIR, events) && b.matchesDate(d, weekendIR, events) {
				want = true
				break
			}
		}
		if got != want {
			t.Fatalf("coApplies(%v, %v) = %v, brute force = %v", a, b, got, want)
		}
	}
}

func randomCondition(rng *rand.Rand, events []event.Event) Condition {
	kind := rng.Intn(6)
	switch kind {
	case 0:
		return Condition{Kind: ConditionBase}
	case 1:
		w := time.Weekday(rng.Intn(7))
		return Condition{Kind: ConditionWeekday, Weekdays: []time.Weekday{w}}
	case 2:
		return Condition{Kind: ConditionWeekend}
	case 3:
		fromD := 1 + rng.Intn(25)
		toD := fromD + rng.Intn(31-fromD)
		r, _ := pricing.NewDateRange(
			pricing.CalendarDate{Year: 2026, Month: time.March, Day: fromD},
			pricing.CalendarDate{Year: 2026, Month: time.March, Day: toD})
		return Condition{Kind: ConditionDateRange, DateRange: r}
	case 4:
		d := 1 + rng.Intn(31)
		return Condition{Kind: ConditionSpecificDate,
			SpecificDate: pricing.CalendarDate{Year: 2026, Month: time.March, Day: d}}
	default:
		ev := events[rng.Intn(len(events))]
		return Condition{Kind: ConditionEvent, EventIDs: []pricing.EventID{ev.ID}}
	}
}

func TestConflictDeterminismUnderShuffle(t *testing.T) {
	base := mustTariff(t, "t-base", 1_000_000, nil)
	x := mustTariff(t, "t-x", 1_000_001, nil)
	y := mustTariff(t, "t-y", 1_000_002, nil)
	set := []Tariff{base, x, y}
	first, err := DetectAllConflicts(set, weekendIR, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 3 {
		t.Fatalf("expected 3 pair conflicts, got %d", len(first))
	}
	rng := rand.New(rand.NewSource(42))
	for i := 0; i < 50; i++ {
		shuffled := shuffleTariffs(rng, set)
		got, err := DetectAllConflicts(shuffled, weekendIR, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(first, got) {
			t.Fatalf("conflict output depends on input order:\n%v\n%v", first, got)
		}
	}
}

func shuffleTariffs(rng *rand.Rand, in []Tariff) []Tariff {
	out := make([]Tariff, len(in))
	copy(out, in)
	rng.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out
}

func TestValidateNewTariff(t *testing.T) {
	existing := mustTariff(t, "existing", 1_000_000, nil)
	candidate := mustTariff(t, "candidate", 1_100_000, nil)
	conflicts, err := ValidateNewTariff(candidate, []Tariff{existing}, weekendIR, nil)
	if err == nil {
		t.Fatal("expected a conflict-set error")
	}
	if len(conflicts) != 1 {
		t.Fatalf("expected one conflict, got %d", len(conflicts))
	}
	var cse *ConflictSetError
	if !errors.As(err, &cse) {
		t.Fatalf("expected *ConflictSetError, got %T", err)
	}
	if !errors.Is(err, ErrConflictingTariffSet) {
		t.Fatal("ConflictSetError must unwrap to sentinel")
	}
	ok := mustTariff(t, "candidate", 1_000_000, nil) // same price -> fine
	conflicts, err = ValidateNewTariff(ok, []Tariff{existing}, weekendIR, nil)
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("identical price must validate: %v %v", conflicts, err)
	}
}

func TestValidateTariffChange(t *testing.T) {
	existing := mustTariff(t, "t1", 1_000_000, nil)
	other := mustTariff(t, "t2", 1_500_000, nil)
	other.Priority = 20 // outranks t1 deterministically
	// Changing t1's price stays compatible because t2 outranks it.
	changed := mustTariff(t, "t1", 1_100_000, nil)
	conflicts, err := ValidateTariffChange(changed, []Tariff{existing, other}, weekendIR, nil)
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("compatible change: %v %v", conflicts, err)
	}
	// Making t2 equal precedence with a different price conflicts.
	badOther := mustTariff(t, "t2", 1_500_000, nil) // priority 0 again
	conflicts, err = ValidateTariffChange(changed, []Tariff{existing, badOther}, weekendIR, nil)
	if err == nil || len(conflicts) != 1 {
		t.Fatalf("conflicting change: %v %v", conflicts, err)
	}
}

func buildStayResolverSet(t *testing.T) []Tariff {
	t.Helper()
	return []Tariff{
		mustTariff(t, "prop-base", 2_000_000, nil),
		mustTariff(t, "host-wide", 1_800_000, func(tr *Tariff) {
			tr.Scope = Scope{Level: ScopeHost, HostID: "host-1"}
		}),
		mustTariff(t, "platform-default", 1_500_000, func(tr *Tariff) {
			tr.Scope = Scope{Level: ScopePlatform}
		}),
		mustTariff(t, "weekend", 2_800_000, func(tr *Tariff) {
			tr.Condition = Condition{Kind: ConditionWeekend}
			tr.Priority = 10
		}),
	}
}

func TestResolveStayPrecedence(t *testing.T) {
	stay := pricing.StayPeriod{
		CheckIn:  pricing.CalendarDate{Year: 2026, Month: time.March, Day: 5},
		CheckOut: pricing.CalendarDate{Year: 2026, Month: time.March, Day: 9},
	}
	res, err := ResolveStay(StayInput{
		PropertyID:  "prop-1",
		HostID:      "host-1",
		Stay:        stay,
		Tariffs:     buildStayResolverSet(t),
		WeekendDays: weekendIR,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 4 {
		t.Fatalf("nights = %d", len(res))
	}
	// March 2026: 5 Thu, 6 Fri, 7 Sat, 8 Sun. IR weekend = Thu+Fri.
	for _, r := range res {
		switch r.Night.Weekday() {
		case time.Thursday, time.Friday:
			if r.TariffID != "weekend" {
				t.Fatalf("%s: got %s, want weekend tariff", r.Night, r.TariffID)
			}
		default:
			if r.TariffID != "prop-base" {
				t.Fatalf("%s: got %s, want prop-base", r.Night, r.TariffID)
			}
		}
	}
	// Explanations are complete and sorted.
	for _, r := range res {
		if len(r.Explanation.Considered) != 4 {
			t.Fatalf("trace must cover every candidate: %d", len(r.Explanation.Considered))
		}
		for i := 1; i < len(r.Explanation.Considered); i++ {
			if r.Explanation.Considered[i-1].TariffID > r.Explanation.Considered[i].TariffID {
				t.Fatal("trace must be sorted by tariff id")
			}
		}
	}
}

func TestResolveStayEventAndSpecificDates(t *testing.T) {
	nowruz := mustEvent(t, "nowruz", time.March, 20, time.March, 24)
	stay := pricing.StayPeriod{
		CheckIn:  pricing.CalendarDate{Year: 2026, Month: time.March, Day: 21},
		CheckOut: pricing.CalendarDate{Year: 2026, Month: time.March, Day: 23},
	}
	res, err := ResolveStay(StayInput{
		PropertyID: "prop-1",
		HostID:     "host-1",
		Stay:       stay,
		Tariffs: []Tariff{
			mustTariff(t, "base", 2_000_000, nil),
			mustTariff(t, "nowruz", 3_500_000, func(tr *Tariff) {
				tr.Condition = Condition{Kind: ConditionEvent, EventIDs: []pricing.EventID{"nowruz"}}
			}),
			mustTariff(t, "peak-day", 3_700_000, func(tr *Tariff) {
				tr.Condition = Condition{Kind: ConditionSpecificDate,
					SpecificDate: pricing.CalendarDate{Year: 2026, Month: time.March, Day: 22}}
			}),
		},
		Events:      []event.Event{nowruz},
		WeekendDays: weekendIR,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res[0].TariffID != "nowruz" {
		t.Fatalf("event night must pick event tariff, got %s", res[0].TariffID)
	}
	if res[1].TariffID != "peak-day" {
		t.Fatalf("specific date must outrank event, got %s", res[1].TariffID)
	}
}

func TestResolveStayErrors(t *testing.T) {
	stay := pricing.StayPeriod{
		CheckIn:  pricing.CalendarDate{Year: 2026, Month: time.March, Day: 5},
		CheckOut: pricing.CalendarDate{Year: 2026, Month: time.March, Day: 7},
	}
	// Ambiguous equal-precedence tie with different prices.
	ambig, err := ResolveStay(StayInput{
		PropertyID: "prop-1", HostID: "host-1", Stay: stay,
		Tariffs: []Tariff{
			mustTariff(t, "aaa", 1_000_000, nil),
			mustTariff(t, "bbb", 1_100_000, nil),
		},
		WeekendDays: weekendIR,
	})
	if err == nil {
		t.Fatalf("ambiguity must fail: %v", ambig)
	}
	if !pricing.HasCode(err, "tariff_resolution_ambiguous") {
		t.Fatalf("wrong error: %v", err)
	}
	if !pricing.IsKind(err, pricing.KindAmbiguous) {
		t.Fatal("ambiguity must be KindAmbiguous")
	}

	// Equal-price tie resolves deterministically by smallest ID.
	equal, err := ResolveStay(StayInput{
		PropertyID: "prop-1", HostID: "host-1", Stay: stay,
		Tariffs: []Tariff{
			mustTariff(t, "bbb", 1_000_000, nil),
			mustTariff(t, "aaa", 1_000_000, nil),
		},
		WeekendDays: weekendIR,
	})
	if err != nil {
		t.Fatalf("equal-price tie must resolve: %v", err)
	}
	if equal[0].TariffID != "aaa" {
		t.Fatalf("smallest-id tiebreak: got %s", equal[0].TariffID)
	}

	// Night without any tariff coverage fails loudly.
	if _, err := ResolveStay(StayInput{
		PropertyID: "prop-1", HostID: "host-1", Stay: stay,
		Tariffs: []Tariff{
			mustTariff(t, "limited", 1_000_000, func(tr *Tariff) {
				tr.Validity = mustDR(t, time.March, 1, time.March, 5)
			}),
		},
		WeekendDays: weekendIR,
	}); err == nil || !pricing.HasCode(err, "no_applicable_tariff") {
		t.Fatalf("uncovered night must fail loudly: %v", err)
	}

	// Min stay filter.
	minStay, err := ResolveStay(StayInput{
		PropertyID: "prop-1", HostID: "host-1", Stay: stay, // 2 nights
		Tariffs: []Tariff{
			mustTariff(t, "min3", 900_000, func(tr *Tariff) { tr.MinStayNights = 3 }),
			mustTariff(t, "base", 1_000_000, nil),
		},
		WeekendDays: weekendIR,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range minStay {
		if r.TariffID != "base" {
			t.Fatalf("min-stay tariff must be filtered out, got %s", r.TariffID)
		}
	}
}

func TestResolveStayDeterminism(t *testing.T) {
	stay := pricing.StayPeriod{
		CheckIn:  pricing.CalendarDate{Year: 2026, Month: time.March, Day: 5},
		CheckOut: pricing.CalendarDate{Year: 2026, Month: time.March, Day: 12},
	}
	tariffs := buildStayResolverSet(t)
	tariffs = append(tariffs,
		mustTariff(t, "min5", 1_900_000, func(tr *Tariff) { tr.MinStayNights = 5; tr.Priority = 3 }),
		mustTariff(t, "midweek", 2_100_000, func(tr *Tariff) {
			tr.Condition = Condition{Kind: ConditionWeekday, Weekdays: []time.Weekday{time.Monday, time.Tuesday, time.Wednesday}}
			tr.Priority = 5
		}),
	)
	first, err := ResolveStay(StayInput{
		PropertyID: "prop-1", HostID: "host-1", Stay: stay,
		Tariffs: tariffs, WeekendDays: weekendIR,
	})
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(2026))
	for i := 0; i < 30; i++ {
		got, err := ResolveStay(StayInput{
			PropertyID: "prop-1", HostID: "host-1", Stay: stay,
			Tariffs: shuffleTariffs(rng, tariffs), WeekendDays: weekendIR,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(first, got) {
			t.Fatal("resolution must not depend on input order")
		}
	}
}

func TestFuzzDetectConflictsDeterminism(t *testing.T) {
	// Fuzz-style loop: random rule sets must never panic, and repeated
	// evaluation must produce identical conflict sets.
	rng := rand.New(rand.NewSource(31337))
	events := []event.Event{
		mustEvent(t, "evA", time.March, 3, time.March, 12),
		mustEvent(t, "evB", time.December, 20, time.December, 21),
	}
	last := []Conflict(nil)
	for iter := 0; iter < 2000; iter++ {
		n := 1 + rng.Intn(6)
		rules := make([]Tariff, n)
		for i := range rules {
			rules[i] = randomTariff(rng)
		}
		got, err := DetectAllConflicts(rules, weekendIR, events)
		if err != nil {
			t.Fatalf("conflict detection must not error on valid random input: %v", err)
		}
		again, _ := DetectAllConflicts(rules, weekendIR, events)
		if !reflect.DeepEqual(got, again) {
			t.Fatal("conflict detection is not deterministic")
		}
		if last != nil && !equalConflicts(last, got) {
			// Not an error: different random sets, just sanity that slices
			// are ordered deterministically within one run.
		}
		for i := 1; i < len(got); i++ {
			if !conflictLess(got[i-1], got[i]) {
				t.Fatal("conflicts must be sorted")
			}
		}
		last = got
	}
}

func randomTariff(rng *rand.Rand) Tariff {
	id := pricing.TariffID("fz" + string(rune('a'+rng.Intn(26))) + string(rune('a'+rng.Intn(26))) + itoa(rng.Intn(100)))
	fromD := 1 + rng.Intn(20)
	toD := fromD + rng.Intn(31-fromD)
	vr, _ := pricing.NewDateRange(
		pricing.CalendarDate{Year: 2026, Month: time.March, Day: fromD},
		pricing.CalendarDate{Year: 2026, Month: time.March, Day: toD})
	scopeLevel := rng.Intn(4)
	scope := Scope{Level: ScopeProperty, PropertyID: "p1", HostID: "h1"}
	switch scopeLevel {
	case 0:
		scope = Scope{Level: ScopeHost, HostID: "h1"}
	case 1:
		scope = Scope{Level: ScopePlatform}
	case 2:
		scope = Scope{Level: ScopePlatform, Mandatory: true}
	}
	price := mustPriceForTest(int64(500_000 + rng.Intn(3_000_000)))
	return Tariff{
		ID:           id,
		Name:         "fuzz",
		Scope:        scope,
		Condition:    randomCondition(rng, []event.Event{{ID: "evA"}, {ID: "evB"}}),
		Priority:     pricing.Priority(rng.Intn(3) - 1),
		Validity:     vr,
		NightlyPrice: price,
		Active:       rng.Intn(4) > 0,
	}
}

func mustPriceForTest(amount int64) money.Money {
	m, err := money.NewToman(amount)
	if err != nil {
		panic(err)
	}
	return m
}

func equalConflicts(a, b []Conflict) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].A != b[i].A || a[i].B != b[i].B || a[i].Reason != b[i].Reason ||
			a[i].Overlap != b[i].Overlap || len(a[i].SampleNights) != len(b[i].SampleNights) {
			return false
		}
		for j := range a[i].SampleNights {
			if a[i].SampleNights[j] != b[i].SampleNights[j] {
				return false
			}
		}
	}
	return true
}

func FuzzDetectConflicts(f *testing.F) {
	f.Add(int64(1_000_000), int64(1_200_000), 1, 5, 10, 25)
	f.Add(int64(900_000), int64(900_000), 0, 1, 2, 3)
	f.Fuzz(func(t *testing.T, priceA, priceB int64, prioA, fromA, fromB, toB int) {
		if priceA < 0 || priceA > 5_000_000 || priceB < 0 || priceB > 5_000_000 {
			return
		}
		if fromA < 1 || fromA > 28 || fromB < 1 || fromB > 28 || toB < 1 || toB > 31 || toB < fromB {
			return
		}
		if prioA < 0 || prioA > 100 {
			return
		}
		vrA := mustDR(t, time.March, fromA, time.March, 31)
		vrB := mustDR(t, time.March, fromB, time.March, toB)
		a := mustTariff(t, "a", priceA, func(tr *Tariff) { tr.Validity = vrA; tr.Priority = pricing.Priority(prioA) })
		b := mustTariff(t, "b", priceB, func(tr *Tariff) { tr.Validity = vrB })
		conflicts, err := DetectAllConflicts([]Tariff{a, b}, weekendIR, nil)
		if err != nil {
			t.Fatalf("valid pair must not error: %v", err)
		}
		again, _ := DetectAllConflicts([]Tariff{b, a}, weekendIR, nil)
		if !equalConflicts(conflicts, again) {
			t.Fatal("conflict detection must be order-independent")
		}
		if len(conflicts) > 1 {
			t.Fatal("a single pair can produce at most one conflict")
		}
	})
}
