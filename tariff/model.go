// Package tariff models nightly accommodation price rules and provides their
// validation, pure conflict detection and deterministic resolution.
//
// A tariff states a fixed nightly price for a scope (platform mandatory,
// platform default, host, property) under a condition (base, weekday,
// weekend, date range, specific date, event-linked) within an effective date
// range. Resolution follows a fully documented precedence model; conflicts
// between rules of equivalent precedence and incompatible prices are typed
// errors, never silently resolved by input order, IDs or insertion history.
package tariff

import (
	"time"

	"github.com/skryldev/pricing-engine"
	"github.com/skryldev/pricing-engine/money"
)

// ScopeLevel is the ownership level a tariff is defined at.
type ScopeLevel string

const (
	// ScopePlatform marks platform-defined rules.
	ScopePlatform ScopeLevel = "PLATFORM"
	// ScopeHost marks rules a host defined for all of their properties.
	ScopeHost ScopeLevel = "HOST"
	// ScopeProperty marks rules a host defined for one specific property.
	ScopeProperty ScopeLevel = "PROPERTY"
)

// Valid reports whether the level is defined.
func (l ScopeLevel) Valid() bool {
	switch l {
	case ScopePlatform, ScopeHost, ScopeProperty:
		return true
	default:
		return false
	}
}

// Scope defines to which properties a tariff can apply.
//
// Mandatory platform constraints (Level=PLATFORM, Mandatory=true) outrank all
// host-level and property-level rules within their targeting. Platform rules
// may be targeted at one property or one host, or be global; PropertyID and
// HostID must not be set together.
type Scope struct {
	Level      ScopeLevel         `json:"level"`
	Mandatory  bool               `json:"mandatory"`
	PropertyID pricing.PropertyID `json:"property_id,omitempty"`
	HostID     pricing.HostID     `json:"host_id,omitempty"`
}

// Validate enforces the scope shape rules.
func (s Scope) Validate() error {
	if !s.Level.Valid() {
		return pricing.NewValidationError("scope_level_invalid", "scope level %q is not defined", s.Level)
	}
	switch s.Level {
	case ScopeProperty:
		if s.PropertyID.IsZero() {
			return pricing.NewValidationError("scope_property_required", "property-scoped tariffs require a property id")
		}
		if s.HostID.IsZero() {
			return pricing.NewValidationError("scope_host_required", "property-scoped tariffs require the owning host id")
		}
		if s.Mandatory {
			return pricing.NewValidationError("scope_mandatory_invalid", "mandatory constraints are platform-scoped only")
		}
	case ScopeHost:
		if s.HostID.IsZero() {
			return pricing.NewValidationError("scope_host_required", "host-scoped tariffs require a host id")
		}
		if !s.PropertyID.IsZero() {
			return pricing.NewValidationError("scope_property_forbidden",
				"host-scoped tariffs must not target a single property; use a property-scoped tariff")
		}
		if s.Mandatory {
			return pricing.NewValidationError("scope_mandatory_invalid", "mandatory constraints are platform-scoped only")
		}
	case ScopePlatform:
		if !s.PropertyID.IsZero() && !s.HostID.IsZero() {
			return pricing.NewValidationError("scope_ambiguous_target",
				"platform tariffs must target a property or a host, not both")
		}
	}
	if !s.PropertyID.IsZero() {
		if _, err := pricing.NewPropertyID(string(s.PropertyID)); err != nil {
			return err
		}
	}
	if !s.HostID.IsZero() {
		if _, err := pricing.NewHostID(string(s.HostID)); err != nil {
			return err
		}
	}
	return nil
}

// MatchesProperty reports whether the scope can apply to the property
// identified by (propID, hostID).
func (s Scope) MatchesProperty(propID pricing.PropertyID, hostID pricing.HostID) bool {
	switch s.Level {
	case ScopeProperty:
		return s.PropertyID == propID && s.HostID == hostID
	case ScopeHost:
		return s.HostID == hostID
	case ScopePlatform:
		if !s.PropertyID.IsZero() {
			return s.PropertyID == propID
		}
		if !s.HostID.IsZero() {
			return s.HostID == hostID
		}
		return true
	default:
		return false
	}
}

// scopeSpecificity ranks targeting granularity inside one level:
// property-targeted (3) > host-targeted (2) > global (1).
func (s Scope) scopeSpecificity() int {
	switch {
	case !s.PropertyID.IsZero():
		return 3
	case !s.HostID.IsZero():
		return 2
	default:
		return 1
	}
}

// ConditionKind selects the applicability condition of a tariff. Conditions
// are strict: fields that do not belong to the selected kind must be left at
// their zero value, never silently ignored.
type ConditionKind string

