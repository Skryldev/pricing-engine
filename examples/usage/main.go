// Command usage walks through the complete usage guide (docs/USAGE.md) with
// one compile-verified, runnable program per documented step:
//
//	step 1: money and percentages
//	step 2: calendar dates and stays
//	step 3: events
//	step 4: tariff lifecycle (create, conflict-check, resolve)
//	step 5: campaign lifecycle (create, host-ownership validation)
//	step 6: coupon lifecycle (create, validate, eligibility)
//	step 7: platform policies
//	step 8: assemble the quote input and calculate
//	step 9: read the quote
//	step 10: error handling patterns
//
// Run it from the module root:
//
//	go run ./examples/usage
package main

import (
	"errors"
	"fmt"
	"time"

	"github.com/skryldev/pricing-engine"
	"github.com/skryldev/pricing-engine/campaign"
	"github.com/skryldev/pricing-engine/coupon"
	"github.com/skryldev/pricing-engine/discount"
	"github.com/skryldev/pricing-engine/event"
	"github.com/skryldev/pricing-engine/money"
	"github.com/skryldev/pricing-engine/policy"
	"github.com/skryldev/pricing-engine/quote"
	"github.com/skryldev/pricing-engine/tariff"
)

// --- helpers. In production these panics never fire: every input comes from
// --- validated configuration, never from raw user data.

func mustToman(amount int64) money.Money {
	m, err := money.NewToman(amount)
	if err != nil {
		panic(err)
	}
	return m
}

func mustDate(y int, m time.Month, d int) pricing.CalendarDate {
	c, err := pricing.NewCalendarDate(y, m, d)
	if err != nil {
		panic(err)
	}
	return c
}

func mustRange(from, to pricing.CalendarDate) pricing.DateRange {
	r, err := pricing.NewDateRange(from, to)
	if err != nil {
		panic(err)
	}
	return r
}

func errorCode(err error) string {
	code, _ := pricing.ErrorCode(err)
	return code
}

func main() {
	step1Money()
	step2Dates()
	step3Events()
	tariffs, weekendDays, events := step4TariffLifecycle()
	campaigns := step5CampaignLifecycle()
	coupons := step6CouponLifecycle()
	pricingPol, discountPol := step7Policies()
	input := step8Quote(tariffs, events, campaigns, coupons, pricingPol, discountPol)
	_ = weekendDays // already embedded in pricingPol.WeekendDays
	step9ReadQuote(input)
	step10Errors()
}

// step1Money mirrors guide section 3.1.
func step1Money() {
	fmt.Println("== step 1: money and percentages ==")

	price, err := money.NewToman(2_500_000)
	if err != nil {
		panic(err)
	}
	fee, err := money.NewToman(300_000)
	if err != nil {
		panic(err)
	}
	total, err := price.Add(fee) // currency-checked, overflow-checked
	if err != nil {
		panic(err)
	}
	fmt.Println("2,500,000 + 300,000 =", total) // 2,800,000 TOMAN

	fifteen, err := money.NewPercent(1500) // 15.00% = 1,500 basis points
	if err != nil {
		panic(err)
	}
	part, err := fifteen.ApplyTo(total, money.RoundingHalfUp) // exact 128-bit integer math
	if err != nil {
		panic(err)
	}
	fmt.Println("15% of", total, "=", part) // 420,000 TOMAN

	// Mixing currencies is always an error; nothing is ever converted.
	rial, err := money.NewMoney(280_000, "RIAL")
	if err != nil {
		panic(err)
	}
	_, err = total.Add(rial)
	fmt.Println("mixed-currency add rejected:", errorCode(err))

	// Overflow is detected, never wrapped around (1e15 x 10,000 exceeds int64).
	_, err = money.MustToman(money.MaxAmount).Times(10_000)
	fmt.Println("overflow rejected:", errorCode(err))
}

