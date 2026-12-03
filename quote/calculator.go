package quote

import (
	"time"

	"github.com/skryldev/pricing-engine"
	"github.com/skryldev/pricing-engine/campaign"
	"github.com/skryldev/pricing-engine/coupon"
	"github.com/skryldev/pricing-engine/discount"
	"github.com/skryldev/pricing-engine/event"
	"github.com/skryldev/pricing-engine/money"
	"github.com/skryldev/pricing-engine/tariff"
)

// Calculate produces the complete quote for the supplied snapshot.
//
// Pipeline (every stage deterministic, every stage explainable):
//
//  1. Deep input validation (snapshot integrity, canonical Toman, unique
//     identifiers, usage bijection, event references).
//  2. Build the event coverage index over the stay horizon.
//  3. Resolve the winning tariff for every night with full explanations.
//  4. Apply nightly platform bounds (floor/cap) with traces.
//  5. Add extra-guest charges and caller fees per night/stay.
//  6. Evaluate campaign and coupon eligibility against the pre-discount
//     subtotal and usage snapshots; build discount candidates.
//  7. Resolve stacking under the platform discount policy.
//  8. Assemble totals, sponsor attribution, per-night discount allocation
//     and expiration metadata.
//
// Calculate never mutates the input, never performs I/O, and always returns
// deterministically ordered output.
func Calculate(in Input) (Quote, error) {
	if err := in.Validate(); err != nil {
		return Quote{}, err
	}

	// Local evaluation date in the property timezone (explicit conversion).
	evalDate := pricing.DateFromTime(in.EvaluationTime.In(in.PropertyTimezone))

	nights, err := in.Stay.NightDates()
	if err != nil {
		return Quote{}, err
	}
	nightsCount := int(in.Stay.Nights())

	// Event coverage index for the stay horizon (active events only).
	horizon, err := in.Stay.NightRange()
	if err != nil {
		return Quote{}, err
	}
	index, err := event.BuildCalendarIndex(in.Events, horizon)
	if err != nil {
		return Quote{}, err
	}

	// Per-night tariff resolution with explanations.
	resolutions, err := tariff.ResolveStay(tariff.StayInput{
		PropertyID:  in.Property.PropertyID,
		HostID:      in.Property.HostID,
		Stay:        in.Stay,
		Tariffs:     in.Tariffs,
		Events:      in.Events,
		WeekendDays: in.PricingPolicy.WeekendDays,
	})
	if err != nil {
		return Quote{}, err
	}

	zero, err := money.Zero(money.CurrencyToman)
	if err != nil {
		return Quote{}, err
	}

	// Nightly breakdowns and aggregates.
	basePrice := zero
	extraCharges := zero
	nightTotals := make([]money.Money, 0, len(nights))
	perNight := make([]NightBreakdown, 0, len(nights))
	selectedIDs := make([]pricing.TariffID, 0, len(nights))

	for i, night := range nights {
		resolution := resolutions[i]

		// Platform nightly bounds with traces.
		nightlyPrice, adjustments, err := in.PricingPolicy.ApplyNightlyBounds(resolution.NightlyPrice)
		if err != nil {
			return Quote{}, err
		}

		// Extra guest charges.
		extraCount := in.Property.ExtraGuestCount(in.Guests.Total())
		extraFee, err := in.Property.ExtraGuestFeePerNight.Times(int64(extraCount))
		if err != nil {
			return Quote{}, err
		}

		// Per-night fees.
		feeLines, err := perNightFeeLines(in.Property.AdditionalFees)
		if err != nil {
			return Quote{}, err
		}
		nightFeesSum, err := sumFeeLines(feeLines, money.CurrencyToman)
		if err != nil {
			return Quote{}, err
		}

		// Night total.
		nightTotal, err := nightlyPrice.Add(extraFee)
		if err != nil {
			return Quote{}, err
		}
		nightTotal, err = nightTotal.Add(nightFeesSum)
		if err != nil {
			return Quote{}, err
		}

		basePrice, err = basePrice.Add(nightlyPrice)
		if err != nil {
			return Quote{}, err
		}
		extraCharges, err = extraCharges.Add(extraFee)
		if err != nil {
			return Quote{}, err
		}
		nightTotals = append(nightTotals, nightTotal)
		selectedIDs = append(selectedIDs, resolution.TariffID)

		perNight = append(perNight, NightBreakdown{
			Night:             night,
			TariffID:          resolution.TariffID,
			TariffName:        resolution.TariffName,
			ResolvedPrice:     resolution.NightlyPrice,
			PolicyAdjustments: adjustments,
			NightlyPrice:      nightlyPrice,
			ExtraGuestCount:   extraCount,
			ExtraGuestFee:     extraFee,
			Fees:              feeLines,
			NightTotal:        nightTotal,
			EventIDs:          index.EventsOn(night),
			Resolution:        resolution.Explanation,
		})
	}

	// Stay-level fees.
	feeLines, err := buildFeeLines(in.Property.AdditionalFees, nightsCount)
	if err != nil {
		return Quote{}, err
	}
	feesTotal, err := sumFeeLines(feeLines, money.CurrencyToman)
	if err != nil {
		return Quote{}, err
	}

	subtotal, err := basePrice.Add(extraCharges)
	if err != nil {
		return Quote{}, err
	}
	subtotal, err = subtotal.Add(feesTotal)
	if err != nil {
		return Quote{}, err
	}

	// Discount candidates: campaigns first, then coupons (both processed in
	// sorted-ID order; the resolver re-sorts anyway).
	eligible := make([]discount.Candidate, 0, len(in.Campaigns)+len(in.Coupons))
	rejected := make([]discount.Rejection, 0, len(in.Campaigns)+len(in.Coupons))

	campaigns := sortedCampaignsByID(in.Campaigns)
	for _, c := range campaigns {
		cand, err := c.DiscountCandidate()
		if err != nil {
			return Quote{}, err
		}
		ctx := campaign.EligibilityContext{
			PropertyID:  in.Property.PropertyID,
			HostID:      in.Property.HostID,
			CheckIn:     in.Stay.CheckIn,
			Nights:      nightsCount,
			TotalGuests: in.Guests.Total(),
			BookingBase: subtotal,
			Events:      index,
		}
		result := campaign.EvaluateEligibility(c, ctx)
		if result.Eligible {
			eligible = append(eligible, cand)
		} else {
			rejected = append(rejected, discount.Rejection{
				Candidate: cand,
				Reason:    result.Reasons[0],
				Detail:    joinReasons(result.Reasons),
			})
		}
	}

	usageByCoupon := make(map[pricing.CouponID]coupon.UsageSnapshot, len(in.CouponUsage))
	for _, u := range in.CouponUsage {
		usageByCoupon[u.CouponID] = u.Snapshot
	}
	coupons := sortedCouponsByID(in.Coupons)
	for _, c := range coupons {
		cand, err := c.DiscountCandidate()
		if err != nil {
			return Quote{}, err
		}
		ctx := coupon.EligibilityContext{
			CustomerID:  in.Customer.UserID,
			EvalDate:    evalDate,
			CheckIn:     in.Stay.CheckIn,
			BookingBase: subtotal,
			Usage:       usageByCoupon[c.ID],
		}
		result := coupon.EvaluateEligibility(c, ctx)
		if result.Eligible {
			eligible = append(eligible, cand)
		} else {
			rejected = append(rejected, discount.Rejection{
				Candidate: cand,
				Reason:    result.Reasons[0],
				Detail:    joinReasons(result.Reasons),
			})
		}
	}

	eligible = sortedCandidatesByID(eligible)
	resolutionResult, err := discount.ApplyDiscounts(subtotal, eligible, in.DiscountPolicy)
	if err != nil {
		return Quote{}, err
	}
	rejected = append(rejected, resolutionResult.Rejections...)
	rejected = sortedRejectionsByID(rejected)

	// Final invariants (defensive; the resolver guarantees them).
	finalPayable := resolutionResult.PayableAfterDiscount
	if finalPayable.Currency() != money.CurrencyToman {
		return Quote{}, pricing.NewArithmeticError("payable_currency",
			"payable amount must be TOMAN")
	}
	cmpTotal, err := resolutionResult.TotalDiscount.Compare(subtotal)
	if err != nil {
		return Quote{}, err
	}
	if cmpTotal > 0 {
		return Quote{}, pricing.NewArithmeticError("discount_exceeds_subtotal",
			"internal invariant violated: total discount %s exceeds subtotal %s",
			resolutionResult.TotalDiscount, subtotal)
	}

	// Informational per-night discount allocation.
	allocation, err := allocateNightDiscounts(resolutionResult.TotalDiscount, nights, nightTotals)
	if err != nil {
		return Quote{}, err
	}

	// Quote expiration metadata: zero time when the policy defines no TTL.
	var expiresAt time.Time
	if in.PricingPolicy.QuoteTTL > 0 {
		expiresAt = in.EvaluationTime.Add(in.PricingPolicy.QuoteTTL)
	}

	q := Quote{
		QuoteID:                   in.QuoteID,
		Currency:                  money.CurrencyToman,
		Stay:                      in.Stay,
		Nights:                    nightsCount,
		PerNight:                  perNight,
		SelectedTariffIDs:         uniqueSortedTariffIDs(selectedIDs),
		RelevantEventIDs:          index.ActiveEventIDs(),
		BasePrice:                 basePrice,
		AdditionalGuestCharges:    extraCharges,
		OtherFees:                 feeLines,
		EligibleDiscounts:         eligible,
		AppliedDiscounts:          resolutionResult.Applications,
		RejectedDiscounts:         rejected,
		Sponsorship:               resolutionResult.SponsorTotals,
		Subtotal:                  subtotal,
		TotalDiscount:             resolutionResult.TotalDiscount,
		FinalPayable:              finalPayable,
		PricingPolicyVersion:      in.PricingPolicy.Version,
		DiscountPolicyVersion:     in.DiscountPolicy.Version,
		EvaluatedAt:               in.EvaluationTime,
		ExpiresAt:                 expiresAt,
		NightlyDiscountAllocation: allocation,
	}
	return q, nil
}

// sortedCampaignsByID returns a sorted copy of the campaigns.
func sortedCampaignsByID(c []campaign.Campaign) []campaign.Campaign {
	out := make([]campaign.Campaign, len(c))
	copy(out, c)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j-1].ID > out[j].ID; j-- {
			out[j-1], out[j] = out[j], out[j-1]
		}
	}
	return out
}

// sortedCouponsByID returns a sorted copy of the coupons.
func sortedCouponsByID(c []coupon.Coupon) []coupon.Coupon {
	out := make([]coupon.Coupon, len(c))
	copy(out, c)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j-1].ID > out[j].ID; j-- {
			out[j-1], out[j] = out[j], out[j-1]
		}
	}
	return out
}
