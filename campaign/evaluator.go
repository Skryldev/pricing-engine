package campaign

import (
	"github.com/skryldev/pricing-engine"
	"github.com/skryldev/pricing-engine/discount"
)

// DiscountCandidate builds the discount candidate this campaign produces.
// The candidate key is deterministic ("campaign:<id>"). It requires the
// campaign to be valid; eligibility is evaluated separately by
// EvaluateEligibility.
func (c Campaign) DiscountCandidate() (discount.Candidate, error) {
	if err := c.Validate(); err != nil {
		return discount.Candidate{}, err
	}
	cand := discount.Candidate{
		ID:         discount.NewCandidateID(discount.SourceCampaign, string(c.ID)),
		Source:     discount.SourceCampaign,
		CampaignID: c.ID,
		StackGroup: c.StackGroup,
		Priority:   c.Priority,
		Spec:       c.Discount,
		Sponsor:    c.Sponsor,
	}
	if err := cand.Validate(); err != nil {
		return discount.Candidate{}, err
	}
	return cand, nil
}

// ValidateCampaigns validates a snapshot of campaigns as a whole: every
// campaign must be individually valid and identifiers must be unique.
func ValidateCampaigns(campaigns []Campaign) error {
	seen := make(map[pricing.CampaignID]struct{}, len(campaigns))
	for _, c := range campaigns {
		if err := c.Validate(); err != nil {
			return err
		}
		if _, dup := seen[c.ID]; dup {
			return pricing.NewValidationError("duplicate_campaign_id",
				"campaign snapshot contains duplicate id %q", c.ID)
		}
		seen[c.ID] = struct{}{}
	}
	return nil
}
