package discount

import (
	"sort"

	"github.com/skryldev/pricing-engine/money"
)

// groupCandidates buckets validated candidates by stack group and returns the
// buckets in the policy's declared group order, plus the candidates whose
// group is unknown (deterministically sorted by candidate ID).
func groupCandidates(candidates []Candidate, policy PlatformDiscountPolicy) (buckets [][]Candidate, unknown []Candidate) {
	byGroup := make(map[string][]Candidate)
	for _, c := range candidates {
		byGroup[c.StackGroup] = append(byGroup[c.StackGroup], c)
	}
	known := make(map[string]bool, len(policy.Groups))
	for _, g := range policy.Groups {
		known[g.Name] = true
		grp := byGroup[g.Name]
		if len(grp) == 0 {
			continue
		}
		buckets = append(buckets, grp)
	}
	for name, grp := range byGroup {
		if !known[name] {
			unknown = append(unknown, grp...)
		}
	}
	sort.Slice(unknown, func(i, j int) bool { return unknown[i].ID < unknown[j].ID })
	return buckets, unknown
}

// candidateLess orders candidates by the documented deterministic order:
// priority desc, then candidate ID asc.
func candidateLess(a, b Candidate) bool {
	if a.Priority != b.Priority {
		return a.Priority > b.Priority
	}
	return a.ID < b.ID
}

// nominalByCandidate computes the nominal discount of every candidate against
// base under the policy rounding rule.
func nominalByCandidate(candidates []Candidate, base money.Money, rounding money.Rounding) (map[string]money.Money, error) {
	out := make(map[string]money.Money, len(candidates))
	for _, c := range candidates {
		n, err := c.Spec.NominalDiscount(base, rounding)
		if err != nil {
			return nil, err
		}
		out[c.ID] = n
	}
	return out, nil
}

// selectWinners applies the group's winner rule and returns (winners, losers)
// in deterministic order.
func selectWinners(rule StackGroupRule, group []Candidate, nominals map[string]money.Money) ([]Candidate, []Candidate) {
	sorted := make([]Candidate, len(group))
	copy(sorted, group)
	switch {
	case rule.AllowMultiple:
		sort.Slice(sorted, func(i, j int) bool { return candidateLess(sorted[i], sorted[j]) })
		return sorted, nil
	case rule.WinnerRule == WinnerLargestDiscount:
		sort.Slice(sorted, func(i, j int) bool {
			a, b := sorted[i], sorted[j]
			na, nb := nominals[a.ID], nominals[b.ID]
			if na.Amount() != nb.Amount() {
				return na.Amount() > nb.Amount()
			}
			if a.Priority != b.Priority {
				return a.Priority > b.Priority
			}
			return a.ID < b.ID
		})
	case rule.WinnerRule == WinnerHighestPriority:
		sort.Slice(sorted, func(i, j int) bool {
			a, b := sorted[i], sorted[j]
			na, nb := nominals[a.ID], nominals[b.ID]
			if a.Priority != b.Priority {
				return a.Priority > b.Priority
			}
			if na.Amount() != nb.Amount() {
				return na.Amount() > nb.Amount()
			}
			return a.ID < b.ID
		})
	}
	if len(sorted) == 0 {
		return nil, nil
	}
	return sorted[:1], sorted[1:]
}

// subFloor returns base minus the floor, treating an unset (zero-value,
// currency-less) floor as zero. The result may be negative when base is
// below the floor; callers clamp to zero.
func subFloor(base money.Money, floor money.Money) (money.Money, error) {
	if floor.IsZero() && floor.Currency() == "" {
		return base, nil
	}
	return base.Sub(floor)
}
