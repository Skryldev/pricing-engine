package coupon

import (
	"github.com/skryldev/pricing-engine"
	"github.com/skryldev/pricing-engine/discount"
	"github.com/skryldev/pricing-engine/money"
)

// Rejection reasons are safe, stable codes. Checks run in a fixed order and
// all failures are collected.
const (
	ReasonCouponInactive      discount.RejectionReason = "COUPON_INACTIVE"
	ReasonValidityMismatch    discount.RejectionReason = "COUPON_OUTSIDE_VALIDITY"
	ReasonStayWindowMismatch  discount.RejectionReason = "COUPON_STAY_WINDOW_MISMATCH"
	ReasonMinBookingNotMet    discount.RejectionReason = "COUPON_MIN_BOOKING_NOT_MET"
	ReasonNotAssigned         discount.RejectionReason = "COUPON_NOT_ASSIGNED_TO_CUSTOMER"
	ReasonGlobalUsageExceeded discount.RejectionReason = "COUPON_GLOBAL_LIMIT_REACHED"
	ReasonUserUsageExceeded   discount.RejectionReason = "COUPON_USER_LIMIT_REACHED"
)

// EligibilityContext is the caller-supplied evaluation snapshot.
type EligibilityContext struct {
	// CustomerID is the quoting user.
	CustomerID pricing.UserID
	// EvalDate is the local evaluation date (evaluation time converted in
	// the property timezone) - the quote engine performs the conversion.
	EvalDate pricing.CalendarDate
	// CheckIn is the stay's check-in date.
	CheckIn pricing.CalendarDate
	// BookingBase is the pre-discount subtotal.
	BookingBase money.Money
	// Usage is the trusted usage snapshot for this coupon.
	Usage UsageSnapshot
}

// EligibilityResult states eligibility and, when ineligible, every failed
// check in fixed order.
type EligibilityResult struct {
	Eligible bool
	Reasons  []discount.RejectionReason
}

// EvaluateEligibility checks all coupon conditions.
//
// Check order (fixed, documented):
//
//  1. Active lifecycle flag.
//  2. Evaluation date inside the validity window (property-local date).
//  3. Check-in inside the stay window (when enabled).
//  4. Minimum booking amount (pre-discount subtotal).
//  5. Assignment (public, or customer in the user list).
//  6. Global usage limit against the snapshot.
//  7. Per-user usage limit against the snapshot.
//
// Note: passing this evaluation is not a quota reservation. The Application
// Layer must atomically revalidate limits and redeem at booking time.
func EvaluateEligibility(c Coupon, ctx EligibilityContext) EligibilityResult {
	var reasons []discount.RejectionReason
	add := func(r discount.RejectionReason) { reasons = append(reasons, r) }

	if !c.Active {
		add(ReasonCouponInactive)
	}
	if !c.Validity.Contains(ctx.EvalDate) {
		add(ReasonValidityMismatch)
	}
	if c.HasStayWindow && !c.StayWindow.Contains(ctx.CheckIn) {
		add(ReasonStayWindowMismatch)
	}
	if c.MinBookingAmount.IsPositive() {
		cmp, err := ctx.BookingBase.Compare(c.MinBookingAmount)
		if err != nil || cmp < 0 {
			add(ReasonMinBookingNotMet)
		}
	}
	if !c.Assignment.Allows(ctx.CustomerID) {
		add(ReasonNotAssigned)
	}
	if c.GlobalUsage.Exceeds(ctx.Usage.TotalUsed) {
		add(ReasonGlobalUsageExceeded)
	}
	if c.PerUserUsage.Exceeds(ctx.Usage.UsedByCustomer) {
		add(ReasonUserUsageExceeded)
	}
	return EligibilityResult{Eligible: len(reasons) == 0, Reasons: reasons}
}