const (
	// ConditionBase matches every night within the effective range.
	ConditionBase ConditionKind = "BASE"
	// ConditionWeekday matches the listed weekdays.
	ConditionWeekday ConditionKind = "WEEKDAY"
	// ConditionWeekend matches the platform-policy weekend nights supplied by
	// the caller (a weekend condition carries no parameters of its own).
	ConditionWeekend ConditionKind = "WEEKEND"
	// ConditionDateRange matches nights inside the given range; seasonal
	// tariffs are date-range tariffs with a seasonal label in the name.
	ConditionDateRange ConditionKind = "DATE_RANGE"
	// ConditionSpecificDate matches exactly one local calendar date.
	ConditionSpecificDate ConditionKind = "SPECIFIC_DATE"
	// ConditionEvent matches nights covered by any of the referenced active
	// events.
	ConditionEvent ConditionKind = "EVENT"
)

// Valid reports whether the condition kind is defined.
func (k ConditionKind) Valid() bool {
	switch k {
	case ConditionBase, ConditionWeekday, ConditionWeekend, ConditionDateRange, ConditionSpecificDate, ConditionEvent:
		return true
	default:
		return false
	}
}

// Condition is the applicability rule of a tariff.
type Condition struct {
	Kind         ConditionKind        `json:"kind"`
	Weekdays     []time.Weekday       `json:"weekdays,omitempty"`
	DateRange    pricing.DateRange    `json:"date_range,omitempty"`
	SpecificDate pricing.CalendarDate `json:"specific_date,omitempty"`
	EventIDs     []pricing.EventID    `json:"event_ids,omitempty"`
}

// Validate enforces the strict per-kind field rules.
func (c Condition) Validate() error {
	if !c.Kind.Valid() {
		return pricing.NewValidationError("condition_kind_invalid", "condition kind %q is not defined", c.Kind)
	}
	hasWeekdays := len(c.Weekdays) > 0
	hasRange := !c.DateRange.From.IsZero() || !c.DateRange.To.IsZero()
	hasSpecific := !c.SpecificDate.IsZero()
	hasEvents := len(c.EventIDs) > 0

	allow := func(fields ...bool) error {
		labels := []string{"weekdays", "date_range", "specific_date", "event_ids"}
		flags := []bool{hasWeekdays, hasRange, hasSpecific, hasEvents}
		for i, f := range flags {
			if f && !fields[i] {
				return pricing.NewValidationError("condition_field_mismatch",
					"field %q is not allowed for condition kind %s", labels[i], c.Kind)
			}
		}
		return nil
	}

	switch c.Kind {
	case ConditionBase:
		return allow(false, false, false, false)
	case ConditionWeekday:
		if err := allow(true, false, false, false); err != nil {
			return err
		}
		if len(c.Weekdays) == 0 {
			return pricing.NewValidationError("condition_weekdays_required", "weekday conditions require at least one weekday")
		}
		seen := make(map[time.Weekday]struct{}, len(c.Weekdays))
		for _, w := range c.Weekdays {
			if w < time.Sunday || w > time.Saturday {
				return pricing.NewValidationError("condition_weekday_invalid", "weekday %d is out of range", int(w))
			}
			if _, dup := seen[w]; dup {
				return pricing.NewValidationError("condition_weekday_duplicate", "weekday condition contains duplicate weekdays")
			}
			seen[w] = struct{}{}
		}
		return nil
	case ConditionWeekend:
		return allow(false, false, false, false)
	case ConditionDateRange:
		if err := allow(false, true, false, false); err != nil {
			return err
		}
		return c.DateRange.Validate()
	case ConditionSpecificDate:
		if err := allow(false, false, true, false); err != nil {
			return err
		}
		return c.SpecificDate.Validate()
	case ConditionEvent:
		if err := allow(false, false, false, true); err != nil {
			return err
		}
		seen := make(map[pricing.EventID]struct{}, len(c.EventIDs))
		for _, id := range c.EventIDs {
			if id.IsZero() {
				return pricing.NewValidationError("condition_event_id_empty", "event conditions must not reference an empty event id")
			}
			if _, dup := seen[id]; dup {
				return pricing.NewValidationError("condition_event_duplicate", "event condition contains duplicate event ids")
			}
			seen[id] = struct{}{}
		}
		return nil
	default:
		return pricing.NewValidationError("condition_kind_invalid", "condition kind %q is not defined", c.Kind)
	}
}

