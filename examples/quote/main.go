// Command quote-example demonstrates an end-to-end quotation with the
// pricing engine: event-driven nightly pricing, extra guest charges, fees,
// campaign/coupon stacking under a platform policy, and a fully explainable
// breakdown.
//
// Run it from the module root:
//
//	go run ./examples/quote
package main

import (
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

func mustToman(amount int64) money.Money {
	m, err := money.NewToman(amount)
	if err != nil {
		panic(err)
	}
	return m
}

func mustRange(from, to pricing.CalendarDate) pricing.DateRange {
	r, err := pricing.NewDateRange(from, to)
	if err != nil {
		panic(err)
	}
	return r
}

func date(y int, m time.Month, d int) pricing.CalendarDate {
	c, err := pricing.NewCalendarDate(y, m, d)
	if err != nil {
		panic(err)
	}
	return c
}

func main() {
	tehran := time.FixedZone("Asia/Tehran", 12600)

	// Platform policies (snapshots; typically loaded from configuration).
	pricingPol := policy.NewDefaultPricingPolicy()
	pricingPol.MaxNightlyPrice = mustToman(4_000_000)

	discountPol := discount.NewDefaultPolicy()
	discountPol.Version = "stacked-v1"
	discountPol.Groups = []discount.StackGroupRule{
		{Name: "platform_events", WinnerRule: discount.WinnerHighestPriority},
		{Name: "host_promo", WinnerRule: discount.WinnerHighestPriority},
		{Name: "coupon", WinnerRule: discount.WinnerHighestPriority},
	}
	discountPol.AllowedPairs = []discount.StackGroupPair{
		{A: "platform_events", B: "host_promo"},
		{A: "platform_events", B: "coupon"},
		{A: "host_promo", B: "coupon"},
	}
	discountPol.HasAggregateLimit = true
	discountPol.AggregateLimit = money.MustPercent(4000)
	discountPol.MinPayable = mustToman(1_000_000)

	// Domain snapshots (typically loaded from repositories under
	// authorization, then passed to the engine as trusted data).
	nowruz, err := event.NewEvent("nowruz", "Nowruz 1405", event.EventNowruz,
		mustRange(date(2026, time.March, 20), date(2026, time.March, 24)),
		event.Recurrence{Kind: event.RecurrenceNone}, true)
	if err != nil {
		panic(err)
	}

	validity := mustRange(date(2026, time.March, 1), date(2026, time.April, 30))

	input := quote.Input{
		QuoteID: "example-0001",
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
		Customer: quote.CustomerSnapshot{UserID: "customer-42"},
		Stay: pricing.StayPeriod{
			CheckIn:  date(2026, time.March, 21),
			CheckOut: date(2026, time.March, 26),
		},
		Guests: quote.GuestCounts{Adults: 4, Children: 2},
		Tariffs: []tariff.Tariff{
			{
				ID: "prop-base", Name: "Villa Base",
				Scope:        tariff.Scope{Level: tariff.ScopeProperty, PropertyID: "prop-1", HostID: "host-1"},
				Condition:    tariff.Condition{Kind: tariff.ConditionBase},
				Validity:     validity,
				NightlyPrice: mustToman(2_000_000),
				Active:       true,
			},
			{
				ID: "prop-nowruz", Name: "Nowruz Peak",
				Scope:        tariff.Scope{Level: tariff.ScopeProperty, PropertyID: "prop-1", HostID: "host-1"},
				Condition:    tariff.Condition{Kind: tariff.ConditionEvent, EventIDs: []pricing.EventID{"nowruz"}},
				Priority:     5,
				Validity:     validity,
				NightlyPrice: mustToman(3_500_000),
				Active:       true,
			},
			{
				ID: "host-wide", Name: "Host Wide Discount Base",
				Scope:        tariff.Scope{Level: tariff.ScopeHost, HostID: "host-1"},
				Condition:    tariff.Condition{Kind: tariff.ConditionBase},
				Validity:     validity,
				NightlyPrice: mustToman(1_800_000),
				Active:       true,
			},
		},
		Events: []event.Event{nowruz},
		Campaigns: []campaign.Campaign{
			{
				ID:               "nowruz15",
				Name:             "Nowruz 15%",
				Level:            campaign.LevelPlatform,
				Priority:         20,
				Validity:         mustRange(date(2026, time.March, 15), date(2026, time.April, 5)),
				EventCondition:   "nowruz",
				MinBookingAmount: mustToman(5_000_000),
				Discount: discount.Spec{
					Kind: discount.SpecPercentage, Percentage: money.MustPercent(1500),
					HasMaxCap: true, MaxCap: mustToman(1_500_000),
				},
				StackGroup: "platform_events",
				Sponsor:    discount.Sponsor{Kind: discount.SponsorPlatform},
				Active:     true,
			},
			{
				ID:               "host-spring",
				Name:             "Host Spring Bonus",
				Level:            campaign.LevelHost,
				HostID:           "host-1",
				Priority:         10,
				Validity:         validity,
				MinBookingAmount: mustToman(5_000_000),
				Discount:         discount.Spec{Kind: discount.SpecFixedAmount, Amount: mustToman(400_000)},
				StackGroup:       "host_promo",
				Sponsor:          discount.Sponsor{Kind: discount.SponsorHost, HostID: "host-1"},
				Active:           true,
			},
		},
		Coupons: []coupon.Coupon{
			{
				ID:         "welcome10",
				Code:       "WELCOME-10",
				Assignment: coupon.Assignment{Kind: coupon.AssignmentPublic},
				Validity:   mustRange(date(2026, time.March, 1), date(2026, time.April, 10)),
				Discount: discount.Spec{
					Kind: discount.SpecPercentage, Percentage: money.MustPercent(1000),
					HasMaxCap: true, MaxCap: mustToman(800_000),
				},
				StackGroup:   "coupon",
				Sponsor:      discount.Sponsor{Kind: discount.SponsorPlatform},
				GlobalUsage:  coupon.UsageLimit{Kind: coupon.LimitFinite, Max: 1000},
				PerUserUsage: coupon.UsageLimit{Kind: coupon.LimitFinite, Max: 5},
				Active:       true,
			},
		},
		CouponUsage: []coupon.UsageEntry{
			{CouponID: "welcome10", Snapshot: coupon.UsageSnapshot{TotalUsed: 120, UsedByCustomer: 1}},
		},
		PricingPolicy:    pricingPol,
		DiscountPolicy:   discountPol,
		EvaluationTime:   time.Date(2026, time.March, 18, 10, 0, 0, 0, tehran),
		PropertyTimezone: tehran,
		Currency:         money.CurrencyToman,
	}

	q, err := quote.Calculate(input)
	if err != nil {
		panic(err)
	}

	fmt.Println("== Quote", q.QuoteID, "==")
	fmt.Printf("Stay: %s (%d nights), currency %s\n", q.Stay, q.Nights, q.Currency)
	fmt.Println("\n-- Per night --")
	for _, n := range q.PerNight {
		events := ""
		if len(n.EventIDs) > 0 {
			events = fmt.Sprintf(" (events: %v)", n.EventIDs)
		}
		fmt.Printf("  %s  %-12s %-18s price %s%s  extra guests %d = %s  total %s\n",
			n.Night, n.TariffID, "\""+n.TariffName+"\"", n.NightlyPrice, events,
			n.ExtraGuestCount, n.ExtraGuestFee, n.NightTotal)
		for _, e := range n.Resolution.Considered {
			fmt.Printf("        trace: %-26s %s\n", e.TariffID, e.Status)
		}
	}
	fmt.Println("\n-- Totals --")
	fmt.Printf("  Base price:              %s\n", q.BasePrice)
	fmt.Printf("  Additional guest charge: %s\n", q.AdditionalGuestCharges)
	for _, f := range q.OtherFees {
		fmt.Printf("  Fee %-10s:          %s\n", f.Kind, f.Total)
	}
	fmt.Printf("  Subtotal:                %s\n", q.Subtotal)
	fmt.Println("\n-- Discounts --")
	for _, a := range q.AppliedDiscounts {
		fmt.Printf("  applied  %-22s nominal %s effective %s (sponsor %s)\n",
			a.Candidate.ID, a.Nominal, a.Effective, a.Candidate.Sponsor.Kind)
	}
	for _, r := range q.RejectedDiscounts {
		fmt.Printf("  rejected %-22s reason %s (%s)\n", r.Candidate.ID, r.Reason, r.Detail)
	}
	fmt.Printf("  Sponsorship: platform %s, host %s\n", q.Sponsorship.Platform, q.Sponsorship.Host)
	fmt.Printf("  Total discount:          %s\n", q.TotalDiscount)
	fmt.Printf("  Final payable:           %s\n", q.FinalPayable)
	fmt.Printf("  Policies: pricing %s, discount %s\n", q.PricingPolicyVersion, q.DiscountPolicyVersion)
	fmt.Printf("  Evaluated at: %s\n", q.EvaluatedAt.Format(time.RFC3339))
	if !q.ExpiresAt.IsZero() {
		fmt.Printf("  Expires at:   %s\n", q.ExpiresAt.Format(time.RFC3339))
	}
}