// step2Dates mirrors guide section 3.2.
func step2Dates() {
	fmt.Println("\n== step 2: calendar dates and stays ==")

	checkIn, err := pricing.NewCalendarDate(2026, time.June, 10)
	if err != nil {
		panic(err)
	}
	checkOut, err := pricing.NewCalendarDate(2026, time.June, 13)
	if err != nil {
		panic(err)
	}
	stay, err := pricing.NewStayPeriod(checkIn, checkOut)
	if err != nil {
		panic(err)
	}
	fmt.Printf("%s -> %s is %d nights\n", stay.CheckIn, stay.CheckOut, stay.Nights()) // 3

	nights, err := stay.NightDates()
	if err != nil {
		panic(err)
	}
	fmt.Println("nights:", nights) // [2026-06-10 2026-06-11 2026-06-12]

	// Civil-calendar arithmetic: DST transitions cannot corrupt night counts.
	next, err := checkIn.AddDays(1)
	if err != nil {
		panic(err)
	}
	fmt.Println("check-in + 1 calendar day =", next, "weekday:", next.Weekday())
}

// step3Events mirrors guide section 6.
func step3Events() {
	fmt.Println("\n== step 3: events ==")

	// A fixed-window event (exact Gregorian window, e.g. one year's Nowruz).
	nowruz, err := event.NewEvent("nowruz-1405", "Nowruz 1405", event.EventNowruz,
		mustRange(mustDate(2026, time.March, 20), mustDate(2026, time.March, 24)),
		event.Recurrence{Kind: event.RecurrenceNone}, true)
	if err != nil {
		panic(err)
	}

	// A yearly recurring window wrapping across New Year, bounded by Until.
	winterSale, err := event.NewEvent("winter-sale", "Winter Sale", event.EventCustom,
		mustRange(mustDate(2026, time.December, 20), mustDate(2027, time.January, 5)),
		event.Recurrence{Kind: event.RecurrenceYearlyGregorian,
			HasUntil: true, Until: mustDate(2030, time.January, 5)}, true)
	if err != nil {
		panic(err)
	}

	fmt.Println(nowruz.Name, "covers", nowruz.Period)
	fmt.Println(winterSale.Name, "covers 2026-12-31:", winterSale.AppliesOn(mustDate(2026, time.December, 31)))
	fmt.Println(winterSale.Name, "covers 2027-01-05:", winterSale.AppliesOn(mustDate(2027, time.January, 5)))
	fmt.Println(winterSale.Name, "covers 2027-02-01:", winterSale.AppliesOn(mustDate(2027, time.February, 1)))

	// The deterministic per-date coverage index used by the quote engine.
	horizon := mustRange(mustDate(2026, time.March, 21), mustDate(2026, time.March, 25))
	index, err := event.BuildCalendarIndex([]event.Event{nowruz, winterSale}, horizon)
	if err != nil {
		panic(err)
	}
	fmt.Println("events on 2026-03-22:", index.EventsOn(mustDate(2026, time.March, 22)))
	fmt.Println("active events in horizon:", index.ActiveEventIDs())
}

func nowruzEvent() event.Event {
	e, err := event.NewEvent("nowruz-1405", "Nowruz 1405", event.EventNowruz,
		mustRange(mustDate(2026, time.March, 20), mustDate(2026, time.March, 24)),
		event.Recurrence{Kind: event.RecurrenceNone}, true)
	if err != nil {
		panic(err)
	}
	return e
}

