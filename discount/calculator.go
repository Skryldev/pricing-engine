package discount

import (
	"sort"

	"github.com/skryldev/pricing-engine"
	"github.com/skryldev/pricing-engine/money"
)

// ApplyDiscounts resolves all candidates against the discountable base under
// the platform policy.
//
// Deterministic algorithm (no step depends on input order):
//
//  1. Candidates are bucketed by stack group; groups are processed in the
//     policy's declared order. Candidates in undeclared groups are rejected
//     with ReasonUnknownStackGroup (never guessed into a group).
//  2. Within a group, the winner rule selects one winner (or, when the group
//     allows multiple, all candidates ordered by priority desc then ID asc).
//     Losers are rejected with ReasonOutranked.
//  3. Groups apply only if every already-applied group is an explicitly
//     allowed combination partner; otherwise the whole group is rejected with
//     ReasonCombinationForbidden.
//  4. Each application consumes the budget in order:
//     - nominal amounts of zero are rejected with ReasonZeroValue;
//     - the aggregate limit (if enabled) rejects applications that would
//     exceed it, with ReasonAggregateLimit (no silent partial application);
//     - the minimum payable floor (if set) caps the effective amount to the
//     remaining headroom; when no headroom remains the candidate is rejected
//     with ReasonMinPayable.
//  5. Sponsor attribution follows the policy mode.
//
// The result states the applications in application order, all rejections
// sorted by candidate ID, exact totals, and the payable amount. The payable
// amount is guaranteed to be >= the policy floor and >= 0.
func ApplyDiscounts(base money.Money, candidates []Candidate, policy PlatformDiscountPolicy) (Result, error) {
	if err := policy.Validate(); err != nil {
		return Result{}, err
	}
	if err := base.EnsureNonNegative("discountable base"); err != nil {
		return Result{}, err
	}
	if base.Currency() == "" {
		return Result{}, pricing.NewValidationError("base_currency_missing",
			"the discountable base must carry a currency")
	}
	if policy.MinPayable.IsPositive() {
		if !policy.MinPayable.SameCurrency(base) {
			return Result{}, pricing.NewArithmeticError("floor_currency_mismatch",
				"min payable currency %s does not match base currency %s", policy.MinPayable.Currency(), base.Currency())
		}
		cmp, err := base.Compare(policy.MinPayable)
		if err != nil {
			return Result{}, err
		}
		if cmp < 0 {
			return Result{}, pricing.NewPolicyErrorf("payable_floor_exceeds_base",
				"the discountable base (%s) is below the policy minimum payable (%s)", base, policy.MinPayable)
		}
	}

	// Validate candidates; duplicates are ambiguous data.
	seen := make(map[string]struct{}, len(candidates))
	sorted := make([]Candidate, 0, len(candidates))
	for _, c := range candidates {
		if err := c.Validate(); err != nil {
			return Result{}, err
		}
		if _, dup := seen[c.ID]; dup {
			return Result{}, pricing.NewValidationError("duplicate_candidate_id",
				"discount candidates contain duplicate id %q", c.ID)
		}
		seen[c.ID] = struct{}{}
		sorted = append(sorted, c)
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })

	nominals, err := nominalByCandidate(sorted, base, policy.Rounding)
	if err != nil {
		return Result{}, err
	}

	buckets, unknown := groupCandidates(sorted, policy)

	rejections := make([]Rejection, 0, len(sorted))
	for _, u := range unknown {
		rejections = append(rejections, Rejection{
			Candidate: u,
			Reason:    ReasonUnknownStackGroup,
			Detail:    "stack group " + u.StackGroup + " is not declared by the platform policy",
		})
	}

	zero, err := money.Zero(base.Currency())
	if err != nil {
		return Result{}, err
	}
	applications := make([]Application, 0, len(sorted))
	appliedTotal := zero
	appliedGroups := make([]string, 0, len(policy.Groups))
	aggregateMax, hasLimit, err := policy.aggregateMaxAmount(base)
	if err != nil {
		return Result{}, err
	}

	for _, group := range buckets {
		rule, _ := policy.GroupRule(group[0].StackGroup)
		winners, losers := selectWinners(rule, group, nominals)
		for _, l := range losers {
			rejections = append(rejections, Rejection{
				Candidate: l,
				Reason:    ReasonOutranked,
				Detail:    "lost the winner selection of group " + rule.Name,
			})
		}
		if len(winners) == 0 {
			continue
		}
		// Combination gate against already-applied groups.
		var conflicting []string
		for _, applied := range appliedGroups {
			if !policy.PairAllowed(rule.Name, applied) {
				conflicting = append(conflicting, applied)
			}
		}
		if len(conflicting) > 0 {
			sort.Strings(conflicting)
			for _, w := range winners {
				rejections = append(rejections, Rejection{
					Candidate: w,
					Reason:    ReasonCombinationForbidden,
					Detail:    "group " + rule.Name + " may not combine with applied group(s) " + joinStrings(conflicting, ","),
				})
			}
			continue
		}
		// Apply winners in their deterministic order.
		groupApplied := false
		for _, w := range winners {
			nominal := nominals[w.ID]
			if nominal.IsZero() {
				rejections = append(rejections, Rejection{
					Candidate: w,
					Reason:    ReasonZeroValue,
					Detail:    "the discount computes to zero on this base",
				})
				continue
			}
			if hasLimit {
				projected, err := appliedTotal.Add(nominal)
				if err != nil {
					return Result{}, err
				}
				cmp, err := projected.Compare(aggregateMax)
				if err != nil {
					return Result{}, err
				}
				if cmp > 0 {
					rejections = append(rejections, Rejection{
						Candidate: w,
						Reason:    ReasonAggregateLimit,
						Detail:    "aggregate limit " + policy.AggregateLimit.String() + " reached: applied " + appliedTotal.String() + ", nominal " + nominal.String() + ", max " + aggregateMax.String(),
					})
					continue
				}
			}
			remaining, err := base.Sub(appliedTotal)
			if err != nil {
				return Result{}, err
			}
			headroom, err := subFloor(remaining, policy.MinPayable)
			if err != nil {
				return Result{}, err
			}
			if headroom.IsNegative() {
				headroom = zero
			}
			effective, err := nominal.Min(headroom)
			if err != nil {
				return Result{}, err
			}
			if effective.IsZero() {
				rejections = append(rejections, Rejection{
					Candidate: w,
					Reason:    ReasonMinPayable,
					Detail:    "no headroom above the minimum payable floor (" + policy.MinPayable.String() + ")",
				})
				continue
			}
			appliedTotal, err = appliedTotal.Add(effective)
			if err != nil {
				return Result{}, err
			}
			applications = append(applications, Application{
				Candidate: w,
				Base:      base,
				Nominal:   nominal,
				Effective: effective,
			})
			groupApplied = true
		}
		if groupApplied {
			appliedGroups = append(appliedGroups, rule.Name)
		}
	}

	sort.Slice(rejections, func(i, j int) bool { return rejections[i].Candidate.ID < rejections[j].Candidate.ID })

	payable, err := base.Sub(appliedTotal)
	if err != nil {
		return Result{}, err
	}
	if err := payable.EnsureNonNegative("payable after discounts"); err != nil {
		return Result{}, pricing.NewArithmeticError("payable_invariant_violation",
			"internal invariant violated: %v", err)
	}
	if policy.MinPayable.IsPositive() {
		cmp, err := payable.Compare(policy.MinPayable)
		if err != nil {
			return Result{}, err
		}
		if cmp < 0 {
			return Result{}, pricing.NewArithmeticError("payable_floor_violation",
				"internal invariant violated: payable %s below floor %s", payable, policy.MinPayable)
		}
	}

	sponsorTotals, err := computeSponsorTotals(applications, policy.Sponsorship)
	if err != nil {
		return Result{}, err
	}

	return Result{
		Applications:         applications,
		Rejections:           rejections,
		TotalDiscount:        appliedTotal,
		SponsorTotals:        sponsorTotals,
		PayableAfterDiscount: payable,
	}, nil
}

