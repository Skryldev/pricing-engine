package campaign

import (
	"testing"
	"time"

	"github.com/skryldev/pricing-engine"
	"github.com/skryldev/pricing-engine/discount"
	"github.com/skryldev/pricing-engine/event"
	"github.com/skryldev/pricing-engine/money"
)

func mustToman(t *testing.T, amount int64) money.Money {
	t.Helper()
	m, err := money.NewToman(amount)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func baseCampaign(id string) Campaign {
	return Campaign{
		ID:         pricing.CampaignID(id),
		Name:       "Nowruz Sale",
		Level:      LevelPlatform,
		Priority:   10,
		Validity:   pricing.DateRange{From: date(2026, time.March, 15), To: date(2026, time.April, 5)},
		Discount:   discount.Spec{Kind: discount.SpecPercentage, Percentage: money.MustPercent(1500)},
		StackGroup: "platform_promo",
		Sponsor:    discount.Sponsor{Kind: discount.SponsorPlatform},
		Active:     true,
	}
}

func date(y int, m time.Month, d int) pricing.CalendarDate {
	c, err := pricing.NewCalendarDate(y, m, d)
	if err != nil {
		panic(err)
	}
	return c
}

func rangeOf(from, to pricing.CalendarDate) pricing.DateRange {
	r, err := pricing.NewDateRange(from, to)
	if err != nil {
		panic(err)
	}
	return r
}

func TestCampaignValidation(t *testing.T) {
	if err := baseCampaign("c1").Validate(); err != nil {
		t.Fatalf("valid campaign: %v", err)
	}
	// Level/field shape rules.
	hostCampaign := baseCampaign("c2")
	hostCampaign.Level = LevelHost
	hostCampaign.HostID = "host-1"
	if err := hostCampaign.Validate(); err != nil {
		t.Fatalf("host campaign: %v", err)
	}
	propCampaign := hostCampaign
	propCampaign.Level = LevelProperty
	propCampaign.PropertyID = "prop-1"
	if err := propCampaign.Validate(); err != nil {
		t.Fatalf("property campaign: %v", err)
	}
	platformWithHost := baseCampaign("c3")
	platformWithHost.HostID = "host-1"
	if err := platformWithHost.Validate(); err == nil {
		t.Fatal("platform campaign with host targeting must fail")
	}
	hostWithoutHost := hostCampaign
	hostWithoutHost.HostID = ""
	if err := hostWithoutHost.Validate(); err == nil {
		t.Fatal("host campaign without host id must fail")
	}
	hostWithProperty := hostCampaign
	hostWithProperty.PropertyID = "prop-1"
	if err := hostWithProperty.Validate(); err == nil {
		t.Fatal("host campaign targeting one property must fail")
	}
	propWithoutProperty := propCampaign
	propWithoutProperty.PropertyID = ""
	if err := propWithoutProperty.Validate(); err == nil {
		t.Fatal("property campaign without property id must fail")
	}
	// Guest condition ordering.
	badGuests := baseCampaign("c4")
	badGuests.MinGuests = 4
	badGuests.MaxGuests = 2
	if err := badGuests.Validate(); err == nil {
		t.Fatal("min guests above max guests must fail")
	}
	// Bad stack group.
	badGroup := baseCampaign("c5")
	badGroup.StackGroup = "bad group!"
	if err := badGroup.Validate(); err == nil {
		t.Fatal("invalid stack group must fail")
	}
	// Empty id.
	emptyID := baseCampaign("")
	if err := emptyID.Validate(); err == nil {
		t.Fatal("empty id must fail")
	}
	// Discount spec surfaced.
	badSpec := baseCampaign("c6")
	badSpec.Discount = discount.Spec{Kind: discount.SpecFixedAmount}
	if err := badSpec.Validate(); err == nil {
		t.Fatal("invalid discount spec must fail")
	}
}

func TestHostOwnershipValidation(t *testing.T) {
	snap, err := NewOwnershipSnapshot("host-1", []pricing.PropertyID{"prop-1", "prop-2"})
	if err != nil {
		t.Fatal(err)
	}
	if !snap.Owns("prop-1") || !snap.Owns("prop-2") || snap.Owns("prop-9") {
		t.Fatal("ownership membership broken")
	}
	props := snap.Properties()
	props[0] = "tampered"
	if snap.Properties()[0] != "prop-1" {
		t.Fatal("Properties must return copies")
	}
	if _, err := NewOwnershipSnapshot("host-1", []pricing.PropertyID{"p1", "p1"}); err == nil {
		t.Fatal("duplicate ownership entries must fail")
	}
	if _, err := NewOwnershipSnapshot("", []pricing.PropertyID{"p1"}); err == nil {
		t.Fatal("empty host must fail")
	}

	// Host campaign for an owned property: valid.
	hostProp := baseCampaign("hc")
	hostProp.Level = LevelProperty
	hostProp.HostID = "host-1"
	hostProp.PropertyID = "prop-1"
	if err := ValidateHostOwnership(hostProp, snap); err != nil {
		t.Fatalf("owned property campaign: %v", err)
	}
	// Host campaign for a foreign property: rejected.
	foreign := hostProp
	foreign.PropertyID = "prop-99"
	if err := ValidateHostOwnership(foreign, snap); err == nil {
		t.Fatal("foreign property campaign must fail")
	} else if err != ErrPropertyNotOwned {
		t.Fatalf("wrong error: %v", err)
	}
	// Host campaign with a mismatched owner id: rejected.
	spoofed := hostProp
	spoofed.HostID = "host-2"
	if err := ValidateHostOwnership(spoofed, snap); err == nil {
		t.Fatal("spoofed owner must fail")
	} else if err != ErrHostMismatch {
		t.Fatalf("wrong error: %v", err)
	}
	// Host-wide campaign: valid when host matches.
	hostWide := baseCampaign("hw")
	hostWide.Level = LevelHost
	hostWide.HostID = "host-1"
	if err := ValidateHostOwnership(hostWide, snap); err != nil {
		t.Fatalf("host-wide campaign: %v", err)
	}
	// Platform campaign: ownership validation is not applicable.
	platform := baseCampaign("pc")
	if err := ValidateHostOwnership(platform, snap); err != ErrNotHostScoped {
		t.Fatalf("platform campaign must fail explicitly: %v", err)
	}
}

func TestCampaignEligibility(t *testing.T) {
	ctx := EligibilityContext{
		PropertyID:  "prop-1",
		HostID:      "host-1",
		CheckIn:     date(2026, time.March, 20),
		Nights:      4,
		TotalGuests: 5,
		BookingBase: mustToman(t, 8_000_000),
	}
	c := baseCampaign("c1")
	if res := EvaluateEligibility(c, ctx); !res.Eligible {
		t.Fatalf("expected eligible: %+v", res.Reasons)
	}

	// Inactive.
	inactive := c
	inactive.Active = false
	res := EvaluateEligibility(inactive, ctx)
	if res.Eligible || res.Reasons[0] != ReasonCampaignInactive {
		t.Fatalf("inactive: %+v", res)
	}

	// Scope mismatch: host campaign for another host.
	hostCampaign := c
	hostCampaign.Level = LevelHost
	hostCampaign.HostID = "host-2"
	res = EvaluateEligibility(hostCampaign, ctx)
	if res.Eligible || res.Reasons[0] != ReasonScopeMismatch {
		t.Fatalf("scope: %+v", res)
	}

	// Check-in outside validity.
	early := ctx
	early.CheckIn = date(2026, time.March, 1)
	res = EvaluateEligibility(c, early)
	if res.Eligible || res.Reasons[0] != ReasonValidityMismatch {
		t.Fatalf("validity: %+v", res)
	}

	// Minimum stay.
	minStay := c
	minStay.MinStayNights = 5
	res = EvaluateEligibility(minStay, ctx)
	if res.Eligible || res.Reasons[0] != ReasonMinStayNotMet {
		t.Fatalf("min stay: %+v", res)
	}

	// Minimum booking amount.
	minBooking := c
	minBooking.MinBookingAmount = mustToman(t, 10_000_000)
	res = EvaluateEligibility(minBooking, ctx)
	if res.Eligible || res.Reasons[0] != ReasonMinBookingNotMet {
		t.Fatalf("min booking: %+v", res)
	}
	exact := minBooking
	exact.MinBookingAmount = mustToman(t, 8_000_000)
	if res := EvaluateEligibility(exact, ctx); !res.Eligible {
		t.Fatalf("exact min booking must pass: %+v", res)
	}

	// Guest conditions.
	guests := c
	guests.MaxGuests = 4
	res = EvaluateEligibility(guests, ctx)
	if res.Eligible || res.Reasons[0] != ReasonGuestConditionNotMet {
		t.Fatalf("guests: %+v", res)
	}
	guestsMin := c
	guestsMin.MinGuests = 5
	if res := EvaluateEligibility(guestsMin, ctx); !res.Eligible {
		t.Fatalf("guest minimum: %+v", res)
	}

	// Event condition.
	nowruz := mustEvent(t)
	eventCampaign := c
	eventCampaign.EventCondition = "nowruz"
	noEvents := ctx
	res = EvaluateEligibility(eventCampaign, noEvents)
	if res.Eligible || res.Reasons[0] != ReasonEventConditionNotMet {
		t.Fatalf("event condition without index: %+v", res)
	}
	ix, err := event.BuildCalendarIndex([]event.Event{nowruz}, rangeOf(date(2026, time.March, 18), date(2026, time.March, 26)))
	if err != nil {
		t.Fatal(err)
	}
	withEvents := ctx
	withEvents.Events = ix
	if res := EvaluateEligibility(eventCampaign, withEvents); !res.Eligible {
		t.Fatalf("event condition with coverage: %+v", res)
	}
	ghost := eventCampaign
	ghost.EventCondition = "ghost"
	res = EvaluateEligibility(ghost, withEvents)
	if res.Eligible || res.Reasons[0] != ReasonEventConditionNotMet {
		t.Fatalf("event condition for unknown event: %+v", res)
	}

	// All failures are collected in fixed order.
	collector := c
	collector.Active = false
	collector.MinStayNights = 9
	collector.MaxGuests = 2
	collector.MinBookingAmount = mustToman(t, 99_000_000)
	res = EvaluateEligibility(collector, ctx)
	want := []discount.RejectionReason{
		ReasonCampaignInactive, ReasonMinStayNotMet, ReasonMinBookingNotMet, ReasonGuestConditionNotMet,
	}
	if len(res.Reasons) != len(want) {
		t.Fatalf("reasons = %v, want %v", res.Reasons, want)
	}
	for i := range want {
		if res.Reasons[i] != want[i] {
			t.Fatalf("reason %d = %s, want %s", i, res.Reasons[i], want[i])
		}
	}
}

func mustEvent(t *testing.T) event.Event {
	t.Helper()
	e, err := event.NewEvent("nowruz", "Nowruz 1405", event.EventNowruz,
		rangeOf(date(2026, time.March, 20), date(2026, time.March, 24)),
		event.Recurrence{Kind: event.RecurrenceNone}, true)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestDiscountCandidate(t *testing.T) {
	c := baseCampaign("c1")
	cand, err := c.DiscountCandidate()
	if err != nil {
		t.Fatal(err)
	}
	if cand.ID != "campaign:c1" {
		t.Fatalf("candidate id = %s", cand.ID)
	}
	if cand.Source != discount.SourceCampaign || cand.CampaignID != "c1" || !cand.CouponID.IsZero() {
		t.Fatalf("candidate refs: %+v", cand)
	}
	if cand.StackGroup != "platform_promo" || cand.Priority != 10 {
		t.Fatalf("candidate meta: %+v", cand)
	}
	if cand.Spec.Kind != discount.SpecPercentage || int64(cand.Spec.Percentage) != 1500 {
		t.Fatalf("candidate spec: %+v", cand.Spec)
	}
}

func TestValidateCampaignsRejectsDuplicates(t *testing.T) {
	a := baseCampaign("dup")
	b := baseCampaign("dup")
	if err := ValidateCampaigns([]Campaign{a, b}); err == nil {
		t.Fatal("duplicate ids must be rejected")
	}
	if err := ValidateCampaigns([]Campaign{a}); err != nil {
		t.Fatalf("single campaign: %v", err)
	}
}
