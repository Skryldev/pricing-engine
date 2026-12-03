// Package campaign models marketing programs that generate discount
// candidates for eligible stays.
//
// Campaigns are platform-, host-, or property-scoped, carry eligibility
// conditions (validity, stay length, booking amount, guest counts, event
// linkage), a discount specification, a stack group, sponsor attribution and
// usage-limit metadata. The engine evaluates eligibility and builds discount
// candidates; it never decrements usage counters, reserves, or persists
// anything - enforcement and redemption belong to the Application Layer.
package campaign

import (
	"github.com/skryldev/pricing-engine"
	"github.com/skryldev/pricing-engine/discount"
	"github.com/skryldev/pricing-engine/money"
)

// Level is the ownership level of a campaign.
type Level string

const (
	// LevelPlatform marks platform-run programs (global).
	LevelPlatform Level = "PLATFORM"
	// LevelHost marks host-run programs for all of the host's properties.
	LevelHost Level = "HOST"
	// LevelProperty marks host-run programs for one specific property.
	LevelProperty Level = "PROPERTY"
)

// Valid reports whether the level is defined.
func (l Level) Valid() bool {
	switch l {
	case LevelPlatform, LevelHost, LevelProperty:
		return true
	default:
		return false
	}
}

// UsageMetadata is informational usage-limit data for the Application Layer.
// MaxTotalRedemptions = 0 means unlimited (documented; disabling a campaign
// is done through the Active flag). The engine does not enforce counters.
type UsageMetadata struct {
	MaxTotalRedemptions int64 `json:"max_total_redemptions"`
}

// Validate checks the metadata.
func (u UsageMetadata) Validate() error {
	if u.MaxTotalRedemptions < 0 {
		return pricing.NewValidationError("usage_limit_negative",
			"usage limits must not be negative")
	}
	return nil
}

// Campaign is a marketing program.
type Campaign struct {
	// ID uniquely identifies the campaign.
	ID pricing.CampaignID `json:"id"`
	// Name is a human-readable label.
	Name string `json:"name"`
	// Level selects the ownership scope.
	Level Level `json:"level"`
	// HostID is the owning host (required for host/property levels).
	HostID pricing.HostID `json:"host_id,omitempty"`
	// PropertyID targets one property (required for property level only).
	PropertyID pricing.PropertyID `json:"property_id,omitempty"`
	// Priority ranks the candidate inside its stack group.
	Priority pricing.Priority `json:"priority"`
	// Validity is the window in which the check-in date must fall
	// (inclusive on both ends).
	Validity pricing.DateRange `json:"validity"`
	// MinStayNights is the minimum stay length (0 = none).
	MinStayNights int `json:"min_stay_nights,omitempty"`
	// MinBookingAmount is the minimum pre-discount subtotal (zero = none).
	MinBookingAmount money.Money `json:"min_booking_amount,omitempty"`
	// MinGuests constrains the total guest count (0 = none).
	MinGuests int `json:"min_guests,omitempty"`
	// MaxGuests constrains the total guest count (0 = none).
	MaxGuests int `json:"max_guests,omitempty"`
	// EventCondition optionally requires the stay to overlap the event.
	EventCondition pricing.EventID `json:"event_condition,omitempty"`
	// Discount is the computation rule of the produced candidate.
	Discount discount.Spec `json:"discount"`
	// StackGroup is the stacking group of the produced candidate.
	StackGroup string `json:"stack_group"`
	// Sponsor attributes funding of the discount.
	Sponsor discount.Sponsor `json:"sponsor"`
	// Usage is informational usage-limit metadata.
	Usage UsageMetadata `json:"usage"`
	// Active is the lifecycle flag.
	Active bool `json:"active"`
}

// NewCampaign validates and constructs a Campaign.
func NewCampaign(c Campaign) (Campaign, error) {
	if err := c.Validate(); err != nil {
		return Campaign{}, err
	}
	return c, nil
}

// Validate enforces all campaign invariants, including the strict level/field
// shape rules.
func (c Campaign) Validate() error {
	if c.ID.IsZero() {
		return pricing.NewValidationError("id_required", "campaign id must not be empty")
	}
	if _, err := pricing.NewCampaignID(string(c.ID)); err != nil {
		return err
	}
	if err := pricing.ValidateLabel("campaign name", c.Name, 200); err != nil {
		return err
	}
	if !c.Level.Valid() {
		return pricing.NewValidationError("campaign_level_invalid", "campaign level %q is not defined", c.Level)
	}
	switch c.Level {
	case LevelPlatform:
		if !c.HostID.IsZero() || !c.PropertyID.IsZero() {
			return pricing.NewValidationError("campaign_scope_invalid",
				"platform campaigns must not carry host or property targeting")
		}
	case LevelHost:
		if c.HostID.IsZero() {
			return pricing.NewValidationError("campaign_host_required",
				"host campaigns require a host id")
		}
		if !c.PropertyID.IsZero() {
			return pricing.NewValidationError("campaign_property_forbidden",
				"host campaigns must not target one property; use a property campaign")
		}
	case LevelProperty:
		if c.HostID.IsZero() || c.PropertyID.IsZero() {
			return pricing.NewValidationError("campaign_scope_invalid",
				"property campaigns require both host and property ids")
		}
	}
	if err := c.Validity.Validate(); err != nil {
		return err
	}
	if c.MinStayNights < 0 || c.MinStayNights > pricing.MaxExpandDays {
		return pricing.NewValidationError("min_stay_invalid",
			"min stay nights must be within 0..%d", pricing.MaxExpandDays)
	}
	if !c.MinBookingAmount.IsZero() {
		if err := c.MinBookingAmount.EnsureNonNegative("campaign min booking amount"); err != nil {
			return err
		}
	}
	if c.MinGuests < 0 || c.MaxGuests < 0 {
		return pricing.NewValidationError("guest_condition_invalid",
			"guest conditions must not be negative")
	}
	if c.MinGuests > 0 && c.MaxGuests > 0 && c.MinGuests > c.MaxGuests {
		return pricing.NewValidationError("guest_condition_order",
			"min guests must not exceed max guests")
	}
	if !c.EventCondition.IsZero() {
		if _, err := pricing.NewEventID(string(c.EventCondition)); err != nil {
			return err
		}
	}
	if err := c.Discount.Validate(); err != nil {
		return err
	}
	if err := pricing.ValidateToken("campaign stack group", c.StackGroup, 1, 64); err != nil {
		return err
	}
	if err := c.Sponsor.Validate(); err != nil {
		return err
	}
	return c.Usage.Validate()
}

// MatchesScope reports whether the campaign can apply to the property
// identified by (propID, hostID).
func (c Campaign) MatchesScope(propID pricing.PropertyID, hostID pricing.HostID) bool {
	switch c.Level {
	case LevelPlatform:
		return true
	case LevelHost:
		return c.HostID == hostID
	case LevelProperty:
		return c.PropertyID == propID && c.HostID == hostID
	default:
		return false
	}
}
