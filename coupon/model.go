// Package coupon models redeemable discount codes with assignment and
// usage-limit semantics.
//
// The engine evaluates coupon eligibility from caller-supplied snapshots
// (definition, assignment, usage counters) and produces discount candidates.
// It never decrements counters, reserves quota, consumes codes, or persists
// redemptions: quota enforcement and redemption are atomic Application Layer
// responsibilities during booking creation, because eligibility at quote time
// never guarantees quota availability afterwards.
package coupon

import (
	"github.com/skryldev/pricing-engine"
	"github.com/skryldev/pricing-engine/discount"
	"github.com/skryldev/pricing-engine/money"
)

// AssignmentKind selects who may redeem a coupon.
type AssignmentKind string

const (
	// AssignmentPublic: any authenticated customer.
	AssignmentPublic AssignmentKind = "PUBLIC"
	// AssignmentUserList: only the listed users (a coupon for a single user
	// is a list with one entry).
	AssignmentUserList AssignmentKind = "USER_LIST"
)

// Valid reports whether the assignment kind is defined.
func (k AssignmentKind) Valid() bool {
	switch k {
	case AssignmentPublic, AssignmentUserList:
		return true
	default:
		return false
	}
}

// Assignment is the user-eligibility rule of a coupon. Public coupons must
// not carry a user list; user-list coupons must carry a non-empty, duplicate-
// free list. The list is stored sorted (copied), so membership checks are
// deterministic binary searches.
type Assignment struct {
	Kind  AssignmentKind   `json:"kind"`
	Users []pricing.UserID `json:"users,omitempty"`
}

// NewAssignment validates and builds an assignment.
func NewAssignment(kind AssignmentKind, users []pricing.UserID) (Assignment, error) {
	a := Assignment{Kind: kind, Users: users}
	if err := a.Validate(); err != nil {
		return Assignment{}, err
	}
	return a, nil
}

// Validate enforces assignment invariants and normalizes storage order.
func (a Assignment) Validate() error {
	if !a.Kind.Valid() {
		return pricing.NewValidationError("assignment_kind_invalid",
			"assignment kind %q is not defined", a.Kind)
	}
	switch a.Kind {
	case AssignmentPublic:
		if len(a.Users) > 0 {
			return pricing.NewValidationError("assignment_users_forbidden",
				"public coupons must not carry a user list")
		}
	case AssignmentUserList:
		if len(a.Users) == 0 {
			return pricing.NewValidationError("assignment_users_required",
				"user-list coupons require at least one user")
		}
		seen := make(map[pricing.UserID]struct{}, len(a.Users))
		for _, u := range a.Users {
			if u.IsZero() {
				return pricing.NewValidationError("assignment_user_empty",
					"assignments must not contain empty user ids")
			}
			if _, err := pricing.NewUserID(string(u)); err != nil {
				return err
			}
			if _, dup := seen[u]; dup {
				return pricing.NewValidationError("assignment_user_duplicate",
					"assignments must not contain duplicate user ids")
			}
			seen[u] = struct{}{}
		}
	}
	return nil
}

// Normalize returns a copy of the assignment with the user list sorted. Call
// it once at construction boundaries; the engine treats the result as the
// canonical form and compares membership by binary search.
func (a Assignment) Normalize() Assignment {
	out := a
	if len(a.Users) > 0 {
		sortedU := make([]pricing.UserID, len(a.Users))
		copy(sortedU, a.Users)
		for i := 1; i < len(sortedU); i++ {
			for j := i; j > 0 && sortedU[j-1] > sortedU[j]; j-- {
				sortedU[j-1], sortedU[j] = sortedU[j], sortedU[j-1]
			}
		}
		out.Users = sortedU
	}
	return out
}

// Allows reports whether the customer may redeem the coupon.
func (a Assignment) Allows(u pricing.UserID) bool {
	switch a.Kind {
	case AssignmentPublic:
		return true
	case AssignmentUserList:
		lo, hi := 0, len(a.Users)
		for lo < hi {
			mid := (lo + hi) / 2
			if a.Users[mid] < u {
				lo = mid + 1
			} else {
				hi = mid
			}
		}
		return lo < len(a.Users) && a.Users[lo] == u
	default:
		return false
	}
}

// LimitKind selects the usage-limit mode.
type LimitKind string

const (
	// LimitUnlimited: no usage cap (0 usage allowed by the snapshot check
	// logic; quota enforcement stays with the Application Layer).
	LimitUnlimited LimitKind = "UNLIMITED"
	// LimitFinite: capped at Max redemptions (strictly positive).
	LimitFinite LimitKind = "FINITE"
)

// Valid reports whether the limit kind is defined.
func (k LimitKind) Valid() bool {
	switch k {
	case LimitUnlimited, LimitFinite:
		return true
	default:
		return false
	}
}

// UsageLimit is an explicit usage cap. The two-field shape removes the
// ambiguity of a bare zero: unlimited is expressed as LimitUnlimited, and a
// finite cap must be positive. Exhaustion makes the coupon ineligible at
// evaluation time; the Application Layer still revalidates atomically at
// booking time.
type UsageLimit struct {
	Kind LimitKind `json:"kind"`
	Max  int64     `json:"max"`
}

