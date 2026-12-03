package policy

import (
	"errors"
	"testing"
	"time"

	"github.com/skryldev/pricing-engine"
	"github.com/skryldev/pricing-engine/money"
)

func mustToman(t *testing.T, amount int64) money.Money {
	t.Helper()
	m, err := money.NewToman(amount)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestDefaultPolicyIsValid(t *testing.T) {
	p := NewDefaultPricingPolicy()
	if err := p.Validate(); err != nil {
		t.Fatalf("default policy: %v", err)
	}
	if len(p.WeekendDays) != 2 || p.WeekendDays[0] != time.Thursday || p.WeekendDays[1] != time.Friday {
		t.Fatalf("default weekend = %v", p.WeekendDays)
	}
	if p.MaxStayNights != 365 {
		t.Fatalf("default max stay = %d", p.MaxStayNights)
	}
	if p.Version != "default-v1" {
		t.Fatalf("default version = %s", p.Version)
	}
}

func TestPolicyValidation(t *testing.T) {
	p := NewDefaultPricingPolicy()
	// Duplicate weekend days.
	dup := p
	dup.WeekendDays = []time.Weekday{time.Friday, time.Friday}
	if err := dup.Validate(); err == nil {
		t.Fatal("duplicate weekend days must fail")
	}
	// Out-of-range weekday.
	bad := p
	bad.WeekendDays = []time.Weekday{time.Weekday(9)}
	if err := bad.Validate(); err == nil {
		t.Fatal("invalid weekday must fail")
	}
	// Empty weekend set is legal.
	empty := p
	empty.WeekendDays = nil
	if err := empty.Validate(); err != nil {
		t.Fatalf("empty weekend set: %v", err)
	}
	// Bounds ordering.
	ordered := p
	ordered.MinNightlyPrice = mustToman(t, 1_000_000)
	ordered.MaxNightlyPrice = mustToman(t, 5_000_000)
	if err := ordered.Validate(); err != nil {
		t.Fatalf("valid bounds: %v", err)
	}
	reversed := ordered
	reversed.MinNightlyPrice = mustToman(t, 6_000_000)
	if err := reversed.Validate(); err == nil {
		t.Fatal("min above max must fail")
	}
	// Stay bounds.
	badStay := p
	badStay.MaxStayNights = 0
	if err := badStay.Validate(); err == nil {
		t.Fatal("zero max stay must fail")
	}
	badStay.MaxStayNights = pricing.MaxExpandDays + 1
	if err := badStay.Validate(); err == nil {
		t.Fatal("oversized max stay must fail")
	}
	// Empty version.
	noVersion := p
	noVersion.Version = ""
	if err := noVersion.Validate(); err == nil {
		t.Fatal("empty version must fail")
	}
}

func TestIsWeekendNight(t *testing.T) {
	p := NewDefaultPricingPolicy()
	// 2026-03-05 is a Thursday, 2026-03-06 a Friday, 2026-03-07 a Saturday.
	thu, _ := pricing.NewCalendarDate(2026, time.March, 5)
	fri, _ := pricing.NewCalendarDate(2026, time.March, 6)
	sat, _ := pricing.NewCalendarDate(2026, time.March, 7)
	if !p.IsWeekendNight(thu) || !p.IsWeekendNight(fri) {
		t.Fatal("Thursday and Friday must be IR weekend nights")
	}
	if p.IsWeekendNight(sat) {
		t.Fatal("Saturday must not be an IR weekend night")
	}
	// Sorted copy.
	sorted := p.SortedWeekendDays()
	sorted[0] = time.Sunday
	if p.WeekendDays[0] != time.Thursday {
		t.Fatal("SortedWeekendDays must return a copy")
	}
}

func TestApplyNightlyBounds(t *testing.T) {
	p := NewDefaultPricingPolicy()
	p.MinNightlyPrice = mustToman(t, 1_000_000)
	p.MaxNightlyPrice = mustToman(t, 4_000_000)

	// In range: no adjustments.
	got, adj, err := p.ApplyNightlyBounds(mustToman(t, 2_500_000))
	if err != nil || got.Amount() != 2_500_000 || len(adj) != 0 {
		t.Fatalf("in-range: %v %v %v", got, adj, err)
	}
	// Below floor: raised with a trace.
	got, adj, err = p.ApplyNightlyBounds(mustToman(t, 500_000))
	if err != nil || got.Amount() != 1_000_000 || len(adj) != 1 || adj[0].Kind != AdjustmentFloorApplied {
		t.Fatalf("floor: %v %v %v", got, adj, err)
	}
	if adj[0].From.Amount() != 500_000 || adj[0].To.Amount() != 1_000_000 {
		t.Fatalf("floor trace: %+v", adj[0])
	}
	// Above cap: lowered with a trace.
	got, adj, err = p.ApplyNightlyBounds(mustToman(t, 9_000_000))
	if err != nil || got.Amount() != 4_000_000 || len(adj) != 1 || adj[0].Kind != AdjustmentCapApplied {
		t.Fatalf("cap: %v %v %v", got, adj, err)
	}
	// Currency mismatch.
	usd, _ := money.NewMoney(1_000, "USD")
	_, _, err = p.ApplyNightlyBounds(usd)
	if err == nil || !errors.Is(err, pricing.NewArithmeticError("bounds_currency_mismatch", "")) {
		t.Fatalf("currency mismatch: %v", err)
	}
	// No bounds set: identity.
	bare := NewDefaultPricingPolicy()
	got, adj, err = bare.ApplyNightlyBounds(mustToman(t, 123))
	if err != nil || got.Amount() != 123 || len(adj) != 0 {
		t.Fatalf("no bounds: %v %v %v", got, adj, err)
	}
}
