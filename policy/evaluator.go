package policy

import (
	"github.com/skryldev/pricing-engine"
	"github.com/skryldev/pricing-engine/money"
)

// AdjustmentKind classifies a nightly price correction applied by the
// platform pricing policy.
type AdjustmentKind string

const (
	// AdjustmentFloorApplied: the resolved price was below the mandatory
	// platform floor and was raised.
	AdjustmentFloorApplied AdjustmentKind = "MIN_NIGHTLY_PRICE_FLOOR_APPLIED"
	// AdjustmentCapApplied: the resolved price was above the mandatory
	// platform cap and was lowered.
	AdjustmentCapApplied AdjustmentKind = "MAX_NIGHTLY_PRICE_CAP_APPLIED"
)

// Adjustment records one nightly price correction with its before/after
// amounts, so quotes can explain every policy intervention.
type Adjustment struct {
	Kind AdjustmentKind `json:"kind"`
	From money.Money    `json:"from"`
	To   money.Money    `json:"to"`
}

// ApplyNightlyBounds clamps a resolved nightly price to the platform's
// mandatory floor and cap. Unset bounds (zero Money) are ignored. The result
// carries the applied adjustments in fixed order (floor first, then cap); an
// in-range price returns no adjustments. Currency mismatches are errors.
func (p PlatformPricingPolicy) ApplyNightlyBounds(price money.Money) (money.Money, []Adjustment, error) {
	if err := price.EnsureNonNegative("nightly price"); err != nil {
		return money.Money{}, nil, err
	}
	result := price
	var adjustments []Adjustment
	if !p.MinNightlyPrice.IsZero() {
		if !p.MinNightlyPrice.SameCurrency(price) {
			return money.Money{}, nil, pricing.NewArithmeticErrorf("bounds_currency_mismatch",
				"min nightly price currency %s does not match price currency %s", p.MinNightlyPrice.Currency(), price.Currency())
		}
		cmp, err := result.Compare(p.MinNightlyPrice)
		if err != nil {
			return money.Money{}, nil, err
		}
		if cmp < 0 {
			adjustments = append(adjustments, Adjustment{Kind: AdjustmentFloorApplied, From: result, To: p.MinNightlyPrice})
			result = p.MinNightlyPrice
		}
	}
	if !p.MaxNightlyPrice.IsZero() {
		if !p.MaxNightlyPrice.SameCurrency(price) {
			return money.Money{}, nil, pricing.NewArithmeticErrorf("bounds_currency_mismatch",
				"max nightly price currency %s does not match price currency %s", p.MaxNightlyPrice.Currency(), price.Currency())
		}
		cmp, err := result.Compare(p.MaxNightlyPrice)
		if err != nil {
			return money.Money{}, nil, err
		}
		if cmp > 0 {
			adjustments = append(adjustments, Adjustment{Kind: AdjustmentCapApplied, From: result, To: p.MaxNightlyPrice})
			result = p.MaxNightlyPrice
		}
	}
	return result, adjustments, nil
}