// conditionSpecificity ranks conditions inside one scope level. More specific
// conditions outrank less specific ones regardless of priority.
func (c Condition) conditionSpecificity() int {
	switch c.Kind {
	case ConditionSpecificDate:
		return 60
	case ConditionEvent:
		return 50
	case ConditionDateRange:
		return 40
	case ConditionWeekend:
		return 30
	case ConditionWeekday:
		return 20
	case ConditionBase:
		return 10
	default:
		return 0
	}
}

// Tariff is a nightly price rule: a fixed Toman price per night for a scope
// under a condition, effective within an inclusive date range.
//
// The engine supports fixed nightly pricing plus one explicitly supported
// additional condition: MinStayNights (the tariff only applies to stays of at
// least that many nights).
type Tariff struct {
	// ID uniquely identifies the tariff.
	ID pricing.TariffID `json:"id"`
	// Name is a human-readable label (also used for seasonal labeling).
	Name string `json:"name"`
	// Scope defines the ownership/targeting level.
	Scope Scope `json:"scope"`
	// Condition defines which nights the tariff can price.
	Condition Condition `json:"condition"`
	// Priority breaks ties only within equal class/specificity.
	Priority pricing.Priority `json:"priority"`
	// Validity is the effective window, inclusive on both ends.
	Validity pricing.DateRange `json:"validity"`
	// MinStayNights is the minimum stay length for this tariff (0 = none).
	MinStayNights int `json:"min_stay_nights,omitempty"`
	// NightlyPrice is the fixed price per night (Toman or another explicit
	// currency; the quote engine enforces the canonical Toman).
	NightlyPrice money.Money `json:"nightly_price"`
	// Active is the lifecycle flag; inactive tariffs never price nights.
	Active bool `json:"active"`
}

// Validate enforces all tariff invariants.
func (t Tariff) Validate() error {
	if t.ID.IsZero() {
		return pricing.NewValidationError("id_required", "tariff id must not be empty")
	}
	if _, err := pricing.NewTariffID(string(t.ID)); err != nil {
		return err
	}
	if err := pricing.ValidateLabel("tariff name", t.Name, 200); err != nil {
		return err
	}
	if err := t.Scope.Validate(); err != nil {
		return err
	}
	if err := t.Condition.Validate(); err != nil {
		return err
	}
	if err := t.Validity.Validate(); err != nil {
		return err
	}
	if t.MinStayNights < 0 || t.MinStayNights > pricing.MaxExpandDays {
		return pricing.NewValidationError("min_stay_invalid", "min stay nights must be within 0..%d", pricing.MaxExpandDays)
	}
	if err := t.NightlyPrice.EnsureNonNegative("tariff nightly price"); err != nil {
		return err
	}
	return nil
}

// Precedence is the exported, explainable form of a tariff's resolution key.
type Precedence struct {
	// Class: 4 = platform mandatory, 3 = property, 2 = host, 1 = platform default.
	Class int `json:"class"`
	// ScopeSpecificity: 3 = property-targeted, 2 = host-targeted, 1 = global.
	ScopeSpecificity int `json:"scope_specificity"`
	// ConditionSpecificity: 60 specific date, 50 event, 40 date range,
	// 30 weekend, 20 weekday, 10 base.
	ConditionSpecificity int `json:"condition_specificity"`
	// Priority is the numeric priority within full specificity ties.
	Priority pricing.Priority `json:"priority"`
}

// classOf maps a scope to its precedence class.
func classOf(s Scope) int {
	if s.Level == ScopePlatform && s.Mandatory {
		return 4
	}
	switch s.Level {
	case ScopeProperty:
		return 3
	case ScopeHost:
		return 2
	default:
		return 1
	}
}

// precedenceOf builds the resolution key of a tariff.
func precedenceOf(t Tariff) Precedence {
	return Precedence{
		Class:                classOf(t.Scope),
		ScopeSpecificity:     t.Scope.scopeSpecificity(),
		ConditionSpecificity: t.Condition.conditionSpecificity(),
		Priority:             t.Priority,
	}
}

// Compare orders precedence lexicographically; higher wins.
func (p Precedence) Compare(o Precedence) int {
	if p.Class != o.Class {
		return cmpInt(p.Class, o.Class)
	}
	if p.ScopeSpecificity != o.ScopeSpecificity {
		return cmpInt(p.ScopeSpecificity, o.ScopeSpecificity)
	}
	if p.ConditionSpecificity != o.ConditionSpecificity {
		return cmpInt(p.ConditionSpecificity, o.ConditionSpecificity)
	}
	if p.Priority != o.Priority {
		if p.Priority > o.Priority {
			return 1
		}
		return -1
	}
	return 0
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

// Equal reports whether two precedences are fully equivalent.
func (p Precedence) Equal(o Precedence) bool { return p.Compare(o) == 0 }
