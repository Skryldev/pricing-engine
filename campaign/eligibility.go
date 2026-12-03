package campaign

import (
	"github.com/skryldev/pricing-engine"
	"github.com/skryldev/pricing-engine/discount"
	"github.com/skryldev/pricing-engine/event"
	"github.com/skryldev/pricing-engine/money"
)

// Rejection reasons are safe, stable codes explaining ineligibility. Checks
// run in a fixed order and all failures are collected, so results are both
// deterministic and maximally explainable.
const (
	ReasonCampaignInactive     discount.RejectionReason = "CAMPAIGN_INACTIVE"
	ReasonScopeMismatch        discount.RejectionReason = "CAMPAIGN_SCOPE_MISMATCH"
	ReasonValidityMismatch     discount.RejectionReason = "CAMPAIGN_CHECKIN_OUTSIDE_VALIDITY"
	ReasonMinStayNotMet        discount.RejectionReason = "CAMPAIGN_MIN_STAY_NOT_MET"
	ReasonMinBookingNotMet     discount.RejectionReason = "CAMPAIGN_MIN_BOOKING_NOT_MET"
	ReasonGuestConditionNotMet discount.RejectionReason = "CAMPAIGN_GUEST_CONDITION_NOT_MET"
	ReasonEventConditionNotMet discount.RejectionReason = "CAMPAIGN_EVENT_CONDITION_NOT_MET"
)

// EligibilityContext is the caller-supplied evaluation snapshot.
type EligibilityContext struct {
	// PropertyID and HostID identify the quoted property.
	PropertyID pricing.PropertyID
	HostID     pricing.HostID
	// CheckIn is the stay's check-in date (validity is check-in based).
	CheckIn pricing.CalendarDate
	// Nights is the stay length in nights.
	Nights int
	// TotalGuests is adults + children.
	TotalGuests int
	// BookingBase is the pre-discount subtotal.
	BookingBase money.Money
	// Events is the stay's event coverage index; nil means no events are in
	// scope, which makes event conditions unmet (never silently satisfied).
	Events *event.CalendarIndex
}

// EligibilityResult states eligibility and, when ineligible, every failed
// check in fixed order.
type EligibilityResult struct {
	Eligible bool
	Reasons  []discount.RejectionReason
}

// EvaluateEligibility checks all campaign conditions against the context.
//
// Check order (fixed, documented):
//
//  1. Active lifecycle flag.
//  2. Scope match against the property snapshot.
//  3. Check-in inside the validity window.
//  4. Minimum stay length.
//  5. Minimum booking amount (pre-discount subtotal).
//  6. Guest-count conditions.
//  7. Event condition (stay must overlap the event's coverage).
//
// All failures are collected; an empty reason list means eligible.
func EvaluateEligibility(c Campaign, ctx EligibilityContext) EligibilityResult {
	var reasons []discount.RejectionReason
	add := func(r discount.RejectionReason) {
		reasons = append(reasons, r)
	}
	if !c.Active {
		add(ReasonCampaignInactive)
	}
	if !c.MatchesScope(ctx.PropertyID, ctx.HostID) {
		add(ReasonScopeMismatch)
	}
	if !c.Validity.Contains(ctx.CheckIn) {
		add(ReasonValidityMismatch)
	}
	if c.MinStayNights > ctx.Nights {
		add(ReasonMinStayNotMet)
	}
	if c.MinBookingAmount.IsPositive() {
		cmp, err := ctx.BookingBase.Compare(c.MinBookingAmount)
		if err != nil {
			// Currency problems make the comparison meaningless: treat as
			// unmet (the quote engine validates currencies beforehand, so in
			// practice this branch is unreachable).
			add(ReasonMinBookingNotMet)
		} else if cmp < 0 {
			add(ReasonMinBookingNotMet)
		}
	}
	if (c.MinGuests > 0 && ctx.TotalGuests < c.MinGuests) ||
		(c.MaxGuests > 0 && ctx.TotalGuests > c.MaxGuests) {
		add(ReasonGuestConditionNotMet)
	}
	if !c.EventCondition.IsZero() {
		if ctx.Events == nil || !ctx.Events.CoversAnyNight([]pricing.EventID{c.EventCondition}) {
			add(ReasonEventConditionNotMet)
		}
	}
	return EligibilityResult{Eligible: len(reasons) == 0, Reasons: reasons}
}