// step4TariffLifecycle mirrors guide section 5.
func step4TariffLifecycle() ([]tariff.Tariff, []time.Weekday, []event.Event) {
	fmt.Println("\n== step 4: tariff lifecycle ==")

	validity := mustRange(mustDate(2026, time.March, 1), mustDate(2026, time.April, 30))
	weekendDays := []time.Weekday{time.Thursday, time.Friday} // platform weekend definition

	baseTariff := tariff.Tariff{
		ID:    "prop-1-base",
		Name:  "Villa Base",
		Scope: tariff.Scope{Level: tariff.ScopeProperty, PropertyID: "prop-1", HostID: "host-1"},
		Condition: tariff.Condition{
			Kind: tariff.ConditionBase,
		},
		Validity:     validity,
		NightlyPrice: mustToman(2_000_000),
		Active:       true,
	}
	if err := baseTariff.Validate(); err != nil {
		panic(err)
	}

	weekendTariff := tariff.Tariff{
		ID:    "host-1-weekend",
		Name:  "Weekend Nights",
		Scope: tariff.Scope{Level: tariff.ScopeHost, HostID: "host-1"},
		Condition: tariff.Condition{
			Kind: tariff.ConditionWeekend, // weekend nights come from the pricing policy
		},
		Validity:     validity,
		NightlyPrice: mustToman(2_800_000),
		Active:       true,
	}

	// Create-path validation: candidate + active siblings must be conflict-free.
	conflicts, err := tariff.ValidateNewTariff(weekendTariff, []tariff.Tariff{baseTariff}, weekendDays, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println("weekend tariff conflicts:", len(conflicts)) // 0: different class resolves it

	// An equal-precedence twin with a DIFFERENT price is a real conflict:
	// identical prices would be harmless shadowing instead.
	dupTariff := weekendTariff
	dupTariff.ID = "host-1-weekend-b"
	dupTariff.NightlyPrice = mustToman(2_900_000)
	conflicts, err = tariff.ValidateNewTariff(dupTariff, []tariff.Tariff{weekendTariff}, weekendDays, nil)
	fmt.Println("equal-precedence conflict detected:", len(conflicts) == 1,
		"errors.Is(ErrConflictingTariffSet):", errors.Is(err, tariff.ErrConflictingTariffSet))
	if len(conflicts) > 0 {
		fmt.Println("   ", conflicts[0].Error())
	}

	// Event-driven tariff for the Nowruz window.
	nowruzTariff := tariff.Tariff{
		ID:    "prop-1-nowruz",
		Name:  "Nowruz Peak",
		Scope: tariff.Scope{Level: tariff.ScopeProperty, PropertyID: "prop-1", HostID: "host-1"},
		Condition: tariff.Condition{
			Kind:     tariff.ConditionEvent,
			EventIDs: []pricing.EventID{"nowruz-1405"},
		},
		Priority:     5,
		Validity:     validity,
		NightlyPrice: mustToman(3_500_000),
		Active:       true,
	}

	// Per-night resolution with full explanations (standalone use).
	events := []event.Event{nowruzEvent()}
	nights, err := tariff.ResolveStay(tariff.StayInput{
		PropertyID:  "prop-1",
		HostID:      "host-1",
		Stay:        mustStay(),
		Tariffs:     []tariff.Tariff{baseTariff, weekendTariff, nowruzTariff},
		Events:      events,
		WeekendDays: weekendDays,
	})
	if err != nil {
		panic(err)
	}
	for _, n := range nights {
		fmt.Printf("night %s -> %s (%s) price %s\n", n.Night, n.TariffID, n.TariffName, n.NightlyPrice)
	}
	first := nights[0].Explanation
	for _, t := range first.Considered {
		fmt.Printf("      trace %-16s %s\n", t.TariffID, t.Status)
	}

	return []tariff.Tariff{baseTariff, weekendTariff, nowruzTariff}, weekendDays, events
}

func mustStay() pricing.StayPeriod {
	stay, err := pricing.NewStayPeriod(mustDate(2026, time.March, 21), mustDate(2026, time.March, 26))
	if err != nil {
		panic(err)
	}
	return stay
}

// step5CampaignLifecycle mirrors guide sections 7 and recipe R7.
func step5CampaignLifecycle() []campaign.Campaign {
	fmt.Println("\n== step 5: campaign lifecycle ==")

	// Trusted ownership data (from repositories/authorization, never from the
	// frontend): host-1 owns prop-1 and prop-2.
	snap, err := campaign.NewOwnershipSnapshot("host-1", []pricing.PropertyID{"prop-1", "prop-2"})
	if err != nil {
		panic(err)
	}

	hostCampaign := campaign.Campaign{
		ID:         "host-spring",
		Name:       "Host Spring Bonus",
		Level:      campaign.LevelHost,
		HostID:     "host-1",
		Priority:   10,
		Validity:   mustRange(mustDate(2026, time.March, 1), mustDate(2026, time.April, 30)),
		Discount:   discount.Spec{Kind: discount.SpecFixedAmount, Amount: mustToman(400_000)},
		StackGroup: "host_promo",
		Sponsor:    discount.Sponsor{Kind: discount.SponsorHost, HostID: "host-1"},
		Active:     true,
	}
	if err := hostCampaign.Validate(); err != nil {
		panic(err)
	}

	// Domain ownership validation on the create path.
	if err := campaign.ValidateHostOwnership(hostCampaign, snap); err != nil {
		panic(err)
	}
	fmt.Println("host campaign ownership ok:", hostCampaign.ID)

	// A campaign claiming a property the host does not own is rejected.
	foreign := hostCampaign
	foreign.ID = "host-spring-fake"
	foreign.Level = campaign.LevelProperty
	foreign.PropertyID = "prop-9"
	err = campaign.ValidateHostOwnership(foreign, snap)
	fmt.Println("foreign property rejected:", errorCode(err)) // campaign_property_not_owned

	platformCampaign := campaign.Campaign{
		ID:               "nowruz15",
		Name:             "Nowruz 15%",
		Level:            campaign.LevelPlatform,
		Priority:         20,
		Validity:         mustRange(mustDate(2026, time.March, 15), mustDate(2026, time.April, 5)),
		EventCondition:   pricing.EventID("nowruz-1405"),
		MinBookingAmount: mustToman(5_000_000),
		Discount: discount.Spec{
			Kind:       discount.SpecPercentage,
			Percentage: money.MustPercent(1500),
			HasMaxCap:  true,
			MaxCap:     mustToman(1_500_000),
		},
		StackGroup: "platform_events",
		Sponsor:    discount.Sponsor{Kind: discount.SponsorPlatform},
		Active:     true,
	}
	if err := platformCampaign.Validate(); err != nil {
		panic(err)
	}

	// Eligibility is normally evaluated by the quote engine against the
	// subtotal; here is the standalone form.
	result := campaign.EvaluateEligibility(platformCampaign, campaign.EligibilityContext{
		PropertyID:  "prop-1",
		HostID:      "host-1",
		CheckIn:     mustDate(2026, time.March, 21),
		Nights:      5,
		TotalGuests: 6,
		BookingBase: mustToman(19_500_000),
		Events:      nil, // no coverage index supplied: event conditions are unmet
	})
	fmt.Println("eligible without event index:", result.Eligible, "-", result.Reasons)

	return []campaign.Campaign{platformCampaign, hostCampaign}
}

// step6CouponLifecycle mirrors guide section 8.
func step6CouponLifecycle() []coupon.Coupon {
	fmt.Println("\n== step 6: coupon lifecycle ==")

	welcome, err := coupon.NewCoupon(coupon.Coupon{
		ID:         "welcome10",
		Code:       "WELCOME-10", // strict token: 4-64 chars of [A-Za-z0-9_.:-]
		Assignment: coupon.Assignment{Kind: coupon.AssignmentPublic},
		Validity:   mustRange(mustDate(2026, time.March, 1), mustDate(2026, time.April, 10)),
		Discount: discount.Spec{
			Kind:       discount.SpecPercentage,
			Percentage: money.MustPercent(1000),
			HasMaxCap:  true,
			MaxCap:     mustToman(800_000),
		},
		StackGroup:   "coupon",
		Sponsor:      discount.Sponsor{Kind: discount.SponsorPlatform},
		GlobalUsage:  coupon.UsageLimit{Kind: coupon.LimitFinite, Max: 1000},
		PerUserUsage: coupon.UsageLimit{Kind: coupon.LimitFinite, Max: 5},
		Active:       true,
	})
	if err != nil {
		panic(err)
	}

	// A single-user coupon is a user-list assignment with one entry.
	private, err := coupon.NewCoupon(coupon.Coupon{
		ID:           "vip-50k",
		Code:         "VIP-50K",
		Assignment:   coupon.Assignment{Kind: coupon.AssignmentUserList, Users: []pricing.UserID{"customer-42"}},
		Validity:     mustRange(mustDate(2026, time.March, 1), mustDate(2026, time.April, 10)),
		Discount:     discount.Spec{Kind: discount.SpecFixedAmount, Amount: mustToman(50_000)},
		StackGroup:   "coupon",
		Sponsor:      discount.Sponsor{Kind: discount.SponsorPlatform},
		GlobalUsage:  coupon.UsageLimit{Kind: coupon.LimitUnlimited},
		PerUserUsage: coupon.UsageLimit{Kind: coupon.LimitFinite, Max: 1},
		Active:       true,
	})
	if err != nil {
		panic(err)
	}

	// Eligibility against a trusted usage snapshot. The quote engine runs
	// this itself; the standalone form is useful for "apply code" previews.
	eligible := coupon.EvaluateEligibility(welcome, coupon.EligibilityContext{
		CustomerID:  "customer-42",
		EvalDate:    mustDate(2026, time.March, 18), // property-local evaluation date
		CheckIn:     mustDate(2026, time.March, 21),
		BookingBase: mustToman(19_500_000),
		Usage:       coupon.UsageSnapshot{TotalUsed: 999, UsedByCustomer: 1},
	})
	exhausted := coupon.EvaluateEligibility(welcome, coupon.EligibilityContext{
		CustomerID:  "customer-42",
		EvalDate:    mustDate(2026, time.March, 18),
		CheckIn:     mustDate(2026, time.March, 21),
		BookingBase: mustToman(19_500_000),
		Usage:       coupon.UsageSnapshot{TotalUsed: 1000, UsedByCustomer: 1},
	})
	fmt.Println("welcome10 eligible at 999/1000:", eligible.Eligible)
	fmt.Println("welcome10 eligible at 1000/1000:", exhausted.Eligible, "-", exhausted.Reasons)
	_ = private // supplied to the quote in step 8

	return []coupon.Coupon{welcome, private}
}

// step7Policies mirrors guide section 4.
func step7Policies() (policy.PlatformPricingPolicy, discount.PlatformDiscountPolicy) {
	fmt.Println("\n== step 7: platform policies ==")

	pricingPol := policy.NewDefaultPricingPolicy() // weekend = Thu+Fri nights, max stay 365
	pricingPol.Version = "pricing-2026-03"
	pricingPol.MaxNightlyPrice = mustToman(4_000_000) // mandatory nightly cap
	pricingPol.QuoteTTL = 30 * time.Minute            // quote expiry metadata
	if err := pricingPol.Validate(); err != nil {
		panic(err)
	}

	discountPol := discount.NewDefaultPolicy() // conservative: one group, one winner
	discountPol.Version = "stacked-v1"
	discountPol.Groups = []discount.StackGroupRule{
		{Name: "platform_events", WinnerRule: discount.WinnerHighestPriority}, // processing order
		{Name: "host_promo", WinnerRule: discount.WinnerHighestPriority},
		{Name: "coupon", WinnerRule: discount.WinnerHighestPriority},
	}
	discountPol.AllowedPairs = []discount.StackGroupPair{ // explicit combination matrix
		{A: "platform_events", B: "host_promo"},
		{A: "platform_events", B: "coupon"},
		{A: "host_promo", B: "coupon"},
	}
	discountPol.HasAggregateLimit = true
	discountPol.AggregateLimit = money.MustPercent(4000) // total discount <= 40% of subtotal
	discountPol.MinPayable = mustToman(1_000_000)        // payable floor
	if err := discountPol.Validate(); err != nil {
		panic(err)
	}

	fmt.Println("pricing policy:", pricingPol.Version, "weekend:", pricingPol.SortedWeekendDays())
	fmt.Println("discount policy:", discountPol.Version, "groups:", discountPol.GroupOrder())

	return pricingPol, discountPol
}

// step8Quote mirrors guide section 9.
func step8Quote(tariffs []tariff.Tariff, events []event.Event,
	campaigns []campaign.Campaign, coupons []coupon.Coupon,
	pricingPol policy.PlatformPricingPolicy, discountPol discount.PlatformDiscountPolicy) quote.Input {

	tehran := time.FixedZone("Asia/Tehran", 12600) // production: time.LoadLocation

	// One usage snapshot per supplied coupon (required bijection).
	couponUsage := []coupon.UsageEntry{
		{CouponID: "welcome10", Snapshot: coupon.UsageSnapshot{TotalUsed: 120, UsedByCustomer: 1}},
		{CouponID: "vip-50k", Snapshot: coupon.UsageSnapshot{TotalUsed: 3, UsedByCustomer: 2}},
	}

	return quote.Input{
		QuoteID: "usage-demo-0001",
		Property: quote.PropertySnapshot{
			PropertyID:            "prop-1",
			HostID:                "host-1",
			BaseGuests:            4,
			MaxGuests:             6,
			ExtraGuestFeePerNight: mustToman(300_000),
			AdditionalFees: []quote.AdditionalFee{
				{Kind: "cleaning", Name: "Cleaning Fee", Amount: mustToman(500_000), Mode: quote.FeePerStay},
			},
		},
		Customer:  quote.CustomerSnapshot{UserID: "customer-42"},
		Stay:      mustStay(),
		Guests:    quote.GuestCounts{Adults: 4, Children: 2},
		Tariffs:   tariffs,
		Events:    events,
		Campaigns: campaigns,
		Coupons:   coupons,

		CouponUsage:      couponUsage,
		PricingPolicy:    pricingPol,
		DiscountPolicy:   discountPol,
		EvaluationTime:   time.Date(2026, time.March, 18, 10, 0, 0, 0, tehran),
		PropertyTimezone: tehran,
		Currency:         money.CurrencyToman,
	}
}

// step9ReadQuote mirrors guide section 10.
func step9ReadQuote(input quote.Input) {
	fmt.Println("\n== step 9: read the quote ==")

	q, err := quote.Calculate(input)
	if err != nil {
		panic(err)
	}

	fmt.Printf("quote %s: %d nights, currency %s\n", q.QuoteID, q.Nights, q.Currency)
	for _, n := range q.PerNight {
		fmt.Printf("  %s %-16s price %s events %v night-total %s\n",
			n.Night, n.TariffID, n.NightlyPrice, n.EventIDs, n.NightTotal)
	}
	for _, t := range q.PerNight[0].Resolution.Considered {
		fmt.Printf("  trace %-16s %s\n", t.TariffID, t.Status)
	}
	fmt.Printf("base %s + extra guests %s + %d fee(s) = subtotal %s\n",
		q.BasePrice, q.AdditionalGuestCharges, len(q.OtherFees), q.Subtotal)
	for _, a := range q.AppliedDiscounts {
		fmt.Printf("  applied %-24s nominal %s effective %s sponsor %s\n",
			a.Candidate.ID, a.Nominal, a.Effective, a.Candidate.Sponsor.Kind)
	}
	for _, r := range q.RejectedDiscounts {
		fmt.Printf("  rejected %-24s %s (%s)\n", r.Candidate.ID, r.Reason, r.Detail)
	}
	fmt.Printf("sponsorship platform %s / host %s; total discount %s; payable %s\n",
		q.Sponsorship.Platform, q.Sponsorship.Host, q.TotalDiscount, q.FinalPayable)
	fmt.Printf("policies %s/%s, evaluated %s, expires %s\n",
		q.PricingPolicyVersion, q.DiscountPolicyVersion,
		q.EvaluatedAt.Format(time.RFC3339), q.ExpiresAt.Format(time.RFC3339))
	for _, alloc := range q.NightlyDiscountAllocation {
		fmt.Printf("  allocation %s %s\n", alloc.Night, alloc.Amount)
	}

	// Repeated evaluation is deeply identical (determinism guarantee).
	q2, err := quote.Calculate(input)
	if err != nil || fmt.Sprint(q) != fmt.Sprint(q2) {
		panic("quote evaluation is not deterministic")
	}
	fmt.Println("repeat evaluation identical: true")
}

// step10Errors mirrors guide section 13.
func step10Errors() {
	fmt.Println("\n== step 10: error handling patterns ==")

	// Validation errors carry a kind and a stable code.
	_, err := money.NewToman(-5)
	fmt.Println("negative money:", errorCode(err),
		"kind:", pricing.IsKind(err, pricing.KindValidation))

	// A quote with a non-canonical currency context fails loudly.
	bad := quote.Input{Currency: "USD"}
	_, err = quote.Calculate(bad)
	fmt.Println("bad quote input:", errorCode(err))
}