// Validate enforces limit invariants.
func (l UsageLimit) Validate() error {
	if !l.Kind.Valid() {
		return pricing.NewValidationError("usage_limit_kind_invalid",
			"usage limit kind %q is not defined", l.Kind)
	}
	if l.Kind == LimitFinite && l.Max <= 0 {
		return pricing.NewValidationError("usage_limit_max_invalid",
			"finite usage limits require a positive max")
	}
	return nil
}

// Exceeds reports whether the observed used count has exhausted the limit.
func (l UsageLimit) Exceeds(used int64) bool {
	if l.Kind != LimitFinite {
		return false
	}
	return used >= l.Max
}

// UsageSnapshot is the trusted usage observation for one coupon at
// evaluation time, supplied by the Application Layer.
type UsageSnapshot struct {
	TotalUsed      int64 `json:"total_used"`
	UsedByCustomer int64 `json:"used_by_customer"`
}

// Validate enforces non-negative counters.
func (u UsageSnapshot) Validate() error {
	if u.TotalUsed < 0 || u.UsedByCustomer < 0 {
		return pricing.NewValidationError("usage_snapshot_negative",
			"usage counters must not be negative")
	}
	if u.UsedByCustomer > u.TotalUsed {
		return pricing.NewValidationError("usage_snapshot_inconsistent",
			"per-customer usage must not exceed total usage")
	}
	return nil
}

// UsageEntry ties a usage snapshot to its coupon.
type UsageEntry struct {
	CouponID pricing.CouponID `json:"coupon_id"`
	Snapshot UsageSnapshot    `json:"snapshot"`
}

// Coupon is a redeemable discount definition.
type Coupon struct {
	// ID uniquely identifies the coupon definition.
	ID pricing.CouponID `json:"id"`
	// Code is the redeemable token (public identifier, strongly validated).
	Code string `json:"code"`
	// Assignment selects who may redeem.
	Assignment Assignment `json:"assignment"`
	// Validity is the evaluation-date window: the local evaluation date (in
	// the property timezone) must fall inside, inclusive.
	Validity pricing.DateRange `json:"validity"`
	// HasStayWindow enables StayWindow.
	HasStayWindow bool `json:"has_stay_window"`
	// StayWindow constrains the check-in date when enabled.
	StayWindow pricing.DateRange `json:"stay_window,omitempty"`
	// MinBookingAmount is the minimum pre-discount subtotal (zero = none).
	MinBookingAmount money.Money `json:"min_booking_amount,omitempty"`
	// Discount is the computation rule.
	Discount discount.Spec `json:"discount"`
	// StackGroup is the stacking group of the produced candidate.
	StackGroup string `json:"stack_group"`
	// Sponsor attributes funding.
	Sponsor discount.Sponsor `json:"sponsor"`
	// CampaignRef optionally associates the coupon with a campaign
	// (informational; the campaign does not need to be present in the quote
	// input).
	CampaignRef pricing.CampaignID `json:"campaign_ref,omitempty"`
	// GlobalUsage caps total redemptions.
	GlobalUsage UsageLimit `json:"global_usage"`
	// PerUserUsage caps redemptions per customer.
	PerUserUsage UsageLimit `json:"per_user_usage"`
	// Active is the lifecycle flag.
	Active bool `json:"active"`
}

// NewCoupon validates, normalizes the assignment order and constructs.
func NewCoupon(c Coupon) (Coupon, error) {
	c.Assignment = c.Assignment.Normalize()
	if err := c.Validate(); err != nil {
		return Coupon{}, err
	}
	return c, nil
}

// Validate enforces all coupon invariants.
func (c Coupon) Validate() error {
	if c.ID.IsZero() {
		return pricing.NewValidationError("id_required", "coupon id must not be empty")
	}
	if _, err := pricing.NewCouponID(string(c.ID)); err != nil {
		return err
	}
	if err := pricing.ValidateToken("coupon code", c.Code, 4, 64); err != nil {
		return err
	}
	if err := c.Assignment.Validate(); err != nil {
		return err
	}
	if err := c.Validity.Validate(); err != nil {
		return err
	}
	if c.HasStayWindow {
		if err := c.StayWindow.Validate(); err != nil {
			return err
		}
	}
	if !c.MinBookingAmount.IsZero() {
		if err := c.MinBookingAmount.EnsureNonNegative("coupon min booking amount"); err != nil {
			return err
		}
	}
	if err := c.Discount.Validate(); err != nil {
		return err
	}
	if err := pricing.ValidateToken("coupon stack group", c.StackGroup, 1, 64); err != nil {
		return err
	}
	if err := c.Sponsor.Validate(); err != nil {
		return err
	}
	if !c.CampaignRef.IsZero() {
		if _, err := pricing.NewCampaignID(string(c.CampaignRef)); err != nil {
			return err
		}
	}
	if err := c.GlobalUsage.Validate(); err != nil {
		return err
	}
	return c.PerUserUsage.Validate()
}
