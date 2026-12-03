package campaign

import (
	"sort"

	"github.com/skryldev/pricing-engine"
)

// OwnershipSnapshot is the trusted, caller-supplied ownership data the domain
// uses to validate host campaign creation. The Application Layer builds it
// from repositories and authorization checks; ownership information coming
// from an untrusted frontend must never be used here.
type OwnershipSnapshot struct {
	hostID     pricing.HostID
	properties []pricing.PropertyID // sorted copy
}

// NewOwnershipSnapshot validates and builds the snapshot. Duplicate property
// identifiers are rejected as ambiguous data. The property list is copied and
// sorted, so membership checks are deterministic binary searches.
func NewOwnershipSnapshot(host pricing.HostID, properties []pricing.PropertyID) (OwnershipSnapshot, error) {
	if host.IsZero() {
		return OwnershipSnapshot{}, pricing.NewValidationError("ownership_host_required",
			"ownership snapshot requires a host id")
	}
	if _, err := pricing.NewHostID(string(host)); err != nil {
		return OwnershipSnapshot{}, err
	}
	seen := make(map[pricing.PropertyID]struct{}, len(properties))
	props := make([]pricing.PropertyID, 0, len(properties))
	for _, p := range properties {
		if p.IsZero() {
			return OwnershipSnapshot{}, pricing.NewValidationError("ownership_property_empty",
				"ownership snapshot must not contain empty property ids")
		}
		if _, err := pricing.NewPropertyID(string(p)); err != nil {
			return OwnershipSnapshot{}, err
		}
		if _, dup := seen[p]; dup {
			return OwnershipSnapshot{}, pricing.NewValidationError("ownership_property_duplicate",
				"ownership snapshot contains duplicate property %q", p)
		}
		seen[p] = struct{}{}
		props = append(props, p)
	}
	sort.Slice(props, func(i, j int) bool { return props[i] < props[j] })
	return OwnershipSnapshot{hostID: host, properties: props}, nil
}

// HostID returns the snapshot's host.
func (s OwnershipSnapshot) HostID() pricing.HostID { return s.hostID }

// Properties returns a sorted copy of the owned property identifiers.
func (s OwnershipSnapshot) Properties() []pricing.PropertyID {
	out := make([]pricing.PropertyID, len(s.properties))
	copy(out, s.properties)
	return out
}

// Owns reports whether the host owns the property (binary search on the
// sorted snapshot).
func (s OwnershipSnapshot) Owns(propID pricing.PropertyID) bool {
	lo, hi := 0, len(s.properties)
	for lo < hi {
		mid := (lo + hi) / 2
		if s.properties[mid] < propID {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo < len(s.properties) && s.properties[lo] == propID
}

// Sentinel errors of host ownership validation.
var (
	// ErrNotHostScoped: ownership validation was invoked for a platform
	// campaign, which has no host owner.
	ErrNotHostScoped = pricing.NewValidationError("campaign_not_host_scoped",
		"ownership validation applies only to host- and property-scoped campaigns")
	// ErrHostMismatch: the campaign's owner differs from the snapshot host.
	ErrHostMismatch = pricing.NewValidationError("campaign_host_mismatch",
		"the campaign owner does not match the ownership snapshot")
	// ErrPropertyNotOwned: the campaign targets a property the host does not
	// own.
	ErrPropertyNotOwned = pricing.NewValidationError("campaign_property_not_owned",
		"the campaign targets a property outside the ownership snapshot")
)

// ValidateHostOwnership enforces the domain restriction: a host can create
// campaigns only for accommodations owned by that host. Platform campaigns
// have no host owner and fail explicitly (the Application Layer authorizes
// platform campaigns through its own checks).
func ValidateHostOwnership(c Campaign, snap OwnershipSnapshot) error {
	if err := c.Validate(); err != nil {
		return err
	}
	switch c.Level {
	case LevelPlatform:
		return ErrNotHostScoped
	case LevelHost, LevelProperty:
		if c.HostID != snap.HostID() {
			return ErrHostMismatch
		}
		if !c.PropertyID.IsZero() && !snap.Owns(c.PropertyID) {
			return ErrPropertyNotOwned
		}
		return nil
	default:
		return pricing.NewValidationError("campaign_level_invalid", "campaign level %q is not defined", c.Level)
	}
}
