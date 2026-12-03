package pricing

import (
	"unicode/utf8"
)

// The engine models every identifier as a distinct domain type to avoid
// primitive obsession. Identifiers are opaque, caller-assigned strings; the
// engine never generates, resolves, or reorders them. Unless a rule says
// otherwise, identifiers are never used to break ties.

// TariffID identifies a nightly price rule.
type TariffID string

// PropertyID identifies an accommodation property.
type PropertyID string

// HostID identifies a host (owner of properties).
type HostID string

// UserID identifies a customer account.
type UserID string

// EventID identifies a calendar event (Nowruz, Yalda, holidays, ...).
type EventID string

// CampaignID identifies a marketing campaign.
type CampaignID string

// CouponID identifies a coupon definition.
type CouponID string

// maxIDLen bounds identifier size to keep diagnostics readable.
const maxIDLen = 256

// IsZero reports whether the identifier is unset (empty string). Unset
// identifiers are meaningful in optional contexts (for example a campaign
// without an event condition).
func (x TariffID) IsZero() bool   { return x == "" }
func (x PropertyID) IsZero() bool { return x == "" }
func (x HostID) IsZero() bool     { return x == "" }
func (x UserID) IsZero() bool     { return x == "" }
func (x EventID) IsZero() bool    { return x == "" }
func (x CampaignID) IsZero() bool { return x == "" }
func (x CouponID) IsZero() bool   { return x == "" }

// String returns the raw identifier value.
func (x TariffID) String() string   { return string(x) }
func (x PropertyID) String() string { return string(x) }
func (x HostID) String() string     { return string(x) }
func (x UserID) String() string     { return string(x) }
func (x EventID) String() string    { return string(x) }
func (x CampaignID) String() string { return string(x) }
func (x CouponID) String() string   { return string(x) }

// validateID enforces the shared identifier invariants: non-empty, valid
// UTF-8, no whitespace or control characters, bounded length.
func validateID(kind, value string) error {
	if value == "" {
		return NewValidationError("id_required", "%s must not be empty", kind)
	}
	if len(value) > maxIDLen {
		return NewValidationError("id_too_long", "%s exceeds %d bytes", kind, maxIDLen)
	}
	if !utf8.ValidString(value) {
		return NewValidationError("id_not_utf8", "%s must be valid UTF-8", kind)
	}
	for _, r := range value {
		if r <= ' ' || r == 0x7f {
			return NewValidationError("id_invalid_chars", "%s must not contain whitespace or control characters", kind)
		}
	}
	return nil
}

// NewTariffID validates and wraps a tariff identifier.
func NewTariffID(v string) (TariffID, error) {
	if err := validateID("tariff id", v); err != nil {
		return "", err
	}
	return TariffID(v), nil
}

// NewPropertyID validates and wraps a property identifier.
func NewPropertyID(v string) (PropertyID, error) {
	if err := validateID("property id", v); err != nil {
		return "", err
	}
	return PropertyID(v), nil
}

// NewHostID validates and wraps a host identifier.
func NewHostID(v string) (HostID, error) {
	if err := validateID("host id", v); err != nil {
		return "", err
	}
	return HostID(v), nil
}

// NewUserID validates and wraps a user identifier.
func NewUserID(v string) (UserID, error) {
	if err := validateID("user id", v); err != nil {
		return "", err
	}
	return UserID(v), nil
}

// NewEventID validates and wraps an event identifier.
func NewEventID(v string) (EventID, error) {
	if err := validateID("event id", v); err != nil {
		return "", err
	}
	return EventID(v), nil
}

// NewCampaignID validates and wraps a campaign identifier.
func NewCampaignID(v string) (CampaignID, error) {
	if err := validateID("campaign id", v); err != nil {
		return "", err
	}
	return CampaignID(v), nil
}

// NewCouponID validates and wraps a coupon identifier.
func NewCouponID(v string) (CouponID, error) {
	if err := validateID("coupon id", v); err != nil {
		return "", err
	}
	return CouponID(v), nil
}

// Priority is a numeric ranking used only between rules that already share
// the same precedence class, scope specificity, and condition specificity.
// The engine never compares priorities across unrelated ownership scopes.
type Priority int32

// PriorityNeutral is the zero priority; it carries no special meaning.
const PriorityNeutral Priority = 0

// validateToken enforces a conservative machine-readable token charset
// (letters, digits, underscore, hyphen, dot, colon). It is used for stack
// group names, coupon codes, and quote correlation IDs.
func validateToken(field, value string, minLen, maxLen int) error {
	if len(value) < minLen {
		return NewValidationError("token_too_short", "%s must be at least %d characters", field, minLen)
	}
	if len(value) > maxLen {
		return NewValidationError("token_too_long", "%s must be at most %d characters", field, maxLen)
	}
	if !utf8.ValidString(value) {
		return NewValidationError("token_not_utf8", "%s must be valid UTF-8", field)
	}
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '_' || r == '-' || r == '.' || r == ':':
		default:
			return NewValidationError("token_invalid_chars",
				"%s may only contain letters, digits, '_', '-', '.', ':'", field)
		}
	}
	return nil
}

// ValidateToken validates a machine-readable token (stack group, coupon code,
// quote correlation ID).
func ValidateToken(field, value string, minLen, maxLen int) error {
	return validateToken(field, value, minLen, maxLen)
}

// ValidateLabel validates a human-readable display label (names, descriptions):
// non-empty, valid UTF-8, no control characters, bounded length.
func ValidateLabel(field, value string, maxLen int) error {
	if value == "" {
		return NewValidationError("label_required", "%s must not be empty", field)
	}
	if len(value) > maxLen {
		return NewValidationError("label_too_long", "%s exceeds %d bytes", field, maxLen)
	}
	if !utf8.ValidString(value) {
		return NewValidationError("label_not_utf8", "%s must be valid UTF-8", field)
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return NewValidationError("label_control_chars", "%s must not contain control characters", field)
		}
	}
	return nil
}
