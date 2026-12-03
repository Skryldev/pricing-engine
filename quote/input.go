// Package quote integrates the whole domain into end-to-end, fully
// explainable price quotations.
//
// Calculate receives a complete, caller-supplied snapshot (property, customer,
// stay, guests, tariffs, events, campaigns, coupons, usage snapshots, both
// platform policies, evaluation time, property timezone and currency context)
// and returns a Quote in which every night and every discount decision can be
// explained. The engine performs no I/O, consults no clock, and draws no
// randomness; the same input always yields the same quote.
package quote

import (
	"time"

	"github.com/skryldev/pricing-engine"
	"github.com/skryldev/pricing-engine/campaign"
	"github.com/skryldev/pricing-engine/coupon"
	"github.com/skryldev/pricing-engine/discount"
	"github.com/skryldev/pricing-engine/event"
	"github.com/skryldev/pricing-engine/money"
	"github.com/skryldev/pricing-engine/policy"
	"github.com/skryldev/pricing-engine/tariff"
)

// FeeMode selects how an additional fee recurs.
type FeeMode string

const (
	// FeePerNight applies the fee once per night.
	FeePerNight FeeMode = "PER_NIGHT"
	// FeePerStay applies the fee once per stay (e.g. cleaning).
	FeePerStay FeeMode = "PER_STAY"
)

// Valid reports whether the fee mode is defined.
func (m FeeMode) Valid() bool {
	switch m {
	case FeePerNight, FeePerStay:
		return true
	default:
		return false
	}
}

// AdditionalFee is a caller-defined fee beyond the nightly tariff.
type AdditionalFee struct {
	// Kind is a stable machine key (e.g. "cleaning", "service").
	Kind string `json:"kind"`
	// Name is a human-readable label.
	Name string `json:"name"`
	// Amount is the unit amount.
	Amount money.Money `json:"amount"`
	// Mode selects per-night or per-stay recurrence.
	Mode FeeMode `json:"mode"`
}

// Validate enforces fee invariants.
func (f AdditionalFee) Validate() error {
	if err := pricing.ValidateToken("fee kind", f.Kind, 1, 64); err != nil {
		return err
	}
	if err := pricing.ValidateLabel("fee name", f.Name, 200); err != nil {
		return err
	}
	if err := f.Amount.EnsureNonNegative("fee amount"); err != nil {
		return err
	}
	if !f.Mode.Valid() {
		return pricing.NewValidationError("fee_mode_invalid", "fee mode %q is not defined", f.Mode)
	}
	return nil
}

// GuestCounts is the strongly typed guest composition.
type GuestCounts struct {
	// Adults must be >= 1.
	Adults int `json:"adults"`
	// Children must be >= 0.
	Children int `json:"children"`
}

// Total returns adults + children.
func (g GuestCounts) Total() int { return g.Adults + g.Children }

// Validate enforces guest invariants (at least one adult, no negatives).
func (g GuestCounts) Validate() error {
	if g.Adults < 1 {
		return pricing.NewValidationError("guests_adults_required",
			"at least one adult is required, got %d", g.Adults)
	}
	if g.Children < 0 {
		return pricing.NewValidationError("guests_children_negative",
			"children count must not be negative, got %d", g.Children)
	}
	return nil
}

// PropertySnapshot is the trusted property data the quote needs.
type PropertySnapshot struct {
	// PropertyID identifies the property.
	PropertyID pricing.PropertyID `json:"property_id"`
	// HostID identifies the owning host.
	HostID pricing.HostID `json:"host_id"`
	// BaseGuests is the guest count included in the nightly price.
	BaseGuests int `json:"base_guests"`
	// MaxGuests is the capacity limit.
	MaxGuests int `json:"max_guests"`
	// ExtraGuestFeePerNight is charged for each guest above BaseGuests on
	// every night (zero = no charge).
	ExtraGuestFeePerNight money.Money `json:"extra_guest_fee_per_night"`
	// AdditionalFees are caller-defined fees.
	AdditionalFees []AdditionalFee `json:"additional_fees,omitempty"`
}

