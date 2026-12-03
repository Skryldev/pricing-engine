// Package policy defines the platform-level pricing policy: the weekend
// definition used by tariff conditions and conflict detection, nightly price
// bounds, stay-length limits, and quote expiration metadata.
//
// The policy is an explicit, validated snapshot; nothing is discovered from
// the environment. Defaults are conservative and documented (Iranian market:
// Thursday and Friday nights are the weekend).
package policy

import (
	"sort"
	"time"

	"github.com/skryldev/pricing-engine"
	"github.com/skryldev/pricing-engine/money"
)

// PlatformPricingPolicy is the platform's pricing-side policy.
type PlatformPricingPolicy struct {
	// Version is reported verbatim in every quote.
	Version string `json:"version"`
	// WeekendDays defines which weekday NIGHTS count as weekend for weekend
	// tariffs and conflict detection. The documented default for the Iranian
	// market is Thursday and Friday. An empty set is legal (no weekend
	// concept); duplicates are rejected.
	WeekendDays []time.Weekday `json:"weekend_days"`
	// MinNightlyPrice is a mandatory platform floor per night (zero = none).
	MinNightlyPrice money.Money `json:"min_nightly_price,omitempty"`
	// MaxNightlyPrice is a mandatory platform cap per night (zero = none).
	MaxNightlyPrice money.Money `json:"max_nightly_price,omitempty"`
	// MaxStayNights bounds the quote horizon (must be positive; default 365).
	MaxStayNights int `json:"max_stay_nights"`
	// QuoteTTL is the validity duration of a quote after evaluation; zero
	// means the quote carries no expiration metadata.
	QuoteTTL time.Duration `json:"quote_ttl,omitempty"`
}

// NewDefaultPricingPolicy returns the documented default policy:
// version "default-v1", weekend = {Thursday, Friday}, no nightly bounds,
// MaxStayNights 365, no quote TTL.
func NewDefaultPricingPolicy() PlatformPricingPolicy {
	return PlatformPricingPolicy{
		Version:       "default-v1",
		WeekendDays:   []time.Weekday{time.Thursday, time.Friday},
		MaxStayNights: 365,
	}
}

// Validate enforces all policy invariants.
func (p PlatformPricingPolicy) Validate() error {
	if err := pricing.ValidateLabel("pricing policy version", p.Version, 64); err != nil {
		return err
	}
	seen := make(map[time.Weekday]struct{}, len(p.WeekendDays))
	for _, d := range p.WeekendDays {
		if d < time.Sunday || d > time.Saturday {
			return pricing.NewValidationError("weekend_day_invalid", "weekend day %d is out of range", int(d))
		}
		if _, dup := seen[d]; dup {
			return pricing.NewValidationError("weekend_day_duplicate", "weekend days contain duplicates")
		}
		seen[d] = struct{}{}
	}
	if !p.MinNightlyPrice.IsZero() {
		if err := p.MinNightlyPrice.EnsureNonNegative("min nightly price"); err != nil {
			return err
		}
	}
	if !p.MaxNightlyPrice.IsZero() {
		if err := p.MaxNightlyPrice.EnsureNonNegative("max nightly price"); err != nil {
			return err
		}
		if !p.MinNightlyPrice.IsZero() {
			cmp, err := p.MinNightlyPrice.Compare(p.MaxNightlyPrice)
			if err != nil {
				return err
			}
			if cmp > 0 {
				return pricing.NewValidationError("nightly_bounds_order",
					"min nightly price (%s) must not exceed max nightly price (%s)", p.MinNightlyPrice, p.MaxNightlyPrice)
			}
		}
	}
	if p.MaxStayNights <= 0 || p.MaxStayNights > pricing.MaxExpandDays {
		return pricing.NewValidationError("max_stay_nights_invalid",
			"max stay nights must be within 1..%d", pricing.MaxExpandDays)
	}
	if p.QuoteTTL < 0 {
		return pricing.NewValidationError("quote_ttl_negative", "quote ttl must not be negative")
	}
	return nil
}

// IsWeekendNight reports whether the night's weekday is a policy weekend
// night.
func (p PlatformPricingPolicy) IsWeekendNight(night pricing.CalendarDate) bool {
	for _, d := range p.WeekendDays {
		if d == night.Weekday() {
			return true
		}
	}
	return false
}

// SortedWeekendDays returns a sorted copy of the weekend definition
// (deterministic diagnostics).
func (p PlatformPricingPolicy) SortedWeekendDays() []time.Weekday {
	out := make([]time.Weekday, len(p.WeekendDays))
	copy(out, p.WeekendDays)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
