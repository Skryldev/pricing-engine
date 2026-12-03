// Package event models business calendar occasions (Nowruz, Yalda, national
// holidays, seasonal windows, special dates) used as pricing and campaign
// context.
//
// An Event is not a price and not a discount; it is calendar context.
// Other domains (tariff conditions, campaign event conditions) reference
// events by EventID and evaluate coverage on supplied event snapshots.
//
// All date semantics use the proleptic Gregorian calendar with local property
// calendar dates. Persian-calendar anchoring (exact equinox-based Nowruz) is
// intentionally out of scope: callers needing it supply events with concrete
// Gregorian windows per year. YearlyGregorian recurrence is the explicitly
// supported recurrence form.
package event

import (
	"github.com/skryldev/pricing-engine"
)

// EventType categorizes the business occasion. The engine treats all types
// uniformly (the type is diagnostic metadata), but keeps it strongly typed so
// callers can branch safely.
type EventType string

const (
	// EventNowruz marks Nowruz (Persian New Year) windows.
	EventNowruz EventType = "NOWRUZ"
	// EventYalda marks Yalda night and adjacent dates.
	EventYalda EventType = "YALDA"
	// EventNationalHoliday marks official national holidays.
	EventNationalHoliday EventType = "NATIONAL_HOLIDAY"
	// EventSeasonal marks multi-week seasonal windows.
	EventSeasonal EventType = "SEASONAL"
	// EventSpecialDate marks special commercial dates (e.g. Black Friday).
	EventSpecialDate EventType = "SPECIAL_DATE"
	// EventCustom marks any other platform-defined occasion.
	EventCustom EventType = "CUSTOM"
)

// Valid reports whether the event type is defined.
func (t EventType) Valid() bool {
	switch t {
	case EventNowruz, EventYalda, EventNationalHoliday, EventSeasonal, EventSpecialDate, EventCustom:
		return true
	default:
		return false
	}
}

// RecurrenceKind selects how an event repeats across years.
type RecurrenceKind string

const (
	// RecurrenceNone applies the event exactly within its Period.
	RecurrenceNone RecurrenceKind = "NONE"
	// RecurrenceYearlyGregorian re-applies the event's month/day window on
	// every year (Gregorian calendar), wrapping across year boundaries when
	// the period does. February 29 anchors simply do not occur in non-leap
	// years; they are never silently remapped to February 28.
	RecurrenceYearlyGregorian RecurrenceKind = "YEARLY_GREGORIAN"
)

// Valid reports whether the recurrence kind is defined.
func (k RecurrenceKind) Valid() bool {
	switch k {
	case RecurrenceNone, RecurrenceYearlyGregorian:
		return true
	default:
		return false
	}
}

// Recurrence describes optional repetition of an event.
type Recurrence struct {
	// Kind selects the repetition mode.
	Kind RecurrenceKind `json:"kind"`
	// HasUntil marks Until as meaningful (an optional horizon).
	HasUntil bool `json:"has_until"`
	// Until bounds yearly recurrence: the event never covers dates after
	// Until (inclusive). Ignored when HasUntil=false.
	Until pricing.CalendarDate `json:"until"`
}

// Validate checks the recurrence shape.
func (r Recurrence) Validate() error {
	if !r.Kind.Valid() {
		return pricing.NewValidationError("recurrence_kind_invalid", "recurrence kind %q is not defined", r.Kind)
	}
	if r.HasUntil {
		if err := r.Until.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// Event is a business occasion with calendar coverage.
type Event struct {
	// ID uniquely identifies the event.
	ID pricing.EventID `json:"id"`
	// Name is a human-readable label.
	Name string `json:"name"`
	// Type categorizes the occasion.
	Type EventType `json:"type"`
	// Period is the anchor window (inclusive). For RecurrenceNone it is the
	// literal applicability window; for yearly recurrence its month/day span
	// repeats each year.
	Period pricing.DateRange `json:"period"`
	// Recurrence selects repetition behavior.
	Recurrence Recurrence `json:"recurrence"`
	// Active is the lifecycle flag. Inactive events never cover dates.
	Active bool `json:"active"`
}

// NewEvent validates and constructs an Event.
func NewEvent(id pricing.EventID, name string, typ EventType, period pricing.DateRange, rec Recurrence, active bool) (Event, error) {
	e := Event{ID: id, Name: name, Type: typ, Period: period, Recurrence: rec, Active: active}
	if err := e.Validate(); err != nil {
		return Event{}, err
	}
	return e, nil
}

// Validate enforces all event invariants.
func (e Event) Validate() error {
	if e.ID.IsZero() {
		return pricing.NewValidationError("id_required", "event id must not be empty")
	}
	if _, err := pricing.NewEventID(string(e.ID)); err != nil {
		return err
	}
	if err := pricing.ValidateLabel("event name", e.Name, 200); err != nil {
		return err
	}
	if !e.Type.Valid() {
		return pricing.NewValidationError("event_type_invalid", "event type %q is not defined", e.Type)
	}
	if err := e.Period.Validate(); err != nil {
		return err
	}
	return e.Recurrence.Validate()
}

// AppliesOn reports whether the event's calendar coverage includes d. It is
// pure date logic and intentionally ignores the Active lifecycle flag;
// active filtering belongs to the callers that build coverage indexes.
func (e Event) AppliesOn(d pricing.CalendarDate) bool {
	switch e.Recurrence.Kind {
	case RecurrenceNone:
		return e.Period.Contains(d)
	case RecurrenceYearlyGregorian:
		if e.Recurrence.HasUntil && d.After(e.Recurrence.Until) {
			return false
		}
		return e.annualizedContains(d)
	default:
		return false
	}
}

// annualizedContains checks d against the event's month/day span repeated on
// every year. Neighboring years are probed so wrap-around windows (e.g.
// December 20 to January 5) match correctly.
func (e Event) annualizedContains(d pricing.CalendarDate) bool {
	span := e.Period.Days() - 1 // inclusive span length in days
	for y := d.Year - 1; y <= d.Year+1; y++ {
		from := pricing.CalendarDate{Year: y, Month: e.Period.From.Month, Day: e.Period.From.Day}
		if !isRealDate(from) {
			// February 29 anchor in a non-leap year: the event simply does
			// not occur; never remap it.
			continue
		}
		to, err := from.AddDays(int(span))
		if err != nil {
			continue
		}
		window := pricing.DateRange{From: from, To: to}
		if window.Contains(d) {
			return true
		}
	}
	return false
}

// isRealDate reports whether (y, m, d) names an existing calendar day.
func isRealDate(d pricing.CalendarDate) bool {
	return d.Validate() == nil
}