// Validate enforces property invariants.
func (p PropertySnapshot) Validate() error {
	if p.PropertyID.IsZero() {
		return pricing.NewValidationError("id_required", "property id must not be empty")
	}
	if _, err := pricing.NewPropertyID(string(p.PropertyID)); err != nil {
		return err
	}
	if p.HostID.IsZero() {
		return pricing.NewValidationError("id_required", "host id must not be empty")
	}
	if _, err := pricing.NewHostID(string(p.HostID)); err != nil {
		return err
	}
	if p.BaseGuests < 1 {
		return pricing.NewValidationError("base_guests_invalid",
			"base guests must be at least 1, got %d", p.BaseGuests)
	}
	if p.MaxGuests < p.BaseGuests {
		return pricing.NewValidationError("max_guests_invalid",
			"max guests (%d) must not be below base guests (%d)", p.MaxGuests, p.BaseGuests)
	}
	if err := p.ExtraGuestFeePerNight.EnsureNonNegative("extra guest fee"); err != nil {
		return err
	}
	for _, f := range p.AdditionalFees {
		if err := f.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// ExtraGuestCount returns how many guests are charged above the base.
func (p PropertySnapshot) ExtraGuestCount(totalGuests int) int {
	extra := totalGuests - p.BaseGuests
	if extra < 0 {
		return 0
	}
	return extra
}

// CustomerSnapshot is the trusted customer data.
type CustomerSnapshot struct {
	UserID pricing.UserID `json:"user_id"`
}

// Validate enforces customer invariants.
func (c CustomerSnapshot) Validate() error {
	if c.UserID.IsZero() {
		return pricing.NewValidationError("id_required", "customer user id must not be empty")
	}
	_, err := pricing.NewUserID(string(c.UserID))
	return err
}

// Input is the complete, immutable-style snapshot for one quote. Callers
// construct it from repositories under authorization; the engine treats every
// slice as read-only and never mutates or reorders the caller's data.
type Input struct {
	// QuoteID is an optional caller-supplied correlation token.
	QuoteID string `json:"quote_id,omitempty"`
	// Property is the property snapshot.
	Property PropertySnapshot `json:"property"`
	// Customer is the customer snapshot.
	Customer CustomerSnapshot `json:"customer"`
	// Stay uses booking semantics: check-in inclusive, check-out exclusive.
	Stay pricing.StayPeriod `json:"stay"`
	// Guests is the guest composition.
	Guests GuestCounts `json:"guests"`
	// Tariffs are the candidate nightly price rules (all lifecycle states;
	// inactive ones are traced and skipped).
	Tariffs []tariff.Tariff `json:"tariffs"`
	// Events are the candidate calendar events (inactive ones never cover).
	Events []event.Event `json:"events"`
	// Campaigns are the candidate campaigns.
	Campaigns []campaign.Campaign `json:"campaigns"`
	// Coupons are the candidate coupons.
	Coupons []coupon.Coupon `json:"coupons"`
	// CouponUsage carries exactly one usage snapshot per supplied coupon;
	// missing or foreign entries are validation errors (no silent defaults).
	CouponUsage []coupon.UsageEntry `json:"coupon_usage"`
	// PricingPolicy is the platform pricing policy.
	PricingPolicy policy.PlatformPricingPolicy `json:"pricing_policy"`
	// DiscountPolicy is the platform discount policy.
	DiscountPolicy discount.PlatformDiscountPolicy `json:"discount_policy"`
	// EvaluationTime is the explicit evaluation instant (no hidden clock).
	EvaluationTime time.Time `json:"evaluation_time"`
	// PropertyTimezone is the explicit property timezone; it converts the
	// evaluation instant to the property-local date for coupon validity.
	PropertyTimezone *time.Location `json:"-"`
	// Currency is the currency context; it must be the canonical TOMAN.
	Currency money.Currency `json:"currency"`
}

// Validate deep-validates the whole snapshot. It verifies identities, stay
// shape, guest capacity, policy validity, uniqueness of every identifier
// class, the coupon usage bijection, event-reference integrity, and the
// canonical-Toman invariant for every monetary field in the snapshot.
func (in Input) Validate() error {
	if in.PropertyTimezone == nil {
		return pricing.NewValidationError("timezone_required",
			"the property timezone must be supplied explicitly")
	}
	if in.EvaluationTime.IsZero() {
		return pricing.NewValidationError("evaluation_time_required",
			"the evaluation time must be supplied explicitly")
	}
	if in.QuoteID != "" {
		if err := pricing.ValidateToken("quote id", in.QuoteID, 4, 128); err != nil {
			return err
		}
	}
	if in.Currency != money.CurrencyToman {
		return pricing.NewValidationError("currency_not_canonical",
			"the engine calculates in %s only; got %q", money.CurrencyToman, in.Currency)
	}
	if err := in.Property.Validate(); err != nil {
		return err
	}
	if err := in.Customer.Validate(); err != nil {
		return err
	}
	if err := in.PricingPolicy.Validate(); err != nil {
		return err
	}
	if err := in.DiscountPolicy.Validate(); err != nil {
		return err
	}
	if err := in.Guests.Validate(); err != nil {
		return err
	}
	if err := in.Stay.Validate(); err != nil {
		return err
	}
	if in.Stay.Nights() > int64(in.PricingPolicy.MaxStayNights) {
		return pricing.NewValidationError("stay_too_long",
			"the stay of %d nights exceeds the policy maximum of %d nights",
			in.Stay.Nights(), in.PricingPolicy.MaxStayNights)
	}
	if total := in.Guests.Total(); total > in.Property.MaxGuests {
		return pricing.NewValidationError("guests_exceed_capacity",
			"%d guests exceed the property capacity of %d", total, in.Property.MaxGuests)
	}
	// Currency sweep over every monetary field in the snapshot.
	if err := in.validateCurrencies(); err != nil {
		return err
	}
	// Identifier uniqueness per class.
	if err := tariff.ValidateTariffIDs(in.Tariffs); err != nil {
		return err
	}
	if err := event.ValidateEvents(in.Events); err != nil {
		return err
	}
	if err := campaign.ValidateCampaigns(in.Campaigns); err != nil {
		return err
	}
	if err := coupon.ValidateCoupons(in.Coupons); err != nil {
		return err
	}
	// Coupon usage bijection.
	if err := validateCouponUsage(in.Coupons, in.CouponUsage); err != nil {
		return err
	}
	// Every referenced event must be present in the snapshot.
	return validateEventReferences(in.Tariffs, in.Campaigns, in.Events)
}

// validateCurrencies enforces the canonical currency on every monetary value.
func (in Input) validateCurrencies() error {
	check := func(what string, m money.Money) error {
		if !m.IsToman() {
			return pricing.NewValidationErrorf("money_not_toman",
				"%s must be denominated in %s, got %q", what, money.CurrencyToman, m.Currency())
		}
		return nil
	}
	if err := check("extra guest fee", in.Property.ExtraGuestFeePerNight); err != nil {
		return err
	}
	for _, f := range in.Property.AdditionalFees {
		if err := check("fee "+f.Kind, f.Amount); err != nil {
			return err
		}
	}
	for _, t := range in.Tariffs {
		if err := check("tariff "+string(t.ID), t.NightlyPrice); err != nil {
			return err
		}
	}
	for _, c := range in.Campaigns {
		if c.MinBookingAmount.IsPositive() {
			if err := check("campaign "+string(c.ID)+" min booking", c.MinBookingAmount); err != nil {
				return err
			}
		}
		if c.Discount.Amount.IsPositive() {
			if err := check("campaign "+string(c.ID)+" discount", c.Discount.Amount); err != nil {
				return err
			}
		}
		if c.Discount.HasMaxCap {
			if err := check("campaign "+string(c.ID)+" cap", c.Discount.MaxCap); err != nil {
				return err
			}
		}
	}
	for _, c := range in.Coupons {
		if c.MinBookingAmount.IsPositive() {
			if err := check("coupon "+string(c.ID)+" min booking", c.MinBookingAmount); err != nil {
				return err
			}
		}
		if c.Discount.Amount.IsPositive() {
			if err := check("coupon "+string(c.ID)+" discount", c.Discount.Amount); err != nil {
				return err
			}
		}
		if c.Discount.HasMaxCap {
			if err := check("coupon "+string(c.ID)+" cap", c.Discount.MaxCap); err != nil {
				return err
			}
		}
	}
	if in.PricingPolicy.MinNightlyPrice.IsPositive() {
		if err := check("pricing policy min nightly", in.PricingPolicy.MinNightlyPrice); err != nil {
			return err
		}
	}
	if in.PricingPolicy.MaxNightlyPrice.IsPositive() {
		if err := check("pricing policy max nightly", in.PricingPolicy.MaxNightlyPrice); err != nil {
			return err
		}
	}
	if in.DiscountPolicy.MinPayable.IsPositive() {
		if err := check("discount policy min payable", in.DiscountPolicy.MinPayable); err != nil {
			return err
		}
	}
	return nil
}

// validateCouponUsage requires exactly one usage entry per coupon, and no
// foreign entries: missing snapshots would silently overstate quota, and
// foreign ones indicate a malformed snapshot.
func validateCouponUsage(coupons []coupon.Coupon, usage []coupon.UsageEntry) error {
	want := make(map[pricing.CouponID]struct{}, len(coupons))
	for _, c := range coupons {
		want[c.ID] = struct{}{}
	}
	seen := make(map[pricing.CouponID]struct{}, len(usage))
	for _, u := range usage {
		if _, ok := want[u.CouponID]; !ok {
			return pricing.NewValidationError("usage_entry_foreign",
				"usage snapshot references coupon %q which is not part of the input", u.CouponID)
		}
		if _, dup := seen[u.CouponID]; dup {
			return pricing.NewValidationError("usage_entry_duplicate",
				"usage snapshots contain duplicate entries for coupon %q", u.CouponID)
		}
		seen[u.CouponID] = struct{}{}
		if err := u.Snapshot.Validate(); err != nil {
			return err
		}
	}
	if len(seen) != len(want) {
		return pricing.NewValidationError("usage_entry_missing",
			"every supplied coupon requires a usage snapshot; %d of %d present", len(seen), len(want))
	}
	return nil
}

// validateEventReferences ensures every event referenced by tariffs or
// campaigns exists in the events snapshot (active or inactive). Missing
// references are snapshot integrity errors, never silent no-matches.
func validateEventReferences(tariffs []tariff.Tariff, campaigns []campaign.Campaign, events []event.Event) error {
	known := make(map[pricing.EventID]struct{}, len(events))
	for _, e := range events {
		known[e.ID] = struct{}{}
	}
	missingSet := make(map[pricing.EventID]struct{})
	for _, t := range tariffs {
		if t.Condition.Kind != tariff.ConditionEvent {
			continue
		}
		for _, id := range t.Condition.EventIDs {
			if _, ok := known[id]; !ok {
				missingSet[id] = struct{}{}
			}
		}
	}
	for _, c := range campaigns {
		if !c.EventCondition.IsZero() {
			if _, ok := known[c.EventCondition]; !ok {
				missingSet[c.EventCondition] = struct{}{}
			}
		}
	}
	if len(missingSet) == 0 {
		return nil
	}
	ids := make([]pricing.EventID, 0, len(missingSet))
	for id := range missingSet {
		ids = append(ids, id)
	}
	sortEventIDs(ids)
	return pricing.NewValidationError("event_reference_missing",
		"tariffs or campaigns reference events not present in the snapshot: %v", ids)
}

func sortEventIDs(ids []pricing.EventID) {
	for i := 1; i < len(ids); i++ {
		for j := i; j > 0 && ids[j-1] > ids[j]; j-- {
			ids[j-1], ids[j] = ids[j], ids[j-1]
		}
	}
}
