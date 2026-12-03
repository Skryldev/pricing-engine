package quote

import (
	"time"

	"github.com/skryldev/pricing-engine"
	"github.com/skryldev/pricing-engine/discount"
	"github.com/skryldev/pricing-engine/money"
	"github.com/skryldev/pricing-engine/policy"
	"github.com/skryldev/pricing-engine/tariff"
)

// Quote is the complete, explainable pricing result. It is a calculation
// result - not a booking confirmation and not an unconditional price
// guarantee: the Application Layer must revalidate eligibility, usage limits
// and conditions atomically during booking creation.
//
// Every slice is deterministically ordered; repeated evaluation of the same
// input produces a deeply identical quote.
type Quote struct {
	// QuoteID echoes the caller's correlation token (empty if unset).
	QuoteID string `json:"quote_id,omitempty"`
	// Currency is always the canonical TOMAN.
	Currency money.Currency `json:"currency"`
	// Stay echoes the quoted stay (check-in inclusive, check-out exclusive).
	Stay pricing.StayPeriod `json:"stay"`
	// Nights is the number of nights.
	Nights int `json:"nights"`
	// PerNight is the per-night breakdown, ascending by night.
	PerNight []NightBreakdown `json:"per_night"`
	// SelectedTariffIDs lists the winning tariffs (unique, sorted).
	SelectedTariffIDs []pricing.TariffID `json:"selected_tariff_ids"`
	// RelevantEventIDs lists active events covering at least one night
	// (sorted).
	RelevantEventIDs []pricing.EventID `json:"relevant_event_ids"`
	// BasePrice is the sum of nightly tariff prices (after policy bounds).
	BasePrice money.Money `json:"base_price"`
	// AdditionalGuestCharges is the sum of extra-guest fees.
	AdditionalGuestCharges money.Money `json:"additional_guest_charges"`
	// OtherFees lists the fees applied to the stay (per-night fees carry
	// their stay total; per-stay fees appear once).
	OtherFees []FeeLine `json:"other_fees"`
	// EligibleDiscounts lists the candidates that passed eligibility
	// (sorted by candidate ID).
	EligibleDiscounts []discount.Candidate `json:"eligible_discounts"`
	// AppliedDiscounts lists the applied discounts in application order
	// (policy group order, then the group's internal order).
	AppliedDiscounts []discount.Application `json:"applied_discounts"`
	// RejectedDiscounts lists every non-applied candidate with a safe
	// reason code, sorted by candidate ID. It includes both
	// eligibility-rejected and stacking-rejected candidates.
	RejectedDiscounts []discount.Rejection `json:"rejected_discounts"`
	// Sponsorship splits the applied discount per funding party.
	Sponsorship discount.SponsorSummary `json:"sponsorship"`
	// Subtotal = BasePrice + AdditionalGuestCharges + other fees.
	Subtotal money.Money `json:"subtotal"`
	// TotalDiscount is the sum of effective discount amounts.
	TotalDiscount money.Money `json:"total_discount"`
	// FinalPayable = Subtotal - TotalDiscount; always >= 0 and >= the
	// policy floor.
	FinalPayable money.Money `json:"final_payable"`
	// PricingPolicyVersion echoes the pricing policy version.
	PricingPolicyVersion string `json:"pricing_policy_version"`
	// DiscountPolicyVersion echoes the discount policy version.
	DiscountPolicyVersion string `json:"discount_policy_version"`
	// EvaluatedAt is the explicit evaluation instant supplied in the input.
	EvaluatedAt time.Time `json:"evaluated_at"`
	// ExpiresAt carries the quote expiration metadata when the pricing
	// policy defines a TTL; the zero time means "no expiration metadata".
	ExpiresAt time.Time `json:"expires_at,omitempty"`
	// NightlyDiscountAllocation spreads the total discount across nights
	// proportionally to nightly totals using the deterministic
	// largest-remainder method (informational; sums exactly to
	// TotalDiscount). Nil when the total is zero or no positive nightly
	// weights exist (per-stay-fee-only discounting).
	NightlyDiscountAllocation []NightDiscountAllocation `json:"nightly_discount_allocation,omitempty"`
}

// FeeLine reports one fee with its unit amount and its stay total.
type FeeLine struct {
	Kind       string      `json:"kind"`
	Name       string      `json:"name"`
	Mode       FeeMode     `json:"mode"`
	UnitAmount money.Money `json:"unit_amount"`
	Total      money.Money `json:"total"`
}

// NightBreakdown explains one night completely: which tariff won and why,
// which policy bounds adjusted the price, what the guest charges and fees
// were, which events covered the night, and what the night cost.
type NightBreakdown struct {
	// Night is the local property calendar date of the night.
	Night pricing.CalendarDate `json:"night"`
	// TariffID is the winning tariff.
	TariffID pricing.TariffID `json:"tariff_id"`
	// TariffName is the winning tariff's label.
	TariffName string `json:"tariff_name"`
	// ResolvedPrice is the tariff's price before platform bounds.
	ResolvedPrice money.Money `json:"resolved_price"`
	// PolicyAdjustments lists nightly bound applications (floor/cap).
	PolicyAdjustments []policy.Adjustment `json:"policy_adjustments,omitempty"`
	// NightlyPrice is the price after platform bounds; what the night costs
	// before add-ons.
	NightlyPrice money.Money `json:"nightly_price"`
	// ExtraGuestCount is the number of chargeable extra guests.
	ExtraGuestCount int `json:"extra_guest_count"`
	// ExtraGuestFee is the extra-guest charge for this night.
	ExtraGuestFee money.Money `json:"extra_guest_fee"`
	// Fees lists per-night fees applied to this night.
	Fees []FeeLine `json:"fees,omitempty"`
	// NightTotal = NightlyPrice + ExtraGuestFee + per-night fees.
	NightTotal money.Money `json:"night_total"`
	// EventIDs lists active events covering this night (sorted).
	EventIDs []pricing.EventID `json:"event_ids,omitempty"`
	// Resolution is the tariff resolution explanation (all candidates
	// traced, sorted by tariff ID).
	Resolution tariff.Explanation `json:"resolution"`
}

// NightDiscountAllocation is the informational per-night share of the total
// discount.
type NightDiscountAllocation struct {
	Night  pricing.CalendarDate `json:"night"`
	Amount money.Money          `json:"amount"`
}
