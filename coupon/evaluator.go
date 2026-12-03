package coupon

import (
	"github.com/skryldev/pricing-engine"
	"github.com/skryldev/pricing-engine/discount"
)

// DiscountCandidate builds the discount candidate this coupon produces. The
// candidate key is deterministic ("coupon:<id>").
func (c Coupon) DiscountCandidate() (discount.Candidate, error) {
	if err := c.Validate(); err != nil {
		return discount.Candidate{}, err
	}
	cand := discount.Candidate{
		ID:         discount.NewCandidateID(discount.SourceCoupon, string(c.ID)),
		Source:     discount.SourceCoupon,
		CouponID:   c.ID,
		StackGroup: c.StackGroup,
		Priority:   0,
		Spec:       c.Discount,
		Sponsor:    c.Sponsor,
	}
	if err := cand.Validate(); err != nil {
		return discount.Candidate{}, err
	}
	return cand, nil
}

// ValidateCoupons validates a snapshot of coupons as a whole: every coupon
// must be individually valid and identifiers must be unique. Codes are not
// required to be unique across the snapshot (multiple coupon definitions may
// share a code shape), but duplicate IDs are ambiguous and rejected.
func ValidateCoupons(coupons []Coupon) error {
	seen := make(map[pricing.CouponID]struct{}, len(coupons))
	for _, c := range coupons {
		if err := c.Validate(); err != nil {
			return err
		}
		if _, dup := seen[c.ID]; dup {
			return pricing.NewValidationError("duplicate_coupon_id",
				"coupon snapshot contains duplicate id %q", c.ID)
		}
		seen[c.ID] = struct{}{}
	}
	return nil
}
