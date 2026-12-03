package coupon

import (
	"testing"
	"time"

	"github.com/skryldev/pricing-engine"
	"github.com/skryldev/pricing-engine/discount"
	"github.com/skryldev/pricing-engine/money"
)

func date(y int, m time.Month, d int) pricing.CalendarDate {
	c, err := pricing.NewCalendarDate(y, m, d)
	if err != nil {
		panic(err)
	}
	return c
}

func rangeOf(from, to pricing.CalendarDate) pricing.DateRange {
	r, err := pricing.NewDateRange(from, to)
	if err != nil {
		panic(err)
	}
	return r
}

func mustToman(t *testing.T, amount int64) money.Money {
	t.Helper()
	m, err := money.NewToman(amount)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func baseCoupon(id string) Coupon {
	c := Coupon{
		ID:           pricing.CouponID(id),
		Code:         "NOWRUZ-2026",
		Assignment:   Assignment{Kind: AssignmentPublic},
		Validity:     rangeOf(date(2026, time.March, 1), date(2026, time.April, 10)),
		Discount:     discount.Spec{Kind: discount.SpecFixedAmount, Amount: mustTomanForTest(600_000)},
		StackGroup:   "coupon",
		Sponsor:      discount.Sponsor{Kind: discount.SponsorPlatform},
		GlobalUsage:  UsageLimit{Kind: LimitFinite, Max: 1000},
		PerUserUsage: UsageLimit{Kind: LimitFinite, Max: 2},
		Active:       true,
	}
	return c
}

func mustTomanForTest(amount int64) money.Money {
	m, err := money.NewToman(amount)
	if err != nil {
		panic(err)
	}
	return m
}

func TestCouponValidation(t *testing.T) {
	if err := baseCoupon("c1").Validate(); err != nil {
		t.Fatalf("valid coupon: %v", err)
	}
	// Code charset and length.
	badCode := baseCoupon("c2")
	badCode.Code = "AB"
	if err := badCode.Validate(); err == nil {
		t.Fatal("short code must fail")
	}
	badCode.Code = "HAS SPACE"
	if err := badCode.Validate(); err == nil {
		t.Fatal("code with space must fail")
	}
	badCode.Code = "BAD!CODE"
	if err := badCode.Validate(); err == nil {
		t.Fatal("code with punctuation must fail")
	}
	// Public coupon with user list.
	publicWithUsers := baseCoupon("c3")
	publicWithUsers.Assignment = Assignment{Kind: AssignmentPublic, Users: []pricing.UserID{"u1"}}
	if err := publicWithUsers.Validate(); err == nil {
		t.Fatal("public coupon with users must fail")
	}
	// User-list coupon without users.
	listWithoutUsers := baseCoupon("c4")
	listWithoutUsers.Assignment = Assignment{Kind: AssignmentUserList}
	if err := listWithoutUsers.Validate(); err == nil {
		t.Fatal("user-list coupon without users must fail")
	}
	// Duplicate users.
	dupUsers := baseCoupon("c5")
	dupUsers.Assignment = Assignment{Kind: AssignmentUserList, Users: []pricing.UserID{"u1", "u1"}}
	if err := dupUsers.Validate(); err == nil {
		t.Fatal("duplicate users must fail")
	}
	// Finite limits must be positive.
	zeroLimit := baseCoupon("c6")
	zeroLimit.GlobalUsage = UsageLimit{Kind: LimitFinite, Max: 0}
	if err := zeroLimit.Validate(); err == nil {
		t.Fatal("finite limit with zero max must fail")
	}
	// Stay window must be valid.
	badStay := baseCoupon("c7")
	badStay.HasStayWindow = true
	badStay.StayWindow = pricing.DateRange{From: date(2026, time.April, 2), To: date(2026, time.April, 1)}
	if err := badStay.Validate(); err == nil {
		t.Fatal("reversed stay window must fail")
	}
	// Usage snapshot consistency.
	if err := (UsageSnapshot{TotalUsed: 5, UsedByCustomer: 6}).Validate(); err == nil {
		t.Fatal("inconsistent usage snapshot must fail")
	}
	if err := (UsageSnapshot{TotalUsed: 6, UsedByCustomer: 6}).Validate(); err != nil {
		t.Fatalf("consistent snapshot: %v", err)
	}
}

func TestAssignmentAllows(t *testing.T) {
	pub := Assignment{Kind: AssignmentPublic}
	if !pub.Allows("anyone") {
		t.Fatal("public allows everyone")
	}
	list := Assignment{Kind: AssignmentUserList, Users: []pricing.UserID{"u2", "u1", "u3"}}.Normalize()
	if !list.Allows("u1") || !list.Allows("u3") || list.Allows("u9") {
		t.Fatal("list membership broken")
	}
}

func TestUsageLimitExceeds(t *testing.T) {
	unlimited := UsageLimit{Kind: LimitUnlimited}
	if unlimited.Exceeds(999_999) {
		t.Fatal("unlimited never exceeds")
	}
	finite := UsageLimit{Kind: LimitFinite, Max: 3}
	if finite.Exceeds(2) || !finite.Exceeds(3) || !finite.Exceeds(4) {
		t.Fatal("finite threshold broken")
	}
}

func TestCouponEligibility(t *testing.T) {
	ctx := EligibilityContext{
		CustomerID:  "customer-1",
		EvalDate:    date(2026, time.March, 20),
		CheckIn:     date(2026, time.March, 25),
		BookingBase: mustToman(t, 5_000_000),
		Usage:       UsageSnapshot{TotalUsed: 10, UsedByCustomer: 1},
	}
	c := baseCoupon("c1")
	if res := EvaluateEligibility(c, ctx); !res.Eligible {
		t.Fatalf("expected eligible: %+v", res.Reasons)
	}

	// Inactive.
	inactive := c
	inactive.Active = false
	res := EvaluateEligibility(inactive, ctx)
	if res.Eligible || res.Reasons[0] != ReasonCouponInactive {
		t.Fatalf("inactive: %+v", res)
	}

	// Validity is evaluation-date based, not check-in based.
	lateEval := ctx
	lateEval.EvalDate = date(2026, time.April, 11)
	res = EvaluateEligibility(c, lateEval)
	if res.Eligible || res.Reasons[0] != ReasonValidityMismatch {
		t.Fatalf("validity: %+v", res)
	}

	// Stay window checks the check-in date.
	windowed := c
	windowed.HasStayWindow = true
	windowed.StayWindow = rangeOf(date(2026, time.March, 20), date(2026, time.March, 31))
	if res := EvaluateEligibility(windowed, ctx); !res.Eligible {
		t.Fatalf("stay window hit: %+v", res)
	}
	badStayCtx := ctx
	badStayCtx.CheckIn = date(2026, time.April, 5)
	res = EvaluateEligibility(windowed, badStayCtx)
	if res.Eligible || res.Reasons[0] != ReasonStayWindowMismatch {
		t.Fatalf("stay window miss: %+v", res)
	}

	// Minimum booking.
	minBooking := c
	minBooking.MinBookingAmount = mustToman(t, 6_000_000)
	res = EvaluateEligibility(minBooking, ctx)
	if res.Eligible || res.Reasons[0] != ReasonMinBookingNotMet {
		t.Fatalf("min booking: %+v", res)
	}

	// Assignment.
	targeted := baseCoupon("c2")
	targeted.Assignment = Assignment{Kind: AssignmentUserList, Users: []pricing.UserID{"someone-else"}}.Normalize()
	res = EvaluateEligibility(targeted, ctx)
	if res.Eligible || res.Reasons[0] != ReasonNotAssigned {
		t.Fatalf("assignment: %+v", res)
	}
	assigned := targeted
	assigned.Assignment = Assignment{Kind: AssignmentUserList, Users: []pricing.UserID{"customer-1"}}.Normalize()
	if res := EvaluateEligibility(assigned, ctx); !res.Eligible {
		t.Fatalf("assigned customer: %+v", res)
	}

	// Usage limits from the snapshot.
	exhaustedGlobal := ctx
	exhaustedGlobal.Usage = UsageSnapshot{TotalUsed: 1000, UsedByCustomer: 0}
	res = EvaluateEligibility(c, exhaustedGlobal)
	if res.Eligible || res.Reasons[0] != ReasonGlobalUsageExceeded {
		t.Fatalf("global usage: %+v", res)
	}
	exhaustedUser := ctx
	exhaustedUser.Usage = UsageSnapshot{TotalUsed: 10, UsedByCustomer: 2}
	res = EvaluateEligibility(c, exhaustedUser)
	if res.Eligible || res.Reasons[0] != ReasonUserUsageExceeded {
		t.Fatalf("user usage: %+v", res)
	}

	// All failures collected in fixed order.
	all := c
	all.Active = false
	all.MinBookingAmount = mustToman(t, 9_000_000)
	all.Assignment = Assignment{Kind: AssignmentUserList, Users: []pricing.UserID{"x"}}.Normalize()
	all.GlobalUsage = UsageLimit{Kind: LimitFinite, Max: 1}
	all.PerUserUsage = UsageLimit{Kind: LimitFinite, Max: 1}
	snap := ctx
	snap.Usage = UsageSnapshot{TotalUsed: 5, UsedByCustomer: 3}
	res = EvaluateEligibility(all, snap)
	want := []discount.RejectionReason{
		ReasonCouponInactive, ReasonMinBookingNotMet, ReasonNotAssigned,
		ReasonGlobalUsageExceeded, ReasonUserUsageExceeded,
	}
	if len(res.Reasons) != len(want) {
		t.Fatalf("reasons = %v, want %v", res.Reasons, want)
	}
	for i := range want {
		if res.Reasons[i] != want[i] {
			t.Fatalf("reason %d = %s, want %s", i, res.Reasons[i], want[i])
		}
	}
}

func TestCouponDiscountCandidate(t *testing.T) {
	c := baseCoupon("c1")
	cand, err := c.DiscountCandidate()
	if err != nil {
		t.Fatal(err)
	}
	if cand.ID != "coupon:c1" || cand.Source != discount.SourceCoupon || cand.CouponID != "c1" {
		t.Fatalf("candidate refs: %+v", cand)
	}
	if cand.Spec.Amount.Amount() != 600_000 {
		t.Fatalf("candidate spec: %+v", cand.Spec)
	}
}

func TestValidateCouponsRejectsDuplicates(t *testing.T) {
	a := baseCoupon("dup")
	b := baseCoupon("dup")
	if err := ValidateCoupons([]Coupon{a, b}); err == nil {
		t.Fatal("duplicate ids must be rejected")
	}
}

func FuzzCouponCodeValidation(f *testing.F) {
	f.Add("NOWRUZ-2026")
	f.Add("")
	f.Add("abc")
	f.Add("WITH SPACE AND ! MARKS")
	f.Add("UPPER_lower-1234.dots:colons")
	f.Fuzz(func(t *testing.T, code string) {
		c := Coupon{
			ID:           "fuzz-coupon",
			Code:         code,
			Assignment:   Assignment{Kind: AssignmentPublic},
			Validity:     rangeOf(date(2026, time.March, 1), date(2026, time.April, 1)),
			Discount:     discount.Spec{Kind: discount.SpecFixedAmount, Amount: mustTomanForTest(1000)},
			StackGroup:   "coupon",
			Sponsor:      discount.Sponsor{Kind: discount.SponsorPlatform},
			GlobalUsage:  UsageLimit{Kind: LimitUnlimited},
			PerUserUsage: UsageLimit{Kind: LimitUnlimited},
			Active:       true,
		}
		err := c.Validate()
		validLen := len(code) >= 4 && len(code) <= 64
		charsOK := true
		for _, r := range code {
			switch {
			case r >= 'a' && r <= 'z':
			case r >= 'A' && r <= 'Z':
			case r >= '0' && r <= '9':
			case r == '_' || r == '-' || r == '.' || r == ':':
			default:
				charsOK = false
			}
		}
		if validLen && charsOK {
			if err != nil {
				t.Fatalf("valid code rejected: %q: %v", code, err)
			}
		} else if err == nil {
			t.Fatalf("invalid code accepted: %q", code)
		}
	})
}
