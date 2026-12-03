package event

import (
	"testing"
	"time"

	"github.com/skryldev/pricing-engine"
)

func mustDate(t *testing.T, y int, m time.Month, d int) pricing.CalendarDate {
	t.Helper()
	c, err := pricing.NewCalendarDate(y, m, d)
	if err != nil {
		t.Fatalf("date: %v", err)
	}
	return c
}

func mustRange(t *testing.T, from, to pricing.CalendarDate) pricing.DateRange {
	t.Helper()
	r, err := pricing.NewDateRange(from, to)
	if err != nil {
		t.Fatalf("range: %v", err)
	}
	return r
}

func mustEvent(t *testing.T, id string, from, to pricing.CalendarDate, rec Recurrence, active bool) Event {
	t.Helper()
	e, err := NewEvent(pricing.EventID(id), "event-"+id, EventCustom, mustRange(t, from, to), rec, active)
	if err != nil {
		t.Fatalf("event %s: %v", id, err)
	}
	return e
}

func TestEventValidation(t *testing.T) {
	p := mustRange(t, mustDate(t, 2026, time.March, 20), mustDate(t, 2026, time.March, 25))
	if _, err := NewEvent("", "x", EventNowruz, p, Recurrence{Kind: RecurrenceNone}, true); err == nil {
		t.Fatal("empty id must be rejected")
	}
	if _, err := NewEvent("e1", "", EventNowruz, p, Recurrence{Kind: RecurrenceNone}, true); err == nil {
		t.Fatal("empty name must be rejected")
	}
	if _, err := NewEvent("e1", "x", "MADRID", p, Recurrence{Kind: RecurrenceNone}, true); err == nil {
		t.Fatal("unknown type must be rejected")
	}
	if _, err := NewEvent("e1", "x", EventNowruz, p, Recurrence{Kind: "WEEKLY"}, true); err == nil {
		t.Fatal("unknown recurrence must be rejected")
	}
	e := mustEvent(t, "e1", p.From, p.To, Recurrence{Kind: RecurrenceNone}, true)
	if err := e.Validate(); err != nil {
		t.Fatalf("valid event rejected: %v", err)
	}
}

func TestValidateEventsRejectsDuplicates(t *testing.T) {
	a := mustEvent(t, "e1", mustDate(t, 2026, time.March, 20), mustDate(t, 2026, time.March, 21), Recurrence{Kind: RecurrenceNone}, true)
	b := mustEvent(t, "e1", mustDate(t, 2026, time.April, 1), mustDate(t, 2026, time.April, 2), Recurrence{Kind: RecurrenceNone}, true)
	if err := ValidateEvents([]Event{a, b}); err == nil {
		t.Fatal("duplicate ids must be rejected")
	}
	if err := ValidateEvents([]Event{a}); err != nil {
		t.Fatalf("single event: %v", err)
	}
}

func TestAppliesOnFixedPeriod(t *testing.T) {
	e := mustEvent(t, "h1", mustDate(t, 2026, time.March, 20), mustDate(t, 2026, time.March, 25), Recurrence{Kind: RecurrenceNone}, true)
	if !e.AppliesOn(mustDate(t, 2026, time.March, 20)) {
		t.Fatal("period is inclusive on the start")
	}
	if !e.AppliesOn(mustDate(t, 2026, time.March, 25)) {
		t.Fatal("period is inclusive on the end")
	}
	if e.AppliesOn(mustDate(t, 2026, time.March, 26)) {
		t.Fatal("date after period must not match")
	}
	if e.AppliesOn(mustDate(t, 2027, time.March, 22)) {
		t.Fatal("RecurrenceNone must not repeat across years")
	}
}

func TestAppliesOnYearlyRecurrence(t *testing.T) {
	// Yalda-like window: December 20 - December 21, repeating yearly.
	e := mustEvent(t, "yalda", mustDate(t, 2026, time.December, 20), mustDate(t, 2026, time.December, 21), Recurrence{Kind: RecurrenceYearlyGregorian}, true)
	if !e.AppliesOn(mustDate(t, 2026, time.December, 21)) {
		t.Fatal("anchor year must match")
	}
	if !e.AppliesOn(mustDate(t, 2027, time.December, 20)) {
		t.Fatal("yearly recurrence must apply on the next year")
	}
	if !e.AppliesOn(mustDate(t, 2030, time.December, 21)) {
		t.Fatal("yearly recurrence must apply on far years")
	}
	if e.AppliesOn(mustDate(t, 2027, time.January, 5)) {
		t.Fatal("outside the annual window must not match")
	}
	// Wrap-around window: December 28 - January 3.
	wrap := mustEvent(t, "wrap", mustDate(t, 2026, time.December, 28), mustDate(t, 2027, time.January, 3), Recurrence{Kind: RecurrenceYearlyGregorian}, true)
	if !wrap.AppliesOn(mustDate(t, 2027, time.January, 2)) {
		t.Fatal("wrap window must match January side of the next year")
	}
	if !wrap.AppliesOn(mustDate(t, 2028, time.December, 30)) {
		t.Fatal("wrap window must match December side")
	}
	if wrap.AppliesOn(mustDate(t, 2027, time.January, 4)) {
		t.Fatal("one day past the wrap window must not match")
	}
	// February 29 anchor: exists only in leap years, never remapped.
	leap := mustEvent(t, "leap", mustDate(t, 2024, time.February, 29), mustDate(t, 2024, time.February, 29), Recurrence{Kind: RecurrenceYearlyGregorian}, true)
	if !leap.AppliesOn(mustDate(t, 2028, time.February, 29)) {
		t.Fatal("leap years must match a Feb 29 anchor")
	}
	if leap.AppliesOn(mustDate(t, 2027, time.February, 28)) {
		t.Fatal("Feb 29 anchor must not silently remap to Feb 28")
	}
	if leap.AppliesOn(mustDate(t, 2027, time.March, 1)) {
		t.Fatal("Feb 29 anchor must not silently remap to Mar 1")
	}
	// Recurrence horizon.
	bounded := mustEvent(t, "b", mustDate(t, 2026, time.December, 20), mustDate(t, 2026, time.December, 21),
		Recurrence{Kind: RecurrenceYearlyGregorian, HasUntil: true, Until: mustDate(t, 2027, time.December, 31)}, true)
	if !bounded.AppliesOn(mustDate(t, 2027, time.December, 20)) {
		t.Fatal("within horizon must match")
	}
	if bounded.AppliesOn(mustDate(t, 2028, time.December, 20)) {
		t.Fatal("after Until must not match")
	}
}

