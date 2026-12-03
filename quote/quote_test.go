package quote

import (
	"math/rand"
	"reflect"
	"testing"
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

var tehran = time.FixedZone("Asia/Tehran", 12600) // UTC+03:30

func date(y int, m time.Month, d int) pricing.CalendarDate {
	c, err := pricing.NewCalendarDate(y, m, d)
	if err != nil {
		panic(err)
	}
	return c
}

func dateRange(from, to pricing.CalendarDate) pricing.DateRange {
	r, err := pricing.NewDateRange(from, to)
	if err != nil {
		panic(err)
	}
	return r
}

func mustTariffPrice(amount int64) money.Money {
	return mustTomanMust(amount)
}

// buildNowruzInput assembles the full reference scenario:
//
//   - stay 2026-03-21..2026-03-26 (5 nights: Sat..Wed, no IR weekend nights)
//   - Nowruz event covers 2026-03-20..24
//   - property base tariff 2,000,000; event tariff 3,500,000 (4 nights)
//   - 6 guests (2 extra) at 300,000/night; 500,000 cleaning per stay
//   - platform campaign 15% capped at 1,500,000 (event-linked)
//   - host campaign fixed 400,000
//   - public coupon 10% capped at 800,000
//
// Expected: base 16,000,000; extras 3,000,000; subtotal 19,500,000;
// discounts 1,500,000 + 400,000 + 800,000 = 2,700,000; payable 16,800,000.
func buildNowruzInput() Input {
	policyPricing := policy.NewDefaultPricingPolicy()
	policyPricing.MaxNightlyPrice = mustTomanMust(4_000_000)

	policyDiscount := discount.NewDefaultPolicy()
	policyDiscount.Version = "stacked-v1"
	policyDiscount.Groups = []discount.StackGroupRule{
		{Name: "platform_events", WinnerRule: discount.WinnerHighestPriority},
		{Name: "host_promo", WinnerRule: discount.WinnerHighestPriority},
		{Name: "coupon", WinnerRule: discount.WinnerHighestPriority},
	}
	policyDiscount.AllowedPairs = []discount.StackGroupPair{
		{A: "platform_events", B: "host_promo"},
		{A: "platform_events", B: "coupon"},
		{A: "host_promo", B: "coupon"},
	}
	policyDiscount.HasAggregateLimit = true
	policyDiscount.AggregateLimit = money.MustPercent(4000)
	policyDiscount.MinPayable = mustTomanMust(1_000_000)

	nowruz, err := event.NewEvent("nowruz", "Nowruz 1405", event.EventNowruz,
		dateRange(date(2026, time.March, 20), date(2026, time.March, 24)),
		event.Recurrence{Kind: event.RecurrenceNone}, true)
	_ = err

	validity := dateRange(date(2026, time.March, 1), date(2026, time.April, 30))

	tariffs := []tariff.Tariff{
		{
			ID: "prop-base", Name: "Villa Base",
			Scope:        tariff.Scope{Level: tariff.ScopeProperty, PropertyID: "prop-1", HostID: "host-1"},
			Condition:    tariff.Condition{Kind: tariff.ConditionBase},
			Validity:     validity,
			NightlyPrice: mustTariffPrice(2_000_000),
			Active:       true,
		},
		{
			ID: "prop-nowruz", Name: "Nowruz Peak",
			Scope:        tariff.Scope{Level: tariff.ScopeProperty, PropertyID: "prop-1", HostID: "host-1"},
			Condition:    tariff.Condition{Kind: tariff.ConditionEvent, EventIDs: []pricing.EventID{"nowruz"}},
			Priority:     5,
			Validity:     validity,
			NightlyPrice: mustTariffPrice(3_500_000),
			Active:       true,
		},
		{
			ID: "prop-weekend", Name: "Weekend Premium",
			Scope:        tariff.Scope{Level: tariff.ScopeProperty, PropertyID: "prop-1", HostID: "host-1"},
			Condition:    tariff.Condition{Kind: tariff.ConditionWeekend},
			Priority:     10,
			Validity:     validity,
			NightlyPrice: mustTariffPrice(2_800_000),
			Active:       true,
		},
		{
			ID: "host-wide", Name: "Host Wide",
			Scope:        tariff.Scope{Level: tariff.ScopeHost, HostID: "host-1"},
			Condition:    tariff.Condition{Kind: tariff.ConditionBase},
			Validity:     validity,
			NightlyPrice: mustTariffPrice(1_800_000),
			Active:       true,
		},
	}

	campaigns := []campaign.Campaign{
		{
			ID: "nowruz15", Name: "Nowruz 15%",
			Level:            campaign.LevelPlatform,
			Priority:         20,
			Validity:         dateRange(date(2026, time.March, 15), date(2026, time.April, 5)),
			EventCondition:   "nowruz",
			MinBookingAmount: mustTomanMust(5_000_000),
			Discount: discount.Spec{
				Kind: discount.SpecPercentage, Percentage: money.MustPercent(1500),
				HasMaxCap: true, MaxCap: mustTomanMust(1_500_000),
			},
			StackGroup: "platform_events",
			Sponsor:    discount.Sponsor{Kind: discount.SponsorPlatform},
			Active:     true,
		},
		{
			ID: "host-spring", Name: "Host Spring Bonus",
			Level:            campaign.LevelHost,
			HostID:           "host-1",
			Priority:         10,
			Validity:         dateRange(date(2026, time.March, 1), date(2026, time.April, 30)),
			MinBookingAmount: mustTomanMust(5_000_000),
			Discount:         discount.Spec{Kind: discount.SpecFixedAmount, Amount: mustTomanMust(400_000)},
			StackGroup:       "host_promo",
			Sponsor:          discount.Sponsor{Kind: discount.SponsorHost, HostID: "host-1"},
			Active:           true,
		},
	}

	couponDef := coupon.Coupon{
		ID:         "welcome10",
		Code:       "WELCOME-10",
		Assignment: coupon.Assignment{Kind: coupon.AssignmentPublic},
		Validity:   dateRange(date(2026, time.March, 1), date(2026, time.April, 10)),
		Discount: discount.Spec{
			Kind: discount.SpecPercentage, Percentage: money.MustPercent(1000),
			HasMaxCap: true, MaxCap: mustTomanMust(800_000),
		},
		StackGroup:   "coupon",
		Sponsor:      discount.Sponsor{Kind: discount.SponsorPlatform},
		GlobalUsage:  coupon.UsageLimit{Kind: coupon.LimitFinite, Max: 1000},
		PerUserUsage: coupon.UsageLimit{Kind: coupon.LimitFinite, Max: 5},
		Active:       true,
	}

	return Input{
		QuoteID: "q-2026-0001",
		Property: PropertySnapshot{
			PropertyID:            "prop-1",
			HostID:                "host-1",
			BaseGuests:            4,
			MaxGuests:             6,
			ExtraGuestFeePerNight: mustTomanMust(300_000),
			AdditionalFees: []AdditionalFee{
				{Kind: "cleaning", Name: "Cleaning Fee", Amount: mustTomanMust(500_000), Mode: FeePerStay},
			},
		},
		Customer: CustomerSnapshot{UserID: "customer-42"},
		Stay: pricing.StayPeriod{
			CheckIn:  date(2026, time.March, 21),
			CheckOut: date(2026, time.March, 26),
		},
		Guests:           GuestCounts{Adults: 4, Children: 2},
		Tariffs:          tariffs,
		Events:           []event.Event{nowruz},
		Campaigns:        campaigns,
		Coupons:          []coupon.Coupon{couponDef},
		CouponUsage:      []coupon.UsageEntry{{CouponID: "welcome10", Snapshot: coupon.UsageSnapshot{TotalUsed: 120, UsedByCustomer: 1}}},
		PricingPolicy:    policyPricing,
		DiscountPolicy:   policyDiscount,
		EvaluationTime:   time.Date(2026, time.March, 18, 10, 0, 0, 0, tehran),
		PropertyTimezone: tehran,
		Currency:         money.CurrencyToman,
	}
}

func TestQuoteReferenceScenario(t *testing.T) {
	q, err := Calculate(buildNowruzInput())
	if err != nil {
		t.Fatal(err)
	}
	if q.Nights != 5 || len(q.PerNight) != 5 {
		t.Fatalf("nights = %d", q.Nights)
	}
	if q.Currency != money.CurrencyToman {
		t.Fatalf("currency = %s", q.Currency)
	}
	// Nightly prices: 4 event nights at 3.5M, 1 base night at 2M.
	wantNightly := []int64{3_500_000, 3_500_000, 3_500_000, 3_500_000, 2_000_000}
	for i, n := range q.PerNight {
		if n.NightlyPrice.Amount() != wantNightly[i] {
			t.Errorf("night %d (%s): price %v, want %d", i, n.Night, n.NightlyPrice, wantNightly[i])
		}
		if n.NightTotal.Amount() != wantNightly[i]+600_000 { // +2 extra guests * 300k
			t.Errorf("night %d: total %v", i, n.NightTotal)
		}
		if n.TariffID != "prop-nowruz" && i < 4 {
			t.Errorf("night %d must use the event tariff, got %s", i, n.TariffID)
		}
		if i == 4 && n.TariffID != "prop-base" {
			t.Errorf("last night must use the base tariff, got %s", n.TariffID)
		}
		// The event nights must carry the event id; the last must not.
		if i < 4 && len(n.EventIDs) != 1 {
			t.Errorf("night %d events = %v", i, n.EventIDs)
		}
		if i == 4 && len(n.EventIDs) != 0 {
			t.Errorf("last night must have no events: %v", n.EventIDs)
		}
	}
	if q.BasePrice.Amount() != 16_000_000 {
		t.Fatalf("base price = %v", q.BasePrice)
	}
	if q.AdditionalGuestCharges.Amount() != 3_000_000 {
		t.Fatalf("extra charges = %v", q.AdditionalGuestCharges)
	}
	if len(q.OtherFees) != 1 || q.OtherFees[0].Total.Amount() != 500_000 {
		t.Fatalf("other fees = %+v", q.OtherFees)
	}
	if q.Subtotal.Amount() != 19_500_000 {
		t.Fatalf("subtotal = %v", q.Subtotal)
	}
	if len(q.EligibleDiscounts) != 3 {
		t.Fatalf("eligible = %+v", q.EligibleDiscounts)
	}
	if len(q.AppliedDiscounts) != 3 {
		t.Fatalf("applied = %+v", q.AppliedDiscounts)
	}
	if q.TotalDiscount.Amount() != 2_700_000 {
		t.Fatalf("total discount = %v", q.TotalDiscount)
	}
	if q.FinalPayable.Amount() != 16_800_000 {
		t.Fatalf("payable = %v", q.FinalPayable)
	}
	if q.Sponsorship.Platform.Amount() != 2_300_000 || q.Sponsorship.Host.Amount() != 400_000 {
		t.Fatalf("sponsorship = %+v", q.Sponsorship)
	}
	// Application order follows group order: platform_events, host_promo, coupon.
	wantOrder := []string{"campaign:nowruz15", "campaign:host-spring", "coupon:welcome10"}
	for i, a := range q.AppliedDiscounts {
		if a.Candidate.ID != wantOrder[i] {
			t.Errorf("application %d = %s, want %s", i, a.Candidate.ID, wantOrder[i])
		}
	}
	// Effective amounts.
	if q.AppliedDiscounts[0].Effective.Amount() != 1_500_000 {
		t.Errorf("platform discount = %v (capped)", q.AppliedDiscounts[0].Effective)
	}
	if q.AppliedDiscounts[1].Effective.Amount() != 400_000 {
		t.Errorf("host discount = %v", q.AppliedDiscounts[1].Effective)
	}
	if q.AppliedDiscounts[2].Effective.Amount() != 800_000 {
		t.Errorf("coupon discount = %v (capped)", q.AppliedDiscounts[2].Effective)
	}
	// Allocation sums exactly to the total discount.
	allocSum := int64(0)
	for _, a := range q.NightlyDiscountAllocation {
		allocSum += a.Amount.Amount()
	}
	if allocSum != q.TotalDiscount.Amount() {
		t.Fatalf("allocation sum %d != total %d", allocSum, q.TotalDiscount.Amount())
	}
	// Versions and metadata.
	if q.PricingPolicyVersion != "default-v1" || q.DiscountPolicyVersion != "stacked-v1" {
		t.Fatalf("versions: %s %s", q.PricingPolicyVersion, q.DiscountPolicyVersion)
	}
	if q.RelevantEventIDs[0] != "nowruz" {
		t.Fatalf("relevant events = %v", q.RelevantEventIDs)
	}
	if q.SelectedTariffIDs[0] != "prop-base" || q.SelectedTariffIDs[1] != "prop-nowruz" {
		t.Fatalf("selected tariffs = %v", q.SelectedTariffIDs)
	}
	if len(q.RejectedDiscounts) != 0 {
		t.Fatalf("rejections = %+v", q.RejectedDiscounts)
	}
	// Explanations: every candidate traced on every night.
	for _, n := range q.PerNight {
		if len(n.Resolution.Considered) != 4 {
			t.Fatalf("night %s trace = %+v", n.Night, n.Resolution.Considered)
		}
	}
}

func TestQuotePolicyCapClampsNightlyPrice(t *testing.T) {
	in := buildNowruzInput()
	in.PricingPolicy.MaxNightlyPrice = mustTomanMust(3_000_000)
	q, err := Calculate(in)
	if err != nil {
		t.Fatal(err)
	}
	// Event nights 3.5M -> clamped to 3M with a trace.
	for i := 0; i < 4; i++ {
		n := q.PerNight[i]
		if n.NightlyPrice.Amount() != 3_000_000 {
			t.Fatalf("night %d price = %v", i, n.NightlyPrice)
		}
		if len(n.PolicyAdjustments) != 1 || n.PolicyAdjustments[0].Kind != policy.AdjustmentCapApplied {
			t.Fatalf("night %d adjustments = %+v", i, n.PolicyAdjustments)
		}
	}
	if q.BasePrice.Amount() != 14_000_000 {
		t.Fatalf("base price = %v", q.BasePrice)
	}
}

func TestQuoteFloorRejection(t *testing.T) {
	in := buildNowruzInput()
	// Raise the floor to exactly payable-after-host: the coupon gets no headroom.
	in.DiscountPolicy.MinPayable = mustTomanMust(17_600_000)
	q, err := Calculate(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(q.AppliedDiscounts) != 2 {
		t.Fatalf("applied = %+v", q.AppliedDiscounts)
	}
	found := false
	for _, r := range q.RejectedDiscounts {
		if r.Candidate.ID == "coupon:welcome10" && r.Reason == discount.ReasonMinPayable {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected floor rejection: %+v", q.RejectedDiscounts)
	}
	if q.FinalPayable.Amount() != 17_600_000 {
		t.Fatalf("payable = %v", q.FinalPayable)
	}
}

func TestQuoteAmbiguityFailsLoudly(t *testing.T) {
	in := buildNowruzInput()
	in.Tariffs = append(in.Tariffs, tariff.Tariff{
		ID: "prop-base-clone", Name: "Clone",
		Scope:        tariff.Scope{Level: tariff.ScopeProperty, PropertyID: "prop-1", HostID: "host-1"},
		Condition:    tariff.Condition{Kind: tariff.ConditionBase},
		Validity:     dateRange(date(2026, time.March, 1), date(2026, time.April, 30)),
		NightlyPrice: mustTomanMust(2_100_000), // differs from prop-base
		Active:       true,
	})
	_, err := Calculate(in)
	if err == nil {
		t.Fatal("equal-precedence ambiguity must fail")
	}
	if !pricing.HasCode(err, "tariff_resolution_ambiguous") {
		t.Fatalf("wrong error: %v", err)
	}
}

func TestQuoteDeterminismUnderShuffle(t *testing.T) {
	in := buildNowruzInput()
	first, err := Calculate(in)
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(2026))
	for i := 0; i < 25; i++ {
		shuffled := buildNowruzInput()
		rng.Shuffle(len(shuffled.Tariffs), func(a, b int) { shuffled.Tariffs[a], shuffled.Tariffs[b] = shuffled.Tariffs[b], shuffled.Tariffs[a] })
		rng.Shuffle(len(shuffled.Campaigns), func(a, b int) {
			shuffled.Campaigns[a], shuffled.Campaigns[b] = shuffled.Campaigns[b], shuffled.Campaigns[a]
		})
		rng.Shuffle(len(shuffled.Coupons), func(a, b int) { shuffled.Coupons[a], shuffled.Coupons[b] = shuffled.Coupons[b], shuffled.Coupons[a] })
		rng.Shuffle(len(shuffled.Events), func(a, b int) { shuffled.Events[a], shuffled.Events[b] = shuffled.Events[b], shuffled.Events[a] })
		got, err := Calculate(shuffled)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(first, got) {
			t.Fatalf("quote depends on input order (iteration %d)", i)
		}
	}
}

func TestQuoteDoesNotMutateInput(t *testing.T) {
	in := buildNowruzInput()
	before := buildNowruzInput()
	_, err := Calculate(in)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, in) {
		t.Fatal("Calculate mutated the input snapshot")
	}
}

func TestQuoteCouponUsageRejections(t *testing.T) {
	// Global limit exhausted.
	in := buildNowruzInput()
	in.CouponUsage[0].Snapshot = coupon.UsageSnapshot{TotalUsed: 1000, UsedByCustomer: 0}
	q, err := Calculate(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(q.AppliedDiscounts) != 2 {
		t.Fatalf("applied = %+v", q.AppliedDiscounts)
	}
	if q.RejectedDiscounts[0].Reason != coupon.ReasonGlobalUsageExceeded {
		t.Fatalf("rejection = %+v", q.RejectedDiscounts[0])
	}
	if q.TotalDiscount.Amount() != 1_900_000 {
		t.Fatalf("total discount = %v", q.TotalDiscount)
	}

	// Per-user limit exhausted.
	in = buildNowruzInput()
	in.CouponUsage[0].Snapshot = coupon.UsageSnapshot{TotalUsed: 120, UsedByCustomer: 5}
	q, err = Calculate(in)
	if err != nil {
		t.Fatal(err)
	}
	if q.RejectedDiscounts[0].Reason != coupon.ReasonUserUsageExceeded {
		t.Fatalf("rejection = %+v", q.RejectedDiscounts[0])
	}

	// User-list coupon excluding the customer.
	in = buildNowruzInput()
	in.Coupons[0].Assignment = coupon.Assignment{Kind: coupon.AssignmentUserList, Users: []pricing.UserID{"someone-else"}}.Normalize()
	q, err = Calculate(in)
	if err != nil {
		t.Fatal(err)
	}
	if q.RejectedDiscounts[0].Reason != coupon.ReasonNotAssigned {
		t.Fatalf("rejection = %+v", q.RejectedDiscounts[0])
	}
}

func TestQuoteCampaignRejections(t *testing.T) {
	// Scope mismatch: host campaign owned by another host.
	in := buildNowruzInput()
	for i := range in.Campaigns {
		if in.Campaigns[i].ID == "host-spring" {
			in.Campaigns[i].HostID = "host-2"
		}
	}
	q, err := Calculate(in)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range q.RejectedDiscounts {
		if r.Candidate.ID == "campaign:host-spring" && r.Reason == campaign.ReasonScopeMismatch {
			found = true
		}
	}
	if !found {
		t.Fatalf("scope rejection missing: %+v", q.RejectedDiscounts)
	}

	// Event condition unmet: check-in before the event window.
	in = buildNowruzInput()
	in.Stay = pricing.StayPeriod{CheckIn: date(2026, time.March, 10), CheckOut: date(2026, time.March, 14)}
	// Validity of nowruz15 requires check-in >= Mar 15, so both validity and
	// event conditions fail and are collected together.
	q, err = Calculate(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range q.RejectedDiscounts {
		if r.Candidate.ID == "campaign:nowruz15" {
			if r.Detail != "CAMPAIGN_CHECKIN_OUTSIDE_VALIDITY,CAMPAIGN_EVENT_CONDITION_NOT_MET" {
				t.Fatalf("rejection detail = %q", r.Detail)
			}
		}
	}
}

func TestQuoteValidationErrors(t *testing.T) {
	// Non-canonical currency context.
	in := buildNowruzInput()
	in.Currency = money.Currency("USD")
	if _, err := Calculate(in); err == nil || !pricing.HasCode(err, "currency_not_canonical") {
		t.Fatalf("currency context: %v", err)
	}
	// Non-Toman tariff price.
	in = buildNowruzInput()
	usd, _ := money.NewMoney(2_000_000, "USD")
	in.Tariffs[0].NightlyPrice = usd
	if _, err := Calculate(in); err == nil || !pricing.HasCode(err, "money_not_toman") {
		t.Fatalf("tariff currency: %v", err)
	}
	// Missing timezone.
	in = buildNowruzInput()
	in.PropertyTimezone = nil
	if _, err := Calculate(in); err == nil || !pricing.HasCode(err, "timezone_required") {
		t.Fatalf("timezone: %v", err)
	}
	// Zero evaluation time.
	in = buildNowruzInput()
	in.EvaluationTime = time.Time{}
	if _, err := Calculate(in); err == nil || !pricing.HasCode(err, "evaluation_time_required") {
		t.Fatalf("evaluation time: %v", err)
	}
	// Guests exceed capacity.
	in = buildNowruzInput()
	in.Guests = GuestCounts{Adults: 6, Children: 2}
	if _, err := Calculate(in); err == nil || !pricing.HasCode(err, "guests_exceed_capacity") {
		t.Fatalf("capacity: %v", err)
	}
	// Missing usage snapshot.
	in = buildNowruzInput()
	in.CouponUsage = nil
	if _, err := Calculate(in); err == nil || !pricing.HasCode(err, "usage_entry_missing") {
		t.Fatalf("usage bijection: %v", err)
	}
	// Foreign usage entry.
	in = buildNowruzInput()
	in.CouponUsage = append(in.CouponUsage, coupon.UsageEntry{CouponID: "ghost", Snapshot: coupon.UsageSnapshot{}})
	if _, err := Calculate(in); err == nil || !pricing.HasCode(err, "usage_entry_foreign") {
		t.Fatalf("foreign usage entry: %v", err)
	}
	// Missing event reference.
	in = buildNowruzInput()
	in.Tariffs[1].Condition.EventIDs = []pricing.EventID{"ghost"}
	if _, err := Calculate(in); err == nil || !pricing.HasCode(err, "event_reference_missing") {
		t.Fatalf("event reference: %v", err)
	}
	// Duplicate tariff id.
	in = buildNowruzInput()
	in.Tariffs = append(in.Tariffs, in.Tariffs[0])
	if _, err := Calculate(in); err == nil || !pricing.HasCode(err, "duplicate_tariff_id") {
		t.Fatalf("duplicate tariff: %v", err)
	}
	// Stay too long.
	in = buildNowruzInput()
	in.Stay = pricing.StayPeriod{CheckIn: date(2026, time.March, 1), CheckOut: date(2027, time.March, 2)}
	if _, err := Calculate(in); err == nil || !pricing.HasCode(err, "stay_too_long") {
		t.Fatalf("long stay: %v", err)
	}
}

func TestQuoteEvaluationDateUsesPropertyTimezone(t *testing.T) {
	in := buildNowruzInput()
	// Coupon valid until Apr 9 (inclusive). Evaluation at 2026-04-09 21:00 UTC
	// is 2026-04-10 00:30 in Tehran: eligible in UTC, rejected in Tehran.
	utcEval := time.Date(2026, time.April, 9, 21, 0, 0, 0, time.UTC)
	narrowValidity := dateRange(date(2026, time.March, 1), date(2026, time.April, 9))

	utcIn := in
	utcIn.Coupons[0].Validity = narrowValidity
	utcIn.EvaluationTime = utcEval
	utcIn.PropertyTimezone = time.UTC
	q, err := Calculate(utcIn)
	if err != nil {
		t.Fatal(err)
	}
	if len(q.AppliedDiscounts) != 3 {
		t.Fatalf("UTC evaluation must find the coupon eligible: %+v", q.RejectedDiscounts)
	}

	tehIn := in
	tehIn.Coupons[0].Validity = narrowValidity
	tehIn.EvaluationTime = utcEval
	tehIn.PropertyTimezone = tehran
	q, err = Calculate(tehIn)
	if err != nil {
		t.Fatal(err)
	}
	if len(q.RejectedDiscounts) == 0 || q.RejectedDiscounts[0].Reason != coupon.ReasonValidityMismatch {
		t.Fatalf("Tehran evaluation must reject: %+v", q.RejectedDiscounts)
	}
}

func TestQuoteZeroDiscountsAndFreeStay(t *testing.T) {
	// A stay with zero-priced tariffs: subtotal zero, discounts produce no
	// applications and totals stay zero.
	in := buildNowruzInput()
	for i := range in.Tariffs {
		in.Tariffs[i].NightlyPrice = mustTomanMust(0)
	}
	in.Property.ExtraGuestFeePerNight = mustTomanMust(0)
	in.Property.AdditionalFees = nil
	in.DiscountPolicy.MinPayable = money.Money{} // no floor
	q, err := Calculate(in)
	if err != nil {
		t.Fatal(err)
	}
	if q.Subtotal.Amount() != 0 || q.FinalPayable.Amount() != 0 || q.TotalDiscount.Amount() != 0 {
		t.Fatalf("free stay totals: %v %v %v", q.Subtotal, q.FinalPayable, q.TotalDiscount)
	}
	if len(q.AppliedDiscounts) != 0 {
		t.Fatalf("zero base must not apply discounts: %+v", q.AppliedDiscounts)
	}
	// Zero-value discount candidates are reported as rejected.
	zeroRejected := false
	for _, r := range q.RejectedDiscounts {
		if r.Reason == discount.ReasonZeroValue || r.Reason == discount.ReasonMinPayable {
			zeroRejected = true
		}
	}
	if !zeroRejected {
		t.Fatalf("zero-value rejections missing: %+v", q.RejectedDiscounts)
	}
}

func TestQuoteWithoutDiscountSources(t *testing.T) {
	in := buildNowruzInput()
	in.Campaigns = nil
	in.Coupons = nil
	in.CouponUsage = nil
	q, err := Calculate(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(q.EligibleDiscounts) != 0 || len(q.AppliedDiscounts) != 0 || len(q.RejectedDiscounts) != 0 {
		t.Fatalf("no-source quote: %+v", q)
	}
	if q.FinalPayable.Amount() != q.Subtotal.Amount() {
		t.Fatalf("payable must equal subtotal without discounts: %v vs %v", q.FinalPayable, q.Subtotal)
	}
	if q.NightlyDiscountAllocation != nil {
		t.Fatal("no allocation without discounts")
	}
}

func TestQuoteInvariantsSeeded(t *testing.T) {
	rng := rand.New(rand.NewSource(20260321))
	for iter := 0; iter < 300; iter++ {
		in := randomQuoteInput(rng)
		q, err := Calculate(in)
		if err != nil {
			// Some random inputs legitimately fail (ambiguity, uncovered
			// nights); verify the failure is a typed domain error.
			if !pricing.IsKind(err, pricing.KindValidation) &&
				!pricing.IsKind(err, pricing.KindAmbiguous) &&
				!pricing.IsKind(err, pricing.KindArithmetic) &&
				!pricing.IsKind(err, pricing.KindPolicy) {
				t.Fatalf("unexpected error type: %v", err)
			}
			continue
		}
		subtotal := q.Subtotal.Amount()
		if q.FinalPayable.Amount() < 0 {
			t.Fatalf("negative payable: %v", q.FinalPayable)
		}
		if q.TotalDiscount.Amount() > subtotal {
			t.Fatalf("discount exceeds subtotal: %v > %v", q.TotalDiscount, subtotal)
		}
		// Rebuild totals from the breakdown.
		sumNightTotals := int64(0)
		for _, n := range q.PerNight {
			expect := n.NightlyPrice.Amount() + n.ExtraGuestFee.Amount()
			for _, f := range n.Fees {
				expect += f.Total.Amount()
			}
			if n.NightTotal.Amount() != expect {
				t.Fatalf("night total mismatch: %v vs %v", n.NightTotal.Amount(), expect)
			}
			sumNightTotals += n.NightTotal.Amount()
		}
		fees := int64(0)
		for _, f := range q.OtherFees {
			fees += f.Total.Amount()
		}
		if sumNightTotals+fees != subtotal {
			t.Fatalf("subtotal mismatch: %d+%d != %d", sumNightTotals, fees, subtotal)
		}
		if q.FinalPayable.Amount() != subtotal-q.TotalDiscount.Amount() {
			t.Fatalf("payable mismatch: %v vs %v", q.FinalPayable.Amount(), subtotal-q.TotalDiscount.Amount())
		}
		// Every applied candidate was eligible.
		eligible := map[string]bool{}
		for _, c := range q.EligibleDiscounts {
			eligible[c.ID] = true
		}
		for _, a := range q.AppliedDiscounts {
			if !eligible[a.Candidate.ID] {
				t.Fatalf("applied %s was not eligible", a.Candidate.ID)
			}
		}
		// Re-evaluate: identical output.
		q2, err2 := Calculate(in)
		if err2 != nil || !reflect.DeepEqual(q, q2) {
			t.Fatalf("quote is not deterministic (iter %d): %v", iter, err2)
		}
	}
}

func randomQuoteInput(rng *rand.Rand) Input {
	// Deterministic pseudo-random but bounded snapshot.
	basePrice := int64(500_000 + rng.Int63n(3_000_000))
	nights := 1 + rng.Intn(10)
	startDay := 1 + rng.Intn(15)
	stay := pricing.StayPeriod{
		CheckIn:  date(2026, time.March, startDay),
		CheckOut: date(2026, time.March, startDay+nights),
	}
	pricingPol := policy.NewDefaultPricingPolicy()
	if rng.Intn(2) == 0 {
		pricingPol.MaxNightlyPrice = mustTomanMust(basePrice * 2)
	}
	disc := discount.NewDefaultPolicy()
	disc.Version = "fuzz-v1"
	disc.Groups = []discount.StackGroupRule{
		{Name: "platform", AllowMultiple: rng.Intn(2) == 0, WinnerRule: discount.WinnerHighestPriority},
		{Name: "coupon", WinnerRule: discount.WinnerLargestDiscount},
	}
	if rng.Intn(2) == 0 {
		disc.AllowedPairs = []discount.StackGroupPair{{A: "platform", B: "coupon"}}
	}
	if rng.Intn(2) == 0 {
		disc.HasAggregateLimit = true
		disc.AggregateLimit = money.MustPercent(int64(1000 + rng.Intn(8000)))
	}
	if rng.Intn(3) == 0 {
		disc.MinPayable = mustTomanMust(1)
	}

	tariffs := []tariff.Tariff{{
		ID: "t-base", Name: "Base",
		Scope:        tariff.Scope{Level: tariff.ScopeProperty, PropertyID: "prop-fz", HostID: "host-fz"},
		Condition:    tariff.Condition{Kind: tariff.ConditionBase},
		Validity:     dateRange(date(2026, time.March, 1), date(2026, time.April, 30)),
		NightlyPrice: mustTomanMust(basePrice),
		Active:       true,
	}}
	if rng.Intn(2) == 0 {
		tariffs = append(tariffs, tariff.Tariff{
			ID: "t-weekend", Name: "Weekend",
			Scope:        tariff.Scope{Level: tariff.ScopeProperty, PropertyID: "prop-fz", HostID: "host-fz"},
			Condition:    tariff.Condition{Kind: tariff.ConditionWeekend},
			Priority:     pricing.Priority(rng.Intn(3)),
			Validity:     dateRange(date(2026, time.March, 1), date(2026, time.April, 30)),
			NightlyPrice: mustTomanMust(basePrice + int64(100_000+rng.Intn(500_000))),
			Active:       true,
		})
	}

	campaigns := []campaign.Campaign{{
		ID:         "c-platform",
		Name:       "Platform Promo",
		Level:      campaign.LevelPlatform,
		Priority:   pricing.Priority(rng.Intn(5)),
		Validity:   dateRange(date(2026, time.March, 1), date(2026, time.April, 30)),
		Discount:   randomSpec(rng),
		StackGroup: "platform",
		Sponsor:    discount.Sponsor{Kind: discount.SponsorPlatform},
		Active:     rng.Intn(4) > 0,
	}}
	if rng.Intn(2) == 0 {
		campaigns = append(campaigns, campaign.Campaign{
			ID:         "c-host",
			Name:       "Host Promo",
			Level:      campaign.LevelHost,
			HostID:     "host-fz",
			Priority:   pricing.Priority(rng.Intn(5)),
			Validity:   dateRange(date(2026, time.March, 1), date(2026, time.April, 30)),
			Discount:   randomSpec(rng),
			StackGroup: "coupon",
			Sponsor:    discount.Sponsor{Kind: discount.SponsorHost, HostID: "host-fz"},
			Active:     rng.Intn(4) > 0,
		})
	}

	couponDef := coupon.Coupon{
		ID:           "cp-fz",
		Code:         "FUZZ-CODE",
		Assignment:   coupon.Assignment{Kind: coupon.AssignmentPublic},
		Validity:     dateRange(date(2026, time.March, 1), date(2026, time.April, 30)),
		Discount:     randomSpec(rng),
		StackGroup:   "coupon",
		Sponsor:      discount.Sponsor{Kind: discount.SponsorPlatform},
		GlobalUsage:  coupon.UsageLimit{Kind: coupon.LimitFinite, Max: int64(1 + rng.Intn(5))},
		PerUserUsage: coupon.UsageLimit{Kind: coupon.LimitUnlimited},
		Active:       true,
	}

	return Input{
		Property: PropertySnapshot{
			PropertyID:            "prop-fz",
			HostID:                "host-fz",
			BaseGuests:            2,
			MaxGuests:             6,
			ExtraGuestFeePerNight: mustTomanMust(int64(rng.Intn(200_000))),
		},
		Customer:  CustomerSnapshot{UserID: "u-fz"},
		Stay:      stay,
		Guests:    GuestCounts{Adults: 1 + rng.Intn(3), Children: rng.Intn(3)},
		Tariffs:   tariffs,
		Events:    nil,
		Campaigns: campaigns,
		Coupons:   []coupon.Coupon{couponDef},
		CouponUsage: []coupon.UsageEntry{{
			CouponID: "cp-fz",
			Snapshot: coupon.UsageSnapshot{TotalUsed: int64(rng.Intn(6)), UsedByCustomer: int64(rng.Intn(3))},
		}},
		PricingPolicy:    pricingPol,
		DiscountPolicy:   disc,
		EvaluationTime:   time.Date(2026, time.March, 10, 12, 0, 0, 0, tehran),
		PropertyTimezone: tehran,
		Currency:         money.CurrencyToman,
	}
}

func mustTomanMust(amount int64) money.Money {
	m, err := money.NewToman(amount)
	if err != nil {
		panic(err)
	}
	return m
}

func randomSpec(rng *rand.Rand) discount.Spec {
	if rng.Intn(2) == 0 {
		s := discount.Spec{Kind: discount.SpecPercentage, Percentage: money.MustPercent(int64(100 + rng.Intn(5000)))}
		if rng.Intn(2) == 0 {
			s.HasMaxCap = true
			s.MaxCap = mustTomanMust(int64(100_000 + rng.Intn(1_000_000)))
		}
		return s
	}
	return discount.Spec{Kind: discount.SpecFixedAmount, Amount: mustTomanMust(int64(10_000 + rng.Intn(1_000_000)))}
}

func FuzzQuoteInvariants(f *testing.F) {
	f.Add(int64(1_000_000), int64(500_000), uint8(3), int64(2))
	f.Fuzz(func(t *testing.T, basePrice, extraFee int64, guests uint8, capAmount int64) {
		if basePrice < 0 || basePrice > 5_000_000 || extraFee < 0 || extraFee > 500_000 || guests < 1 || guests > 6 || capAmount < 0 || capAmount > 5_000_000 {
			return
		}
		in := buildNowruzInputForFuzz(basePrice, extraFee, int(guests), capAmount)
		q, err := Calculate(in)
		if err != nil {
			if pricing.IsKind(err, pricing.KindValidation) || pricing.IsKind(err, pricing.KindAmbiguous) {
				return
			}
			t.Fatalf("unexpected error: %v", err)
		}
		if q.FinalPayable.Amount() < 0 {
			t.Fatalf("negative payable %v", q.FinalPayable)
		}
		if q.TotalDiscount.Amount() > q.Subtotal.Amount() {
			t.Fatalf("discount exceeds subtotal")
		}
		if q.FinalPayable.Amount() != q.Subtotal.Amount()-q.TotalDiscount.Amount() {
			t.Fatalf("payable mismatch")
		}
	})
}

func buildNowruzInputForFuzz(basePrice, extraFee int64, guests int, capAmount int64) Input {
	in := buildNowruzInput()
	in.Tariffs[0].NightlyPrice = mustTomanMust(basePrice)
	in.Property.ExtraGuestFeePerNight = mustTomanMust(extraFee)
	in.Guests = GuestCounts{Adults: guests}
	in.DiscountPolicy.MinPayable = money.Money{}
	in.DiscountPolicy.HasAggregateLimit = false
	if capAmount > 0 {
		in.PricingPolicy.MaxNightlyPrice = mustTomanMust(capAmount)
	} else {
		in.PricingPolicy.MaxNightlyPrice = money.Money{}
	}
	return in
}
