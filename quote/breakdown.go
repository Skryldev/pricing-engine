package quote

import (
	"sort"
	"strings"

	"github.com/skryldev/pricing-engine"
	"github.com/skryldev/pricing-engine/discount"
	"github.com/skryldev/pricing-engine/money"
)

// joinReasons renders a reason list deterministically for rejection details.
func joinReasons(reasons []discount.RejectionReason) string {
	codes := make([]string, 0, len(reasons))
	for _, r := range reasons {
		codes = append(codes, string(r))
	}
	return strings.Join(codes, ",")
}

// buildFeeLines assembles the per-stay fee lines: per-night fees accumulate
// their stay total, per-stay fees appear once.
func buildFeeLines(fees []AdditionalFee, nightsCount int) ([]FeeLine, error) {
	out := make([]FeeLine, 0, len(fees))
	for _, f := range fees {
		line := FeeLine{Kind: f.Kind, Name: f.Name, Mode: f.Mode, UnitAmount: f.Amount}
		switch f.Mode {
		case FeePerNight:
			total, err := f.Amount.Times(int64(nightsCount))
			if err != nil {
				return nil, err
			}
			line.Total = total
		case FeePerStay:
			line.Total = f.Amount
		default:
			return nil, pricing.NewValidationError("fee_mode_invalid", "fee mode %q is not defined", f.Mode)
		}
		out = append(out, line)
	}
	return out, nil
}

// perNightFeeLines returns the fee lines applied to a single night.
func perNightFeeLines(fees []AdditionalFee) ([]FeeLine, error) {
	out := make([]FeeLine, 0, len(fees))
	for _, f := range fees {
		if f.Mode != FeePerNight {
			continue
		}
		out = append(out, FeeLine{Kind: f.Kind, Name: f.Name, Mode: f.Mode, UnitAmount: f.Amount, Total: f.Amount})
	}
	return out, nil
}

// sumFeeLines adds up fee totals with overflow detection. An empty list sums
// to zero in the given (canonical) currency so downstream arithmetic always
// carries the currency.
func sumFeeLines(lines []FeeLine, cur money.Currency) (money.Money, error) {
	sum, err := money.Zero(cur)
	if err != nil {
		return money.Money{}, err
	}
	for _, l := range lines {
		s, err := sum.Add(l.Total)
		if err != nil {
			return money.Money{}, err
		}
		sum = s
	}
	return sum, nil
}

// uniqueSortedTariffIDs dedups and sorts the selected tariff identifiers.
func uniqueSortedTariffIDs(ids []pricing.TariffID) []pricing.TariffID {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[pricing.TariffID]struct{}, len(ids))
	out := make([]pricing.TariffID, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// allocateNightDiscounts spreads the total discount across nights
// proportionally to the nightly totals (largest-remainder, exact sum). It is
// informational: the authoritative discount amounts live in the applications.
func allocateNightDiscounts(total money.Money, nights []pricing.CalendarDate, weights []money.Money) ([]NightDiscountAllocation, error) {
	if total.IsZero() || len(nights) == 0 {
		return nil, nil
	}
	w := make([]int64, len(weights))
	anyPositive := false
	for i, m := range weights {
		w[i] = m.Amount()
		if m.Amount() > 0 {
			anyPositive = true
		}
	}
	if !anyPositive {
		return nil, nil
	}
	shares, err := money.Allocate(total, w)
	if err != nil {
		return nil, err
	}
	out := make([]NightDiscountAllocation, 0, len(nights))
	for i, n := range nights {
		out = append(out, NightDiscountAllocation{Night: n, Amount: shares[i]})
	}
	return out, nil
}

// sortedCandidatesByID returns a sorted copy (never mutates the input).
func sortedCandidatesByID(cands []discount.Candidate) []discount.Candidate {
	out := make([]discount.Candidate, len(cands))
	copy(out, cands)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// sortedRejectionsByID returns rejections sorted by candidate ID.
func sortedRejectionsByID(rej []discount.Rejection) []discount.Rejection {
	out := make([]discount.Rejection, len(rej))
	copy(out, rej)
	sort.Slice(out, func(i, j int) bool { return out[i].Candidate.ID < out[j].Candidate.ID })
	return out
}