func TestCalendarIndex(t *testing.T) {
	nowruz := mustEvent(t, "nowruz", mustDate(t, 2026, time.March, 20), mustDate(t, 2026, time.March, 24), Recurrence{Kind: RecurrenceNone}, true)
	inactive := mustEvent(t, "inactive", mustDate(t, 2026, time.March, 21), mustDate(t, 2026, time.March, 22), Recurrence{Kind: RecurrenceNone}, false)
	stay := pricing.StayPeriod{CheckIn: mustDate(t, 2026, time.March, 18), CheckOut: mustDate(t, 2026, time.March, 26)}
	horizon, err := stay.NightRange()
	if err != nil {
		t.Fatal(err)
	}
	ix, err := BuildCalendarIndex([]Event{nowruz, inactive}, horizon)
	if err != nil {
		t.Fatal(err)
	}
	// Inactive events never index.
	ids := ix.ActiveEventIDs()
	if len(ids) != 1 || ids[0] != "nowruz" {
		t.Fatalf("active ids = %v", ids)
	}
	if got := ix.EventsOn(mustDate(t, 2026, time.March, 20)); len(got) != 1 || got[0] != "nowruz" {
		t.Fatalf("EventsOn(2026-03-20) = %v", got)
	}
	if got := ix.EventsOn(mustDate(t, 2026, time.March, 19)); got != nil {
		t.Fatalf("EventsOn(outside event) = %v, want nil", got)
	}
	if !ix.Covers("nowruz", mustDate(t, 2026, time.March, 24)) {
		t.Fatal("last event day must be covered")
	}
	if ix.Covers("nowruz", mustDate(t, 2026, time.March, 25)) {
		t.Fatal("day after event must not be covered")
	}
	if ix.Covers("inactive", mustDate(t, 2026, time.March, 21)) {
		t.Fatal("inactive events must not cover")
	}
	if !ix.CoversAny([]pricing.EventID{"nope", "nowruz"}, mustDate(t, 2026, time.March, 22)) {
		t.Fatal("CoversAny must find the covered event")
	}
	// Returned slices are copies.
	s := ix.EventsOn(mustDate(t, 2026, time.March, 20))
	s[0] = "tampered"
	if ix.EventsOn(mustDate(t, 2026, time.March, 20))[0] != "nowruz" {
		t.Fatal("EventsOn must return copies")
	}
}

func TestCalendarIndexRejectsBadInput(t *testing.T) {
	e := mustEvent(t, "e1", mustDate(t, 2026, time.March, 20), mustDate(t, 2026, time.March, 20), Recurrence{Kind: RecurrenceNone}, true)
	stay := pricing.StayPeriod{CheckIn: mustDate(t, 2026, time.March, 20), CheckOut: mustDate(t, 2026, time.March, 22)}
	horizon, _ := stay.NightRange()
	if _, err := BuildCalendarIndex([]Event{e, e}, horizon); err == nil {
		t.Fatal("duplicate ids must be rejected")
	}
	long := mustRange(t, mustDate(t, 2000, time.January, 1), mustDate(t, 2030, time.January, 1))
	if _, err := BuildCalendarIndex([]Event{e}, long); err == nil {
		t.Fatal("oversized horizon must be rejected")
	}
}

func TestCoversWindow(t *testing.T) {
	// Recurring event over a two-year horizon.
	e := mustEvent(t, "yalda", mustDate(t, 2026, time.December, 20), mustDate(t, 2026, time.December, 21), Recurrence{Kind: RecurrenceYearlyGregorian}, true)
	w := mustRange(t, mustDate(t, 2027, time.November, 1), mustDate(t, 2028, time.January, 31))
	covered, samples, err := e.CoversWindow(w, 5)
	if err != nil {
		t.Fatal(err)
	}
	if !covered {
		t.Fatal("yalda 2027 window must intersect")
	}
	if len(samples) == 0 || samples[0].From.String() != "2027-12-20" {
		t.Fatalf("samples = %v", samples)
	}
	disjoint := mustRange(t, mustDate(t, 2027, time.June, 1), mustDate(t, 2027, time.June, 30))
	if covered, _, _ := e.CoversWindow(disjoint, 5); covered {
		t.Fatal("June window must not intersect a December event")
	}
}