// computeSponsorTotals splits applied discounts per funding party.
func computeSponsorTotals(applications []Application, mode SponsorshipMode) (SponsorSummary, error) {
	// Currency for zero values is derived from the first application; when
	// nothing applied, totals are zero-value money (documented).
	platform := money.Money{}
	host := money.Money{}
	currency := money.Currency("")
	for _, a := range applications {
		if currency == "" {
			currency = a.Effective.Currency()
			var err error
			platform, err = money.Zero(currency)
			if err != nil {
				return SponsorSummary{}, err
			}
			host, err = money.Zero(currency)
			if err != nil {
				return SponsorSummary{}, err
			}
		}
		target := &host
		switch mode {
		case SponsorPaysOwn:
			if a.Candidate.Sponsor.Kind == SponsorPlatform {
				target = &platform
			}
		case PlatformPaysAll:
			target = &platform
		default:
			return SponsorSummary{}, pricing.NewValidationError("sponsorship_mode_invalid",
				"sponsorship mode %q is not defined", mode)
		}
		sum, err := target.Add(a.Effective)
		if err != nil {
			return SponsorSummary{}, err
		}
		*target = sum
	}
	return SponsorSummary{Platform: platform, Host: host}, nil
}

func joinStrings(parts []string, sep string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += sep
		}
		out += p
	}
	return out
}
