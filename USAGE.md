# Using the Pricing & Promotion Engine — The Complete Guide

This is the task-oriented **how-to** documentation for the
`github.com/skryldev/pricing-engine` module. It walks through every stage of
real usage — from money arithmetic to booking-time integration — with
compile-verified snippets. Everything shown here is executed by the
runnable companion program:

```bash
go run ./examples/usage      # mirrors sections 3-13 of this guide
go run ./examples/quote      # compact end-to-end demo
```

For the architectural overview, design rationale and quality-gate results,
read the top-level [README](../README.md). This guide assumes Go 1.24+ and
zero external dependencies (the module uses only the standard library).

---

## Contents

1. [Mental model and division of responsibility](#1-mental-model-and-division-of-responsibility)
2. [Installation and module layout](#2-installation-and-module-layout)
3. [Core value types](#3-core-value-types)
4. [Platform policies (configure once)](#4-platform-policies-configure-once)
5. [Tariffs: definition, lifecycle and conflicts](#5-tariffs-definition-lifecycle-and-conflicts)
6. [Events](#6-events)
7. [Campaigns](#7-campaigns)
8. [Coupons](#8-coupons)
9. [Producing a quote](#9-producing-a-quote)
10. [Reading the quote](#10-reading-the-quote)
11. [From quote to booking: the Application Layer contract](#11-from-quote-to-booking-the-application-layer-contract)
12. [Recipes](#12-recipes)
13. [Error handling reference](#13-error-handling-reference)
14. [Determinism and purity guarantees](#14-determinism-and-purity-guarantees)
15. [Testing your integration](#15-testing-your-integration)
16. [Integration checklist](#16-integration-checklist)
17. [FAQ and gotchas](#17-faq-and-gotchas)
18. [API quick reference](#18-api-quick-reference)

---

## 1. Mental model and division of responsibility

The engine is a **pure domain library**. There is exactly one entry point
that produces prices and many entry points that validate domain rules — but
there is no I/O anywhere:

```
your repositories ──►  trusted snapshot  ──►  engine (pure functions)  ──►  quote / decisions
       (DB, auth)         (quote.Input)          (no clock, no I/O,            (explainable,
                                                  no randomness)                deterministic)
```

**You (the Application Layer) own everything with side effects:**

| Responsibility | Where it lives |
|---|---|
| Repositories, authorization, ownership data | your services |
| Building the trusted snapshot (`quote.Input`) | your services |
| Persisting tariffs/campaigns/coupons and their lifecycle | your services |
| **Validating writes** through the engine's pure validators | engine call inside your write path |
| Atomic coupon limit enforcement + redemption at booking time | your transaction |
| Bookings, payments, ledgers | your services |

**The engine owns the domain logic:** applicability, precedence, conflict
detection, eligibility, stacking, money math, and the explainable quote.

Two rules make the rest of this guide predictable:

1. **All input is a snapshot.** You load data under authorization, hand it to
   the engine, and the engine treats it as read-only. It never mutates your
   slices and never fetches anything.
2. **A quote is a calculation, not a promise.** Conditions can change and
   quotas can be consumed between quoting and booking; revalidate atomically
   when the booking is created (section 11).

---

## 2. Installation and module layout

```bash
# as a dependency of your monolith
go get github.com/skryldev/pricing-engine

# or vendored into a monorepo: replace the module path in go.mod, e.g.
#   require github.com/yourorg/pricing-engine v0.0.0
# and update the import prefix in one commit; nothing else couples to it.
```

```go
import (
    pricing   "github.com/skryldev/pricing-engine"
    "github.com/skryldev/pricing-engine/money"
    "github.com/skryldev/pricing-engine/tariff"
    "github.com/skryldev/pricing-engine/event"
    "github.com/skryldev/pricing-engine/campaign"
    "github.com/skryldev/pricing-engine/coupon"
    "github.com/skryldev/pricing-engine/discount"
    "github.com/skryldev/pricing-engine/policy"
    "github.com/skryldev/pricing-engine/quote"
)
```

(The root package is named `pricing` even though the directory is
`pricing-engine`, because Go package names cannot contain hyphens.)

```
pricing-engine/
├── pricing (root)   shared kernel: CalendarDate / DateRange / StayPeriod,
│                    typed IDs, Priority, typed errors
├── money/           Money, Currency, Percent, Rounding, Allocate
├── tariff/          nightly price rules, conflict detection, resolution
├── event/           calendar events with optional yearly recurrence
├── campaign/        marketing programs + host ownership validation
├── coupon/          redeemable codes + usage snapshots
├── discount/        stack groups, winner rules, budget resolution
├── policy/          platform pricing policy (weekend, bounds, stay limits)
├── quote/           quote.Input → quote.Calculate → quote.Quote
└── examples/        runnable demos (quote, usage)
```

---

## 3. Core value types

### 3.1 Money and percentages

All monetary values are `money.Money`: an exact `int64` amount tagged with a
currency, **never a float**. The canonical currency is TOMAN; the quote
pipeline rejects any other currency context. Rial is not an engine unit — no
Rial↔Toman conversion exists anywhere in the module.

```go
price, err := money.NewToman(2_500_000)          // (Money, error)
fee, err    := money.NewToman(300_000)
total, err  := price.Add(fee)                    // 2,800,000 TOMAN; currency- and overflow-checked

part, err   := money.MustPercent(1500).ApplyTo(total, money.RoundingHalfUp)
// 15% of 2,800,000 = 420,000 — exact 128-bit integer math, half-up rounding

overflowed, err := money.MustToman(money.MaxAmount).Times(10_000)
// error code "money_overflow": 10^19 exceeds int64; detected, never wrapped
```

Verified output (`go run ./examples/usage`, step 1):

```
2,500,000 + 300,000 = 2,800,000 TOMAN
15% of 2,800,000 TOMAN = 420,000 TOMAN
mixed-currency add rejected: currency_mismatch
overflow rejected: money_overflow
```

What you need to know:

- **Constructors reject bad data**: negative amounts (`negative_money`),
  values above `money.MaxAmount` = 10^15 (`amount_too_large`, a per-value
  sanity ceiling — aggregates of long stays may legitimately exceed it and
  remain exact `int64` values), and malformed currency codes
  (`invalid_currency`).
- **Currency mixing is always an error** (`currency_mismatch`); nothing is
  ever converted or rescaled.
- **`Sub` may return a negative intermediate value** (mathematically
  correct); domain-facing values (prices, discounts, totals) must pass
  `EnsureNonNegative`, which every engine-internal path already applies.
- **Percentages are basis points** (`money.Percent`, 10,000 bp = 100%,
  12.5% = 1,250 bp). `PercentFromRatio(n, d)` converts a ratio with exact
  half-up rounding. Rounding policies: `RoundingHalfUp` (default, zero
  value) and `RoundingHalfEven` (banker's rounding).
- **`money.Allocate(total, weights)`** splits a total across integer weights
  with the deterministic largest-remainder method; shares always sum exactly
  to `total`. The quote engine uses it for the informational per-night
  discount allocation.
- `Money` JSON round-trips as `{"amount": <int>, "currency": "TOMAN"}`.

### 3.2 Calendar dates, ranges and stays

Accommodation pricing is driven by **local property calendar dates**, not by
instants. `pricing.CalendarDate` is a pure civil-calendar value (proleptic
Gregorian, pure integer math), so daylight-saving transitions can never
corrupt night counts — "one day" is one calendar day, and no code path ever
adds 24 hours.

```go
checkIn, _  := pricing.NewCalendarDate(2026, time.June, 10)
checkOut, _ := pricing.NewCalendarDate(2026, time.June, 13)
stay, err   := pricing.NewStayPeriod(checkIn, checkOut)

stay.Nights()      // 3 — check-in inclusive, check-out exclusive (10, 11, 12)
nights, _ := stay.NightDates()   // [2026-06-10 2026-06-11 2026-06-12], ascending
```

Key semantics:

- **`StayPeriod`**: check-in inclusive, check-out exclusive; `CheckOut` must
  be strictly after `CheckIn` (`stay_period_order`). June 10 → June 13 is
  exactly three nights.
- **`DateRange`** is the inclusive window type used for tariff validity,
  event periods, campaign validity and coupon validity:
  `NewDateRange(from, to)`, `Contains`, `Overlaps`, `Intersection`, `Days`,
  `Dates` (enumeration is bounded by `pricing.MaxExpandDays` = 3,660 days).
- Convert an instant to its local date **at the boundary**:
  `pricing.DateFromTime(t.In(propTZ))`. The engine never consults an ambient
  timezone — the property timezone is an explicit quote-input field.
- `CalendarDate` JSON round-trips as `"YYYY-MM-DD"`.
- `AddDays`, `DaysBetween`, `Weekday`, `Compare`/`Before`/`After` are pure
  integer operations.

### 3.3 Typed identifiers, tokens and labels

Every identifier is a distinct domain type (`pricing.TariffID`,
`PropertyID`, `HostID`, `UserID`, `EventID`, `CampaignID`, `CouponID`) so
that IDs can never be cross-assigned by accident. The engine never generates
or reorders IDs, and never uses them to resolve conflicts (with the one
documented exception in section 5).

```go
tariffID, err := pricing.NewTariffID("prop-1-base")   // validates: non-empty,
                                                       // UTF-8, <=256 bytes,
                                                       // no whitespace/control chars
```

Two more shared validators are used across packages and are handy on your
own write paths:

- `pricing.ValidateToken(field, value, minLen, maxLen)` — machine-readable
  tokens (`[A-Za-z0-9_.:-]`): stack group names, coupon codes, quote IDs.
- `pricing.ValidateLabel(field, value, maxLen)` — human-readable names.

`pricing.Priority` is the numeric tiebreaker used **only** between rules
that already share the same precedence class and specificity (section 5).

### 3.4 Errors

Every error produced by the engine is a `*pricing.Error` with a stable
machine-readable `Code` and a coarse `Kind`:

| Kind | Meaning | Typical reaction |
|---|---|---|
| `pricing.KindValidation` | invalid input or violated invariant | fix the data; never retry |
| `pricing.KindConflict` | tariff rule-set conflict | resolve the data; see section 5 |
| `pricing.KindPolicy` | explicit platform policy violated | operator decision needed |
| `pricing.KindArithmetic` | overflow, currency mismatch, invalid money | never retry |
| `pricing.KindAmbiguous` | undecidable tie (data defect) | resolve via conflict validation |

```go
q, err := quote.Calculate(in)
if err != nil {
    switch {
    case pricing.IsKind(err, pricing.KindValidation):
        // malformed snapshot — do not retry
    case pricing.IsKind(err, pricing.KindAmbiguous):
        // data defect: fix via tariff conflict validation (section 5)
    }
    code, _ := pricing.ErrorCode(err)     // e.g. "no_applicable_tariff"
    var conflict *tariff.ConflictSetError // errors.As works on concrete types
    if errors.As(err, &conflict) { /* inspect conflict.Conflicts */ }
}
```

Match on codes and kinds, never on message text. The full code reference is
section 13.

---

## 4. Platform policies (configure once)

Two explicit policy snapshots drive every quote. Build them from your
configuration store, validate them, and version them — both versions appear
verbatim in every quote for auditability.

### 4.1 Pricing policy (`policy.PlatformPricingPolicy`)

```go
pricingPol := policy.NewDefaultPricingPolicy() // documented default:
                                               // weekend = Thursday+Friday nights,
                                               // no nightly bounds, max stay 365
pricingPol.Version = "pricing-2026-03"
pricingPol.MaxNightlyPrice = money.MustToman(4_000_000) // mandatory per-night cap
pricingPol.MinNightlyPrice = money.MustToman(300_000)   // mandatory per-night floor
pricingPol.MaxStayNights = 365                          // 1..3660
pricingPol.QuoteTTL = 30 * time.Minute                  // quote expiry metadata (0 = none)
if err := pricingPol.Validate(); err != nil { /* ... */ }
```

Field reference:

| Field | Meaning |
|---|---|
| `Version` | echoed in `Quote.PricingPolicyVersion` |
| `WeekendDays` | which **nights** count as weekend (used by `WEEKEND` tariffs and conflict detection). Default Thursday+Friday (Iranian market). Empty set is legal; duplicates rejected. |
| `MinNightlyPrice` / `MaxNightlyPrice` | mandatory per-night floor/cap applied to every resolved nightly price; every application is recorded as a `policy.Adjustment` in the quote (floor first, then cap) |
| `MaxStayNights` | quote horizon bound; longer stays fail with `stay_too_long` |
| `QuoteTTL` | when positive, `Quote.ExpiresAt = EvaluationTime + TTL`; zero time means "no expiration metadata" |

### 4.2 Discount policy (`discount.PlatformDiscountPolicy`)

The discount policy is the **single authority** on how discounts combine.
Nothing is ever guessed:

```go
discountPol := discount.NewDefaultPolicy() // conservative default:
                                           // one group "default", single winner by
                                           // priority, no combinations, no limits,
                                           // half-up rounding, sponsor-pays-own
discountPol.Version = "stacked-v1"
discountPol.Groups = []discount.StackGroupRule{   // DECLARED, ORDERED groups
    {Name: "platform_events", WinnerRule: discount.WinnerHighestPriority},
    {Name: "host_promo",      WinnerRule: discount.WinnerHighestPriority},
    {Name: "coupon",          WinnerRule: discount.WinnerHighestPriority},
}
discountPol.AllowedPairs = []discount.StackGroupPair{ // explicit combination matrix
    {A: "platform_events", B: "host_promo"},
    {A: "platform_events", B: "coupon"},
    {A: "host_promo",      B: "coupon"},
}
discountPol.HasAggregateLimit = true
discountPol.AggregateLimit = money.MustPercent(4000)  // total discount <= 40% of base
discountPol.MinPayable = money.MustToman(1_000_000)   // payable floor
if err := discountPol.Validate(); err != nil { /* ... */ }
```

Resolution rules (all deterministic, see `discount.ApplyDiscounts`):

1. Candidates in a group that is **not declared** are rejected
   (`STACK_GROUP_UNKNOWN`) — never assigned to a group by guesswork.
2. Groups are processed **in declared order**; each group consumes the
   discount budget in that order.
3. Within a group: `AllowMultiple` applies all candidates (ordered by
   priority desc, then candidate ID asc); otherwise the group's `WinnerRule`
   picks exactly one winner — `WinnerHighestPriority` (priority desc →
   larger nominal → smaller candidate ID) or `WinnerLargestDiscount`
   (nominal desc → priority desc → smaller candidate ID). Losers get
   `STACK_GROUP_OUTRANKED`.
4. A group applies only if it is **explicitly paired** with every
   already-applied group; otherwise the whole group is rejected
   (`STACK_GROUP_COMBINATION_FORBIDDEN`). Groups without a pair never
   combine.
5. `AggregateLimit` (when enabled) rejects an application that would push
   the applied total above N% of the base
   (`AGGREGATE_DISCOUNT_LIMIT_EXCEEDED`) — no silent partial application.
6. `MinPayable` caps each application to the remaining headroom above the
   floor; a fully blocked candidate is rejected
   (`MIN_PAYABLE_FLOOR_BREACH`). Partial application is recorded as
   nominal vs. effective amounts. A base **below** the floor is a policy
   error (`payable_floor_exceeds_base`).
7. Percentage discounts always compute against the **original pre-discount
   subtotal** (additive, never compounded); fixed amounts are
   currency-checked. A discount that computes to zero is rejected
   (`DISCOUNT_ZERO_VALUE`).
8. Sponsor attribution follows `Sponsorship`: `SponsorPaysOwn` (default) or
   `PlatformPaysAll` (the platform funds everything, e.g. when reimbursing
   hosts).

Policy validation rejects duplicate groups, self-pairs, duplicate or unknown
pairs, undefined winner rules, negative floors and invalid rounding — all
with stable codes (`policy_*`).

---

## 5. Tariffs: definition, lifecycle and conflicts

A tariff prices **one night** at a fixed amount, for a **scope**, under a
**condition**, within an inclusive **validity** window.

### 5.1 Defining a tariff

```go
from, err := pricing.NewCalendarDate(2026, time.March, 1)
to, err   := pricing.NewCalendarDate(2026, time.April, 30)
validity, err := pricing.NewDateRange(from, to)   // inclusive on both ends

baseTariff := tariff.Tariff{
    ID:    "prop-1-base",
    Name:  "Villa Base",
    Scope: tariff.Scope{Level: tariff.ScopeProperty, PropertyID: "prop-1", HostID: "host-1"},
    Condition: tariff.Condition{Kind: tariff.ConditionBase},
    Validity:     validity,
    NightlyPrice: money.MustToman(2_000_000),
    Active:       true,
}
if err := baseTariff.Validate(); err != nil { /* ... */ }
```

**Scopes** (`tariff.Scope`) — the ownership model, strictly validated:

| Level | Required / forbidden fields | Precedence class |
|---|---|---|
| `ScopePlatform` + `Mandatory: true` | targeting optional (global, or exactly one of `HostID`/`PropertyID`) | **4 — platform-mandatory** (hard constraint) |
| `ScopeProperty` | requires **both** `PropertyID` and owning `HostID` | 3 |
| `ScopeHost` | requires `HostID`; `PropertyID` forbidden | 2 |
| `ScopePlatform` (default) | targeting optional; both IDs together forbidden | 1 |

**Conditions** (`tariff.Condition`) — strict per-kind field rules; fields
that do not belong to the selected kind are validation errors
(`condition_field_mismatch`), never silently ignored:

| Kind | Field used | Matches |
|---|---|---|
| `ConditionBase` | — | every night in validity |
| `ConditionWeekday` | `Weekdays` (non-empty, duplicate-free) | those weekdays |
| `ConditionWeekend` | — | the policy's `WeekendDays` |
| `ConditionDateRange` | `DateRange` | nights inside the range (seasonal tariffs are date-range tariffs with a seasonal name) |
| `ConditionSpecificDate` | `SpecificDate` | exactly that date |
| `ConditionEvent` | `EventIDs` | nights covered by any referenced **active** event |

The one additional, explicitly supported stay-level condition is
`MinStayNights` (0 = none): the tariff only prices stays of at least that
many nights.

### 5.2 The precedence model (how one night picks its winner)

Every night is priced by exactly one tariff, chosen by this lexicographic
key (exported as `tariff.Precedence`, fully explained per night):

1. **Class** — platform-mandatory (4) > property (3) > host (2) >
   platform-default (1). **Priorities are never compared across classes.**
2. **Scope specificity** within the class — property-targeted (3) >
   host-targeted (2) > global (1).
3. **Condition specificity** — specific date (60) > event (50) > date range
   (40) > weekend (30) > weekday (20) > base (10).
4. **`Priority`** — only after class and both specificities tie.
5. **Remaining ties** — identical prices are resolved by the documented
   smallest-ID tiebreak (no business ambiguity: the price is the same either
   way, and the trace marks it `TIED_EQUAL_PRICE_LOST`); ties with
   **different prices are an error** (`tariff_resolution_ambiguous`) — that
   is a data defect which conflict validation exists to prevent.

### 5.3 Write-path conflict validation

The domain rule: **two rules that can price the same property and local
night with equivalent precedence and incompatible prices conflict.**
Different classes/specificities/priorities resolve deterministically (no
conflict); equal precedence with identical prices is harmless shadowing (no
conflict); equal precedence with different prices and at least one shared
night is a conflict.

```go
weekendTariff := tariff.Tariff{
    ID:    "host-1-weekend",
    Scope: tariff.Scope{Level: tariff.ScopeHost, HostID: "host-1"},
    Condition: tariff.Condition{Kind: tariff.ConditionWeekend},
    Validity:     validity,
    NightlyPrice: money.MustToman(2_800_000),
    Active:       true,
}
// CREATE: candidate + active siblings must be conflict-free
conflicts, err := tariff.ValidateNewTariff(weekendTariff, activeSiblings, pricingPol.WeekendDays, events)

// UPDATE: any applicability/resolution field change revalidates the set
conflicts, err = tariff.ValidateTariffChange(changed, currentSet, pricingPol.WeekendDays, events)

// ACTIVATE / periodic audit: validate a whole set (inactive rules excluded)
conflicts, err = tariff.ValidateRuleSet(allRules, pricingPol.WeekendDays, events)

if errors.Is(err, tariff.ErrConflictingTariffSet) {
    var setErr *tariff.ConflictSetError
    errors.As(err, &setErr)
    for _, c := range setErr.Conflicts {   // deterministically sorted by (A, B)
        log.Warn(c.Error())
        // c.A, c.B, c.Reason, c.Overlap, c.SampleNights (up to 5 sample nights)
    }
    return fmt.Errorf("tariff rejected: %w", err)
}
```

Verified behavior (step 4 of the usage demo): a host weekend tariff against
a property base tariff produces **zero** conflicts (different classes), while
an equal-precedence twin with a different price produces exactly one:

```
weekend tariff conflicts: 0
equal-precedence conflict detected: true errors.Is(ErrConflictingTariffSet): true
    pricing: [conflict/tariff_conflict] tariffs host-1-weekend and host-1-weekend-b
    conflict (OVERLAPPING_APPLICABILITY_INCOMPATIBLE_PRICES) on 2026-03-01..2026-04-30
    with sample nights [2026-03-05]
```

Rules that apply here:

- **Inactive tariffs may overlap freely**; they never participate in
  conflict detection. Activation revalidates the resulting active set —
  call `ValidateNewTariff` before flipping `Active` to true.
- Co-applicability is decided **exactly** (enumerated condition match sets,
  symbolic window intersections, event coverage windows); scope overlap is
  conservative when a platform rule's property↔host relation cannot be
  proven from the snapshot (reporting a conflict is safer than allowing one
  silently).
- A property-test in `tariff` verifies the decision against brute-force
  night-by-night enumeration over thousands of random pairs, and the fuzz
  target `FuzzDetectConflicts` runs continuously.
- **Nothing is resolved by input order, insertion order, map iteration
  order, randomness, or raw ID ordering** — the ID tiebreak exists only for
  fully-tied identical prices where every choice is equivalent.

### 5.4 Standalone resolution (when you need only nightly prices)

```go
nights, err := tariff.ResolveStay(tariff.StayInput{
    PropertyID:  "prop-1",
    HostID:      "host-1",
    Stay:        stay,
    Tariffs:     []tariff.Tariff{baseTariff, weekendTariff, nowruzTariff},
    Events:      events,             // active event snapshot
    WeekendDays: pricingPol.WeekendDays,
})
// nights[i].NightlyPrice, nights[i].TariffID, nights[i].TariffName,
// nights[i].Explanation (winner precedence + every candidate traced, sorted by ID)
```

A night without any applicable tariff fails loudly (`no_applicable_tariff`) —
always keep a `BASE` tariff covering each property's validity horizon.

---

## 6. Events

An `event.Event` is **calendar context, never a price or a discount**.
Tariffs and campaigns reference events by ID and evaluate coverage against
the snapshot you supply.

```go
// A fixed window: exactly these dates (e.g. one year's Nowruz; the Persian
// calendar equinox date differs per year, so supply concrete Gregorian windows).
nowruz, err := event.NewEvent("nowruz-1405", "Nowruz 1405", event.EventNowruz,
    mustRange(mustDate(2026, time.March, 20), mustDate(2026, time.March, 24)),
    event.Recurrence{Kind: event.RecurrenceNone}, true)

// A yearly recurring window wrapping across New Year, bounded by Until.
winterSale, err := event.NewEvent("winter-sale", "Winter Sale", event.EventCustom,
    mustRange(mustDate(2026, time.December, 20), mustDate(2027, time.January, 5)),
    event.Recurrence{Kind: event.RecurrenceYearlyGregorian,
        HasUntil: true, Until: mustDate(2030, time.January, 5)}, true)

winterSale.AppliesOn(mustDate(2026, time.December, 31)) // true
winterSale.AppliesOn(mustDate(2027, time.January, 5))   // true
winterSale.AppliesOn(mustDate(2027, time.February, 1))  // false
```

Event types are metadata (`NOWRUZ`, `YALDA`, `NATIONAL_HOLIDAY`, `SEASONAL`,
`SPECIAL_DATE`, `CUSTOM`). Recurrence rules:

- `RecurrenceNone` — the period applies literally, once.
- `RecurrenceYearlyGregorian` — the period's month/day span repeats every
  year, wrapping across New Year when the period does; optionally bounded by
  `Until`. **A February 29 anchor simply does not occur in non-leap years** —
  it is never silently remapped to February 28.

Coverage lookup used by the quote engine:

```go
index, err := event.BuildCalendarIndex(events, stayHorizon) // active events only
index.EventsOn(night)        // sorted event IDs covering that night
index.Covers(eventID, night) // point query
index.ActiveEventIDs()       // sorted; becomes Quote.RelevantEventIDs
```

Integrity rules: duplicate event IDs are rejected (`duplicate_event_id`),
and a tariff/campaign referencing an event **absent from the snapshot** is a
validation error (`event_reference_missing`) — never a silent no-match.

---

## 7. Campaigns

A campaign is a marketing program that produces one discount candidate when
it is eligible.

### 7.1 Defining a campaign

```go
nowruzCampaign := campaign.Campaign{
    ID:       "nowruz15",
    Name:     "Nowruz 15%",
    Level:    campaign.LevelPlatform,        // PLATFORM | HOST | PROPERTY
    Priority: 20,                            // ranks within its stack group
    Validity: mustRange(mustDate(2026, time.March, 15), mustDate(2026, time.April, 5)),
    EventCondition: pricing.EventID("nowruz-1405"),   // stay must overlap the event
    MinBookingAmount: money.MustToman(5_000_000),     // pre-discount subtotal >= 5M
    MinStayNights: 0,                                 // optional minimum stay
    MinGuests: 0, MaxGuests: 0,                       // optional guest bounds
    Discount: discount.Spec{                          // the computation rule
        Kind:       discount.SpecPercentage,          // or SpecFixedAmount
        Percentage: money.MustPercent(1500),            // 15%
        HasMaxCap:  true, MaxCap: money.MustToman(1_500_000),
    },
    StackGroup: "platform_events",     // must be declared by the discount policy
    Sponsor:    discount.Sponsor{Kind: discount.SponsorPlatform},
    Usage:      campaign.UsageMetadata{MaxTotalRedemptions: 0}, // informational
    Active:     true,
}
if err := nowruzCampaign.Validate(); err != nil { /* ... */ }
```

Scope field rules mirror tariffs: `LevelPlatform` forbids host/property
targeting; `LevelHost` requires `HostID` and forbids `PropertyID`;
`LevelProperty` requires both. Validity is **check-in based** (the stay's
check-in must fall inside the window).

`discount.Spec` is shared by campaigns and coupons and is strictly
validated: a percentage spec must not carry a fixed amount and vice versa;
`HasMaxCap` requires a positive cap; fixed-amount caps may not exceed the
amount; every monetary field must be TOMAN (enforced at the quote boundary).

### 7.2 Host ownership restriction (never trust the frontend)

A host may only create campaigns for properties they own. The check is a
pure domain validation over a **trusted ownership snapshot** built by your
Application Layer from repositories/authorization:

```go
// Trusted data — never anything supplied by the client:
snap, err := campaign.NewOwnershipSnapshot("host-1",
    []pricing.PropertyID{"prop-1", "prop-2"})

hostCampaign := campaign.Campaign{
    ID: "host-spring", Level: campaign.LevelHost, HostID: "host-1",
    // ...
}
err = campaign.ValidateHostOwnership(hostCampaign, snap)  // nil = owned

foreign := hostCampaign
foreign.Level = campaign.LevelProperty
foreign.PropertyID = "prop-9"                              // not owned
err = campaign.ValidateHostOwnership(foreign, snap)
// errors.Is(err, campaign.ErrPropertyNotOwned) == true
```

Sentinels: `campaign.ErrNotHostScoped` (ownership validation invoked for a
platform campaign), `campaign.ErrHostMismatch` (campaign owner differs from
the snapshot host), `campaign.ErrPropertyNotOwned` (targeted property is not
in the ownership snapshot). Run this validation **before persisting** any
host- or property-scoped campaign.

### 7.3 Eligibility

The quote engine evaluates eligibility against the pre-discount subtotal
and the event coverage index; the standalone form is available for previews:

```go
result := campaign.EvaluateEligibility(nowruzCampaign, campaign.EligibilityContext{
    PropertyID: "prop-1", HostID: "host-1",
    CheckIn: stay.CheckIn, Nights: 5, TotalGuests: 6,
    BookingBase: subtotal,       // pre-discount
    Events: index,               // *event.CalendarIndex; nil makes event
                                 // conditions unmet — never silently satisfied
})
// result.Eligible, result.Reasons (ALL failed checks, fixed order):
// CAMPAIGN_INACTIVE, CAMPAIGN_SCOPE_MISMATCH, CAMPAIGN_CHECKIN_OUTSIDE_VALIDITY,
// CAMPAIGN_MIN_STAY_NOT_MET, CAMPAIGN_MIN_BOOKING_NOT_MET,
// CAMPAIGN_GUEST_CONDITION_NOT_MET, CAMPAIGN_EVENT_CONDITION_NOT_MET
```

`UsageMetadata` is **informational**: the engine never decrements, reserves
or enforces counters — quota enforcement is an atomic Application Layer
responsibility (section 11).

---

## 8. Coupons

### 8.1 Defining a coupon

```go
welcome, err := coupon.NewCoupon(coupon.Coupon{   // NewCoupon validates and
                                                  // normalizes assignment order
    ID:   "welcome10",
    Code: "WELCOME-10",            // strict token: 4-64 chars [A-Za-z0-9_.:-]
    Assignment: coupon.Assignment{Kind: coupon.AssignmentPublic},
    Validity:   mustRange(mustDate(2026, time.March, 1), mustDate(2026, time.April, 10)),
    HasStayWindow: false,          // optional check-in window constraint
    Discount: discount.Spec{
        Kind: discount.SpecPercentage, Percentage: money.MustPercent(1000),
        HasMaxCap: true, MaxCap: money.MustToman(800_000),
    },
    StackGroup: "coupon",
    Sponsor:    discount.Sponsor{Kind: discount.SponsorPlatform},
    CampaignRef: "",               // optional campaign association (informational)
    GlobalUsage:  coupon.UsageLimit{Kind: coupon.LimitFinite, Max: 1000},
    PerUserUsage: coupon.UsageLimit{Kind: coupon.LimitFinite, Max: 5},
    Active:       true,
})
```

Assignment kinds: `AssignmentPublic` (must not carry a user list) and
`AssignmentUserList` (requires a non-empty, duplicate-free user list; a
single-user coupon is a one-entry list). Usage limits are explicit two-state
values — `LimitUnlimited` or `LimitFinite{Max > 0}` — so a bare zero can
never be ambiguous.

### 8.2 Usage snapshots and eligibility

Usage is a **trusted observation** supplied by your Application Layer — the
engine reads it, never writes it:

```go
usage := coupon.UsageSnapshot{TotalUsed: 999, UsedByCustomer: 1} // per coupon

result := coupon.EvaluateEligibility(welcome, coupon.EligibilityContext{
    CustomerID: "customer-42",
    EvalDate:   mustDate(2026, time.March, 18), // property-local evaluation date
    CheckIn:    stay.CheckIn,
    BookingBase: subtotal,
    Usage:      usage,
})
// result.Reasons (fixed order, all failures):
// COUPON_INACTIVE, COUPON_OUTSIDE_VALIDITY, COUPON_STAY_WINDOW_MISMATCH,
// COUPON_MIN_BOOKING_NOT_MET, COUPON_NOT_ASSIGNED_TO_CUSTOMER,
// COUPON_GLOBAL_LIMIT_REACHED, COUPON_USER_LIMIT_REACHED
```

Verified behavior (usage demo, step 6): `TotalUsed: 999` of 1,000 is
eligible; `TotalUsed: 1000` yields `[COUPON_GLOBAL_LIMIT_REACHED]`.

**What the engine deliberately does not do:** decrement counters, reserve
quota, consume codes, persist redemptions, or guarantee availability after
evaluation. All of that is the booking-transaction's job (section 11).

The quote input requires **exactly one usage entry per supplied coupon**;
missing (`usage_entry_missing`), duplicate (`usage_entry_duplicate`) or
foreign (`usage_entry_foreign`) entries are validation errors — a missing
snapshot would otherwise silently overstate quota.

---

## 9. Producing a quote

`quote.Calculate(input) (Quote, error)` integrates everything. Build the
snapshot from trusted data (repositories + authorization), never from
frontend-supplied amounts:

```go
tehran, err := time.LoadLocation("Asia/Tehran") // explicit property timezone

input := quote.Input{
    QuoteID: "usage-demo-0001",                 // optional correlation token

    Property: quote.PropertySnapshot{
        PropertyID: "prop-1", HostID: "host-1",
        BaseGuests: 4,                          // included in the nightly price
        MaxGuests: 6,                           // capacity bound
        ExtraGuestFeePerNight: money.MustToman(300_000), // per extra guest / night
        AdditionalFees: []quote.AdditionalFee{
            {Kind: "cleaning", Name: "Cleaning Fee",
             Amount: money.MustToman(500_000), Mode: quote.FeePerStay},
            {Kind: "service", Name: "Service Charge",
             Amount: money.MustToman(100_000), Mode: quote.FeePerNight},
        },
    },
    Customer: quote.CustomerSnapshot{UserID: "customer-42"},

    Stay:   stay,                               // pricing.NewStayPeriod
    Guests: quote.GuestCounts{Adults: 4, Children: 2},

    Tariffs:   tariffs,      // all lifecycle states; inactive ones are traced
    Events:    events,       // active + inactive; inactive never cover
    Campaigns: campaigns,
    Coupons:   coupons,
    CouponUsage: []coupon.UsageEntry{           // bijection: exactly one per coupon
        {CouponID: "welcome10", Snapshot: coupon.UsageSnapshot{TotalUsed: 120, UsedByCustomer: 1}},
        {CouponID: "vip-50k",   Snapshot: coupon.UsageSnapshot{TotalUsed: 3, UsedByCustomer: 2}},
    },

    PricingPolicy:  pricingPol,
    DiscountPolicy: discountPol,
    EvaluationTime:   time.Date(2026, time.March, 18, 10, 0, 0, 0, tehran),
    PropertyTimezone: tehran,                    // nil is rejected
    Currency:         money.CurrencyToman,       // canonical only
}

q, err := quote.Calculate(input)
```

The pipeline (each stage deterministic and explainable):

1. **Deep input validation** — identities, stay shape, guest capacity,
   stay-length policy bound, per-class identifier uniqueness, coupon usage
   bijection, event-reference integrity, and a **canonical-Toman sweep over
   every monetary field** in the snapshot.
2. Build the event coverage index over the stay horizon.
3. Resolve the winning tariff for every night with full explanations.
4. Apply the nightly platform floor/cap with adjustment traces.
5. Add extra-guest charges and fees (per-night fees appear on each night;
   per-stay fees once).
6. Evaluate campaign and coupon eligibility against the pre-discount
   subtotal and usage snapshots; build candidates.
7. Resolve stacking under the discount policy.
8. Assemble totals, sponsorship, per-night discount allocation and expiry
   metadata.

Typical validation errors: `timezone_required`, `evaluation_time_required`,
`currency_not_canonical`, `money_not_toman`, `stay_too_long`,
`guests_exceed_capacity`, `usage_entry_missing`, `event_reference_missing`,
`duplicate_tariff_id`, `no_applicable_tariff`.

---

## 10. Reading the quote

`Quote` is a complete decision record. Every slice is deterministically
ordered; re-evaluating the same input returns a deeply identical quote.

```go
fmt.Printf("quote %s: %d nights, currency %s\n", q.QuoteID, q.Nights, q.Currency)

for _, n := range q.PerNight {                     // ascending by night
    fmt.Printf("%s %-16s price %s events %v night-total %s\n",
        n.Night, n.TariffID, n.NightlyPrice, n.EventIDs, n.NightTotal)
    for _, t := range n.Resolution.Considered {    // every candidate, sorted by ID
        fmt.Printf("  trace %-16s %s\n", t.TariffID, t.Status)
    }
}

fmt.Printf("base %s + extra guests %s + fees = subtotal %s\n",
    q.BasePrice, q.AdditionalGuestCharges, q.Subtotal)

for _, a := range q.AppliedDiscounts {             // application order (budget order)
    fmt.Printf("applied %-24s nominal %s effective %s sponsor %s\n",
        a.Candidate.ID, a.Nominal, a.Effective, a.Candidate.Sponsor.Kind)
}
for _, r := range q.RejectedDiscounts {            // sorted by candidate ID
    fmt.Printf("rejected %-24s %s (%s)\n", r.Candidate.ID, r.Reason, r.Detail)
}

fmt.Printf("sponsorship platform %s / host %s\n", q.Sponsorship.Platform, q.Sponsorship.Host)
fmt.Printf("total discount %s; payable %s\n", q.TotalDiscount, q.FinalPayable)
fmt.Printf("policies %s/%s, evaluated %s, expires %s\n",
    q.PricingPolicyVersion, q.DiscountPolicyVersion, q.EvaluatedAt, q.ExpiresAt)
for _, alloc := range q.NightlyDiscountAllocation { // informational, sums exactly
    fmt.Printf("allocation %s %s\n", alloc.Night, alloc.Amount)
}
```

Field reference (all verified against the demo output):

| Field | Content |
|---|---|
| `Currency` | always `TOMAN` |
| `Stay`, `Nights` | echoed stay and night count |
| `PerNight []NightBreakdown` | per night: winning `TariffID`/`TariffName`, pre-bound `ResolvedPrice`, `PolicyAdjustments` (floor/cap traces), post-bound `NightlyPrice`, `ExtraGuestCount`/`ExtraGuestFee`, per-night `Fees`, `NightTotal`, covering `EventIDs`, and `Resolution` (the full `tariff.Explanation`) |
| `SelectedTariffIDs` | unique, sorted winners |
| `RelevantEventIDs` | sorted active events covering at least one night |
| `BasePrice` | sum of nightly prices after policy bounds |
| `AdditionalGuestCharges` | sum of extra-guest fees |
| `OtherFees []FeeLine` | `Kind`/`Name`/`Mode`/`UnitAmount`/stay `Total` |
| `EligibleDiscounts` | candidates that passed eligibility, sorted by ID |
| `AppliedDiscounts` | applications in **application order** (meaningful: it explains how the aggregate limit and floor consumed the budget); each carries `Base`, `Nominal`, `Effective` |
| `RejectedDiscounts` | eligibility- and stacking-rejected candidates with safe reason codes; `Reason` is the first failed check, `Detail` lists all |
| `Sponsorship` | `SponsorSummary{Platform, Host}` split of the applied discounts |
| `Subtotal` | BasePrice + AdditionalGuestCharges + other fees (pre-discount) |
| `TotalDiscount` | sum of effective amounts |
| `FinalPayable` | Subtotal − TotalDiscount; always ≥ 0 and ≥ the policy floor |
| `PricingPolicyVersion`, `DiscountPolicyVersion` | echoed for auditability |
| `EvaluatedAt` | the explicit input instant (no hidden clock) |
| `ExpiresAt` | `EvaluatedAt + QuoteTTL` when the policy defines a TTL; zero time otherwise |
| `NightlyDiscountAllocation` | informational largest-remainder spread of the total discount across nights, proportional to nightly totals, **summing exactly** to `TotalDiscount`; nil when the total is zero |

Verified demo totals (usage demo, steps 8-9): base 16,000,000 + extra
guests 3,000,000 + cleaning 500,000 = subtotal 19,500,000; applied
campaign:nowruz15 −1,500,000 (capped), campaign:host-spring −400,000,
coupon:welcome10 −800,000 (capped), coupon:vip-50k rejected
`COUPON_USER_LIMIT_REACHED`; sponsorship platform 2,300,000 / host 400,000;
total discount 2,700,000; **payable 16,800,000**; policies
`pricing-2026-03`/`stacked-v1`; evaluated 2026-03-18T10:00:00+03:30, expires
2026-03-18T10:30:00+03:30.

---

## 11. From quote to booking: the Application Layer contract

A quote is a **calculation result, not a price guarantee**. Between quoting
and booking, tariffs can change, campaigns can expire and coupons can be
consumed by another order. When the customer confirms, run this inside **one
database transaction**:

```go
// 1. Rebuild the input snapshot from fresh data (not from the stale quote).
fresh, err := buildInput(bookingRequest)   // same construction as section 9
q, err := quote.Calculate(fresh)

// 2. Re-run the eligibility evaluations you care about (they are pure and cheap),
//    then ENFORCE the limits atomically — the engine never mutates counters:
//      UPDATE coupon_usage SET used = used + 1
//       WHERE coupon_id = $1 AND used < $2          -- global limit
//      UPDATE coupon_user_usage SET used = used + 1
//       WHERE coupon_id = $1 AND user_id = $2 AND used < $3  -- per-user limit
//    A zero row count means the quota was consumed concurrently: abort.

// 3. Persist the booking with the recomputed amounts (never amounts supplied
//    by the frontend), the policy versions, the evaluation timestamp and the
//    quote's ExpiresAt metadata.

// 4. Persist redemption records and ledger entries (sponsor split is in
//    q.Sponsorship: platform vs host funded amounts).
```

Checklist of Application Layer obligations:

- **Ownership and authorization** for every snapshot you build; ownership
  snapshots for campaign creation come from repositories, never from the
  request body.
- **Write-path validation**: tariffs through
  `tariff.ValidateNewTariff`/`ValidateTariffChange`, campaigns through
  `campaign.ValidateHostOwnership`, entities through their `Validate`.
- **Coupon redemption**: conditional updates as above; quote-time eligibility
  is necessary but not sufficient.
- **Never trust frontend monetary values**: the only client inputs are IDs,
  dates and guest counts; every amount is recomputed from your own data.
- **Quote storage**: keep the policy versions and `ExpiresAt` with the quote
  so expired quotes can be rejected or re-quoted.

---

## 12. Recipes

Copy-paste patterns for the most common pricing tasks. All are exercised by
`examples/usage` and `examples/quote`. The helpers `mustToman`, `mustDate`
and `mustRange` are the validated-constructor wrappers defined at the top
of `examples/usage/main.go` (in production code, handle the errors from
`NewToman` / `NewCalendarDate` / `NewDateRange` instead of panicking).

### R1. Weekend pricing (Iranian weekend: Thursday+Friday nights)

```go
tariff.Tariff{
    ID: "host-1-weekend", Scope: tariff.Scope{Level: tariff.ScopeHost, HostID: "host-1"},
    Condition:    tariff.Condition{Kind: tariff.ConditionWeekend}, // nights come from PricingPolicy.WeekendDays
    Validity:     validity,
    NightlyPrice: money.MustToman(2_800_000),
    Active:       true,
}
```

### R2. Seasonal pricing

```go
tariff.Tariff{
    // ...
    Condition: tariff.Condition{
        Kind:      tariff.ConditionDateRange,
        DateRange: mustRange(mustDate(2026, time.December, 1), mustDate(2027, time.March, 1)),
    },
    Name: "Winter Season", // seasonal labeling goes in the name
}
```

### R3. Holiday/event pricing

```go
tariff.Tariff{
    // ...
    Condition: tariff.Condition{
        Kind:     tariff.ConditionEvent,
        EventIDs: []pricing.EventID{"nowruz-1405"},
    },
    Priority: 5, // breaks ties only among equal class + specificities
}
```

### R4. Platform-mandatory price corridor (hard constraint)

```go
tariff.Tariff{
    Scope: tariff.Scope{Level: tariff.ScopePlatform, Mandatory: true}, // class 4: outranks everything
    Condition: tariff.Condition{Kind: tariff.ConditionBase},
    // ...
}
// or, as numeric bounds applied to every resolved nightly price:
pricingPol.MinNightlyPrice = money.MustToman(300_000)
pricingPol.MaxNightlyPrice = money.MustToman(4_000_000)
// every application appears in NightBreakdown.PolicyAdjustments
```

### R5. Minimum-stay pricing (long-stay discount as a tariff)

```go
tariff.Tariff{
    // ...
    Condition:     tariff.Condition{Kind: tariff.ConditionBase},
    MinStayNights: 3,   // applies only to stays of >= 3 nights; traced per stay
}
```

### R6. Extra guests and additional fees

```go
quote.PropertySnapshot{
    BaseGuests: 4, MaxGuests: 6,
    ExtraGuestFeePerNight: money.MustToman(300_000), // 2 extra guests = 600,000 per night
    AdditionalFees: []quote.AdditionalFee{
        {Kind: "cleaning", Name: "Cleaning Fee", Amount: money.MustToman(500_000), Mode: quote.FeePerStay},
        {Kind: "service",  Name: "Service Charge", Amount: money.MustToman(100_000), Mode: quote.FeePerNight},
    },
}
```

### R7. Host campaign with ownership validation (create path)

```go
snap, _ := campaign.NewOwnershipSnapshot("host-1", ownedPropertyIDs) // trusted
if err := campaign.ValidateHostOwnership(campaign, snap); err != nil {
    switch {
    case errors.Is(err, campaign.ErrNotHostScoped):     // platform campaign
    case errors.Is(err, campaign.ErrHostMismatch):      // wrong owner
    case errors.Is(err, campaign.ErrPropertyNotOwned):  // foreign property
    }
    return err // reject BEFORE persisting
}
```

### R8. Platform event campaign with a cap

```go
campaign.Campaign{
    Level: campaign.LevelPlatform,
    EventCondition: pricing.EventID("nowruz-1405"),
    MinBookingAmount: money.MustToman(5_000_000),
    Discount: discount.Spec{
        Kind: discount.SpecPercentage, Percentage: money.MustPercent(1500),
        HasMaxCap: true, MaxCap: money.MustToman(1_500_000),
    },
    StackGroup: "platform_events",
    Sponsor:    discount.Sponsor{Kind: discount.SponsorPlatform},
    Active:     true,
}
```

### R9. Public coupon with global + per-user limits

```go
coupon.Coupon{
    Code: "WELCOME-10",
    Assignment: coupon.Assignment{Kind: coupon.AssignmentPublic},
    GlobalUsage:  coupon.UsageLimit{Kind: coupon.LimitFinite, Max: 1000},
    PerUserUsage: coupon.UsageLimit{Kind: coupon.LimitFinite, Max: 5},
    // ...
}
```

### R10. Single-user coupon

```go
coupon.Coupon{
    Code: "VIP-50K",
    Assignment: coupon.Assignment{
        Kind: coupon.AssignmentUserList,             // one entry = single-user
        Users: []pricing.UserID{"customer-42"},
    },
    PerUserUsage: coupon.UsageLimit{Kind: coupon.LimitFinite, Max: 1},
    // ...
}
```

### R11. Campaign + coupon stacking (explicit combination matrix)

```go
discountPol.Groups = []discount.StackGroupRule{...}   // declare all groups
discountPol.AllowedPairs = []discount.StackGroupPair{
    {A: "platform_events", B: "host_promo"},
    {A: "platform_events", B: "coupon"},
    {A: "host_promo",      B: "coupon"},
}
// Without a pair the groups never combine: the second group's candidates
// are rejected with STACK_GROUP_COMBINATION_FORBIDDEN.
```

### R12. Aggregate cap and minimum payable floor

```go
discountPol.HasAggregateLimit = true
discountPol.AggregateLimit = money.MustPercent(4000) // skip, never partially apply
discountPol.MinPayable = money.MustToman(1_000_000)  // cap effective amounts to headroom
// A base below the floor is a policy error: payable_floor_exceeds_base.
```

### R13. Winner selection variants

```go
// per group:
discount.StackGroupRule{Name: "coupon", WinnerRule: discount.WinnerHighestPriority}
discount.StackGroupRule{Name: "coupon", WinnerRule: discount.WinnerLargestDiscount}
discount.StackGroupRule{Name: "flash", AllowMultiple: true} // all apply, ordered

// attribution:
discountPol.Sponsorship = discount.SponsorPaysOwn    // default
discountPol.Sponsorship = discount.PlatformPaysAll   // platform funds everything
```

### R14. Standalone discount resolution (replay/what-if)

```go
result, err := discount.ApplyDiscounts(subtotal, candidates, discountPol)
// result.Applications (order = budget consumption), result.Rejections,
// result.TotalDiscount, result.SponsorTotals, result.PayableAfterDiscount
```

### R15. Custom deterministic split (largest remainder)

```go
shares, err := money.Allocate(total, []int64{40, 40, 20}) // sums exactly to total
```

---

## 13. Error handling reference

### 13.1 Error kinds and navigation

```go
pricing.IsKind(err, pricing.KindValidation)    // category test
pricing.HasCode(err, "no_applicable_tariff")   // exact code test
code, ok := pricing.ErrorCode(err)             // extract code
errors.Is(err, sentinel)                       // sentinel prototypes:
                                               //   money.ErrOverflow, money.ErrCurrencyMismatch,
                                               //   money.ErrNegativeAmount, money.ErrInvalidPercent,
                                               //   tariff.ErrConflictingTariffSet, tariff.ErrNoApplicableTariff,
                                               //   tariff.ErrAmbiguousResolution,
                                               //   campaign.ErrHostMismatch, campaign.ErrPropertyNotOwned,
                                               //   campaign.ErrNotHostScoped
errors.As(err, &setErr)                        // concrete types: *tariff.ConflictSetError
```

### 13.2 Validation error codes (selected, stable)

| Area | Codes |
|---|---|
| IDs / tokens / labels | `id_required`, `id_too_long`, `id_invalid_chars`, `token_too_short`, `token_too_long`, `token_invalid_chars`, `label_required`, `label_control_chars` |
| Dates | `date_year_out_of_range`, `date_month_invalid`, `date_day_invalid`, `date_range_order`, `date_range_too_large`, `date_json_invalid`, `stay_period_order` |
| Money | `negative_money`, `amount_too_large`, `money_overflow`, `invalid_currency`, `currency_mismatch`, `invalid_percent`, `invalid_rounding`, `cannot_allocate`, `money_not_toman`, `currency_not_canonical` |
| Tariff | `scope_level_invalid`, `scope_property_required`, `scope_host_required`, `scope_mandatory_invalid`, `scope_ambiguous_target`, `condition_kind_invalid`, `condition_field_mismatch`, `condition_weekdays_required`, `condition_weekday_duplicate`, `min_stay_invalid`, `weekend_day_invalid`, `weekend_day_duplicate`, `duplicate_tariff_id`, `no_applicable_tariff`, `tariff_resolution_ambiguous`, `tariff_conflict`, `tariff_set_conflict` |
| Event | `event_type_invalid`, `recurrence_kind_invalid`, `duplicate_event_id`, `event_reference_missing` |
| Campaign | `campaign_level_invalid`, `campaign_scope_invalid`, `campaign_host_required`, `campaign_property_forbidden`, `guest_condition_invalid`, `guest_condition_order`, `usage_limit_negative`, `duplicate_campaign_id`, `campaign_not_host_scoped`, `campaign_host_mismatch`, `campaign_property_not_owned` |
| Coupon | `assignment_kind_invalid`, `assignment_users_forbidden`, `assignment_users_required`, `assignment_user_duplicate`, `usage_limit_kind_invalid`, `usage_limit_max_invalid`, `usage_snapshot_negative`, `usage_snapshot_inconsistent`, `duplicate_coupon_id`, `usage_entry_missing`, `usage_entry_duplicate`, `usage_entry_foreign` |
| Discount spec / policy | `spec_kind_invalid`, `spec_amount_forbidden`, `spec_amount_required`, `spec_cap_invalid`, `candidate_source_invalid`, `candidate_ref_invalid`, `sponsor_kind_invalid`, `sponsor_host_required`, `policy_groups_required`, `policy_group_duplicate`, `policy_winner_rule_invalid`, `policy_pair_self`, `policy_pair_unknown_group`, `policy_pair_duplicate`, `policy_min_payable_negative`, `policy_rounding_invalid`, `policy_sponsorship_invalid`, `payable_floor_exceeds_base`, `payable_floor_violation` |
| Quote input | `timezone_required`, `evaluation_time_required`, `base_guests_invalid`, `max_guests_invalid`, `guests_adults_required`, `guests_children_negative`, `guests_exceed_capacity`, `stay_too_long`, `fee_mode_invalid` |

### 13.3 Rejection reason codes (safe to surface to clients)

| Stage | Codes |
|---|---|
| Campaign eligibility | `CAMPAIGN_INACTIVE`, `CAMPAIGN_SCOPE_MISMATCH`, `CAMPAIGN_CHECKIN_OUTSIDE_VALIDITY`, `CAMPAIGN_MIN_STAY_NOT_MET`, `CAMPAIGN_MIN_BOOKING_NOT_MET`, `CAMPAIGN_GUEST_CONDITION_NOT_MET`, `CAMPAIGN_EVENT_CONDITION_NOT_MET` |
| Coupon eligibility | `COUPON_INACTIVE`, `COUPON_OUTSIDE_VALIDITY`, `COUPON_STAY_WINDOW_MISMATCH`, `COUPON_MIN_BOOKING_NOT_MET`, `COUPON_NOT_ASSIGNED_TO_CUSTOMER`, `COUPON_GLOBAL_LIMIT_REACHED`, `COUPON_USER_LIMIT_REACHED` |
| Discount stacking | `STACK_GROUP_UNKNOWN`, `STACK_GROUP_OUTRANKED`, `STACK_GROUP_COMBINATION_FORBIDDEN`, `AGGREGATE_DISCOUNT_LIMIT_EXCEEDED`, `MIN_PAYABLE_FLOOR_BREACH`, `DISCOUNT_ZERO_VALUE` |

### 13.4 Per-night trace statuses (`tariff.TraceStatus`)

`SELECTED`, `TIED_EQUAL_PRICE_LOST`, `ELIMINATED_LOWER_PRECEDENCE`,
`ELIMINATED_INACTIVE`, `ELIMINATED_SCOPE_MISMATCH`,
`ELIMINATED_OUTSIDE_VALIDITY`, `ELIMINATED_MIN_STAY`,
`ELIMINATED_CONDITION_MISMATCH`.

---

## 14. Determinism and purity guarantees

- **Same input → deeply identical quote.** Verified by re-evaluation and
  shuffled-input tests in every package (`go test ./...` runs them).
- **No input-order dependence**: tariffs, events, campaigns, coupons and
  candidates are processed in sorted or policy-declared order; every output
  slice is sorted by a documented key.
- **No map iteration order leaks** into results; maps are used only for O(1)
  lookups and never iterated for output.
- **No hidden time or randomness**: the engine contains no `time.Now` and no
  `math/rand`. `Input.EvaluationTime` is the only clock; `ExpiresAt` is pure
  arithmetic on it.
- **Inputs are never mutated** (asserted by a dedicated purity test).
- **Failures are deterministic too**: uncovered nights and ambiguous ties
  fail with the same typed errors on every run.
- **Money is exact**: int64 everywhere, 128-bit percentage products, no
  floats, overflow detected (`FuzzAddSubOracle` and `FuzzPercentOracle`
  verify against `math/big` oracles).

---

## 15. Testing your integration

The module ships with unit, determinism, property and fuzz tests. Run them
and extend the same patterns to your Application Layer:

```bash
go test ./...                  # unit + determinism + property tests (seed corpus included)
go test -race ./...            # race detector
go test -fuzz=FuzzQuoteInvariants -fuzztime=30s ./quote          # end-to-end invariants
go test -fuzz=FuzzApplyDiscountsInvariants -fuzztime=30s ./discount
go test -fuzz=FuzzDetectConflicts -fuzztime=30s ./tariff
go test -fuzz=FuzzCouponCodeValidation -fuzztime=30s ./coupon
go test -fuzz=FuzzAddSubOracle -fuzztime=30s ./money
go test -fuzz=FuzzPercentOracle -fuzztime=30s ./money
go test -fuzz=FuzzAllocateInvariants -fuzztime=30s ./money
go test -fuzz=FuzzCalendarDateArithmetic -fuzztime=30s .
```

Fuzz targets enforce the financial invariants on every input: payable ≥ 0,
discount ≤ subtotal, exact allocation sums, currency purity, and
determinism (repeated evaluation identical). Seed corpora run as part of
plain `go test`, so CI needs no extra configuration.

When you test your integration, the highest-value assertions are:

1. **Golden quotes**: snapshot a fully-enumerated `Quote` for a fixed input;
   any unintended behavior change becomes visible.
2. **Invariant tests** on quotes you produce: `FinalPayable >= 0`,
   `TotalDiscount <= Subtotal`, `NightlyDiscountAllocation` sums exactly to
   `TotalDiscount`.
3. **Write-path conflict tests**: constructing conflicting tariff pairs must
   yield `tariff.ErrConflictingTariffSet`.
4. **Ownership tests**: host campaigns for unowned properties must fail with
   `campaign.ErrPropertyNotOwned`.

---

## 16. Integration checklist

Before going to production with the engine, confirm every line:

- [ ] Module path replaced with your repository path (one commit; no other coupling).
- [ ] All entity writes pass the engine's validators (`Validate`,
      `ValidateNewTariff`/`ValidateTariffChange`, `ValidateHostOwnership`).
- [ ] Every property always has a covering `BASE` tariff (quotes fail loudly
      on uncovered nights).
- [ ] Both policies are stored, versioned and validated; policy versions are
      persisted with every quote.
- [ ] Coupon usage snapshots are read at quote time and limits are enforced
      with conditional updates at booking time (atomic).
- [ ] Ownership/authorization data comes from repositories, never from the
      request body.
- [ ] No frontend-supplied monetary value reaches the engine.
- [ ] `EvaluationTime` and `PropertyTimezone` are supplied explicitly on
      every quote.
- [ ] Quote storage keeps `EvaluatedAt`, `ExpiresAt` and policy versions.
- [ ] Rejections are surfaced by `Reason` code (safe, stable), never by
      error message text.

---

## 17. FAQ and gotchas

**Why did I get `no_applicable_tariff`?**
No active tariff matched a night of the stay. Keep a `ConditionBase` tariff
covering each property's validity horizon; the engine refuses to guess a
price.

**Why is my discount not applied while `EligibleDiscounts` contains it?**
Eligibility and stacking are different stages. Check
`RejectedDiscounts` for the stacking codes: `STACK_GROUP_OUTRANKED`
(another candidate won the group), `STACK_GROUP_COMBINATION_FORBIDDEN`
(its group is not paired with an applied group), `STACK_GROUP_UNKNOWN`
(the group is not declared in the discount policy), `DISCOUNT_ZERO_VALUE`,
`AGGREGATE_DISCOUNT_LIMIT_EXCEEDED`, `MIN_PAYABLE_FLOOR_BREACH`.

**Can two discounts in the same stack group apply together?**
Only if the group sets `AllowMultiple: true`. Otherwise the group's
`WinnerRule` selects exactly one winner.

**Why is a tariff with a lower priority winning a night?**
Priority is the *last* tiebreaker. Class (platform-mandatory > property >
host > platform-default), scope specificity and condition specificity all
outrank it — a property-scoped event tariff beats a host base tariff at any
priority.

**Are inactive tariffs included in conflict detection?**
No. Inactive rules may overlap freely; validation applies to the active set
(the candidate plus active siblings). Always revalidate when activating.

**Why does coupon validity use the evaluation date while campaign validity
uses check-in?**
Campaigns promote *stays* (check-in based); coupons are redeemed *now*
(evaluation date in the property timezone, so the same instant can be inside
validity in one timezone and outside in another). Coupons can additionally
constrain check-in via `StayWindow`.

**Can I use Rial?**
No. Toman is the only computing unit; there is no conversion anywhere. If
you display Rial somewhere, convert in your presentation layer only.

**Why does the engine reject my 0% campaign?**
0% is a valid `Percent` but computes to zero, and zero-value discounts are
rejected with `DISCOUNT_ZERO_VALUE` — a no-op discount is almost always a
configuration mistake. Deactivate the campaign instead.

**What happens on DST transitions?**
Nothing — by construction. Nights are civil calendar dates; night counts
never come from instant arithmetic, so a DST switch cannot change, skip or
duplicate a night.

**Why is `ExpiresAt` the zero time?**
The pricing policy has `QuoteTTL == 0` (no expiration metadata). Set a TTL
to get real expiry metadata.

**Can the engine reserve coupon quota?**
No — deliberately. Reservation without persistence is impossible to make
safe; the engine reports eligibility, and your booking transaction enforces
limits atomically (section 11).

**Is the engine safe for concurrent use?**
Yes. Every exported function is pure: no shared state, no globals, no
clocks. `go test -race ./...` passes; concurrent quoting of the same or
different inputs is safe.

---

## 18. API quick reference

### pricing (root)

| Symbol | Purpose |
|---|---|
| `CalendarDate`, `NewCalendarDate` | civil calendar date (JSON `"YYYY-MM-DD"`) |
| `DateRange`, `NewDateRange` | inclusive window; `Contains`, `Overlaps`, `Intersection`, `Dates` |
| `StayPeriod`, `NewStayPeriod` | check-in inclusive / check-out exclusive; `Nights`, `NightDates` |
| `DateFromTime(t)` | instant → local date of `t`'s location |
| `DaysBetween(a, b)` | ordinal difference |
| `TariffID`, `PropertyID`, `HostID`, `UserID`, `EventID`, `CampaignID`, `CouponID` | typed identifiers + `New*ID` validators |
| `Priority` | numeric tiebreaker within equal precedence |
| `Error`, `ErrorKind`, `New*Error` constructors | typed errors with stable codes |
| `IsKind`, `HasCode`, `ErrorCode` | error navigation helpers |
| `ValidateToken`, `ValidateLabel` | shared string validators |
| `MaxExpandDays` | enumeration bound (3,660 days) |

### money

| Symbol | Purpose |
|---|---|
| `Money`, `NewMoney`, `NewToman`, `MustToman`, `Zero` | exact int64 value object |
| `Add`, `Sub`, `Times`, `Compare`, `Min`, `Max` | overflow- and currency-checked arithmetic |
| `EnsureNonNegative(what)` | domain-value guard |
| `Currency`, `CurrencyToman` | currency tag; canonical unit |
| `Percent`, `NewPercent`, `MustPercent`, `PercentFromRatio` | basis-point percentages |
| `Percent.ApplyTo(m, rounding)` | exact percentage math |
| `Rounding` (`RoundingHalfUp` default, `RoundingHalfEven`) | deterministic rounding |
| `Allocate(total, weights)` | largest-remainder split, exact sum |
| `MaxAmount` | per-value sanity ceiling (10^15) |

### tariff

| Symbol | Purpose |
|---|---|
| `Tariff`, `Scope`, `Condition` | nightly price rule model |
| `Tariff.Validate` | full invariant check |
| `ValidateNewTariff`, `ValidateTariffChange`, `ValidateRuleSet` | write-path conflict validation |
| `DetectConflicts`, `DetectAllConflicts` | pure conflict detection |
| `Conflict`, `ConflictSetError`, `ErrConflictingTariffSet` | typed conflict results |
| `ResolveStay`, `StayInput`, `NightResolution` | per-night resolution + `Explanation` |
| `Precedence` | exported resolution key |

### event

| Symbol | Purpose |
|---|---|
| `Event`, `NewEvent` | calendar context (period + recurrence + active) |
| `Recurrence` (`RecurrenceNone`, `RecurrenceYearlyGregorian`) | explicit recurrence |
| `Event.AppliesOn(date)` | point coverage |
| `Event.Windows(horizon)`, `CoversWindow` | symbolic coverage windows |
| `BuildCalendarIndex`, `CalendarIndex` | deterministic per-date coverage lookup |
| `ValidateEvents`, `FilterActive` | snapshot helpers |

### campaign

| Symbol | Purpose |
|---|---|
| `Campaign`, `NewCampaign`, `Campaign.Validate` | program model |
| `OwnershipSnapshot`, `NewOwnershipSnapshot` | trusted ownership data |
| `ValidateHostOwnership` (+ `ErrNotHostScoped`, `ErrHostMismatch`, `ErrPropertyNotOwned`) | host write-path restriction |
| `EvaluateEligibility`, `EligibilityContext`, `EligibilityResult` | fixed-order eligibility |
| `Campaign.DiscountCandidate` | candidate construction (`campaign:<id>`) |
| `ValidateCampaigns` | snapshot validation (unique IDs) |

### coupon

| Symbol | Purpose |
|---|---|
| `Coupon`, `NewCoupon`, `Coupon.Validate` | redeemable definition |
| `Assignment` (`AssignmentPublic`, `AssignmentUserList`) | user eligibility |
| `UsageLimit` (`LimitUnlimited`, `LimitFinite`) | explicit caps |
| `UsageSnapshot`, `UsageEntry` | trusted usage observations |
| `EvaluateEligibility` | fixed-order eligibility |
| `Coupon.DiscountCandidate` | candidate construction (`coupon:<id>`) |
| `ValidateCoupons` | snapshot validation (unique IDs) |

### discount

| Symbol | Purpose |
|---|---|
| `Spec` (`SpecPercentage`, `SpecFixedAmount`, `MaxCap`) | shared computation rule |
| `Candidate`, `NewCandidateID` | discount offer with stack group + sponsor |
| `PlatformDiscountPolicy`, `NewDefaultPolicy` | stacking authority |
| `StackGroupRule`, `WinnerRule`, `StackGroupPair`, `SponsorshipMode` | policy knobs |
| `ApplyDiscounts(base, candidates, policy)` | deterministic resolution |
| `Result` (`Applications`, `Rejections`, `TotalDiscount`, `SponsorTotals`, `PayableAfterDiscount`) | outcome record |
| `RejectionReason` constants | safe rejection codes |

### policy

| Symbol | Purpose |
|---|---|
| `PlatformPricingPolicy`, `NewDefaultPricingPolicy` | weekend, bounds, stay limits, TTL |
| `ApplyNightlyBounds` | floor/cap application with `Adjustment` traces |
| `IsWeekendNight` | policy weekend test |

### quote

| Symbol | Purpose |
|---|---|
| `Input` | the complete trusted snapshot |
| `Input.Validate` | deep snapshot validation |
| `Calculate` | the end-to-end pipeline |
| `Quote`, `NightBreakdown`, `FeeLine`, `NightDiscountAllocation` | explainable output |
| `PropertySnapshot`, `CustomerSnapshot`, `GuestCounts`, `AdditionalFee` | snapshot building blocks |

---

*Every code snippet in this guide is exercised by `examples/usage/main.go`
and `examples/quote/main.go`; run them to see each documented behavior
produce the quoted output.*
