# Pricing & Promotion Engine (Go)

A standalone, production-oriented **domain engine for accommodation pricing and
promotions**: dynamic nightly pricing, tariff conflict detection, event and
seasonal pricing, campaigns, coupons, discount stacking, and fully explainable
price quotations — denominated in **Toman** with exact integer arithmetic.

The module is a **pure domain engine**, designed as the core of a Modular
Monolith's pricing bounded context. It contains no infrastructure: no
databases, no SQL, no Redis, no HTTP, no clocks, no randomness, no global
state. Every input is an explicit, caller-supplied snapshot; every output is
deterministic and explainable.

```
go 1.24+ · zero external dependencies · MIT licensed
```

---

## 1. Package overview

| Package    | Responsibility                                                                 |
|------------|--------------------------------------------------------------------------------|
| `pricing`  | Shared kernel: typed IDs, `CalendarDate`/`DateRange`/`StayPeriod`, typed errors |
| `money`    | `Money` value object, currency guards, overflow-safe arithmetic, `Percent`, rounding, deterministic allocation |
| `tariff`   | Nightly price rules, scope/condition model, pure conflict detection, deterministic per-night resolution with explanations |
| `event`    | Calendar events (Nowruz, Yalda, holidays…) with optional yearly recurrence; deterministic coverage index |
| `campaign` | Marketing programs, host-ownership validation, eligibility evaluation, candidate building |
| `coupon`   | Redeemable codes, assignment (public/user list), usage-limit snapshots, eligibility evaluation |
| `discount` | Discount candidates, platform stacking policy (StackGroups), winner selection, budget/floor/aggregate resolution |
| `policy`   | Platform pricing policy: weekend definition, nightly bounds, stay limits, quote TTL |
| `quote`    | End-to-end `quote.Calculate(input) (Quote, error)` with per-night and per-discount explanations |

Import path: `github.com/skryldev/pricing-engine` — replace the module path in
`go.mod` (and the import prefix) with your own in one commit; the code has no
other coupling to it.

---

## 2. Architectural boundaries (the contract)

**The engine does:**

- domain validation of every input snapshot,
- tariff applicability, precedence resolution, conflict detection,
- event calendar evaluation (including recurrence),
- campaign/coupon eligibility evaluation,
- discount stacking under the platform policy,
- nightly pricing, extra-guest charges, fee aggregation,
- full quotation with explainable breakdowns.

**The engine never:**

- connects to, queries, or persists anything (no SQL, no files, no network),
- reads the system clock or any RNG (all time comes from `Input.EvaluationTime`),
- decrements usage counters, reserves quota, consumes coupons, or redeems them,
- creates bookings, moves money, or writes ledgers,
- trusts or computes ownership/authorization on its own,
- uses floats for money, mutates its inputs, or depends on map iteration order.

**The Application Layer is responsible for** repositories, authorization and
ownership snapshots, constructing trusted input snapshots, persisting tariffs
and campaigns, activating/deactivating entities, atomic coupon usage-limit
enforcement and redemption during booking creation, bookings, payments,
ledgers, and transactional consistency.

A quote is a **calculation result, not a price guarantee**. Revalidate all
conditions atomically when creating the booking.

---

## 3. Installation

```bash
# In your monolith:
go get github.com/skryldev/pricing-engine

# Or vendored as a module of the monorepo:
#   edit go.mod: replace github.com/skryldev/pricing-engine => ./pricing-engine
```

```go
import (
    "github.com/skryldev/pricing-engine"
    "github.com/skryldev/pricing-engine/quote"
)
```

A runnable end-to-end demo lives in [`examples/quote`](examples/quote/main.go):

```bash
go run ./examples/quote
```

---

## 4. Currency and financial arithmetic (Toman)

- **Canonical currency: TOMAN.** `quote` rejects any other currency context
  and any non-Toman monetary field in the snapshot (`money_not_toman`).
  Rial is not an engine unit; **no Rial↔Toman conversion exists anywhere**.
- **All monetary values are `int64`.** Floats are never used for money, not
  even as intermediates.
- Percentage math uses **exact 128-bit integer products**
  (`math/bits.Mul64`) divided by 10,000 basis points — no float, no silent
  truncation.
- **Rounding policy** is explicit and pluggable: `money.RoundingHalfUp`
  (default, zero-value) or `money.RoundingHalfEven`. Half-up rounds exact
  `.5` ties away from zero (amounts are always non-negative).
- **Overflow and underflow are detected**, never wrapped around:
  `Add`, `Sub`, `Times` return typed errors (`money.ErrOverflow`);
  `MaxAmount` (10¹⁵ Toman) caps individual constructed values as a data-sanity
  ceiling — aggregates of long stays stay exact `int64` values.
- **Negative final amounts are impossible**: the discount resolver enforces
  the policy floor and the quote asserts `0 ≤ payable ≤ subtotal`.
- Zero values are well-defined (`money.Zero(cur)`); domain-facing values are
  validated with `EnsureNonNegative`.

```go
price, err := money.NewToman(2_500_000)
fee, _    := money.NewToman(300_000)
total, _  := price.Add(fee)                    // currency-checked
fifteen, _ := money.NewPercent(1500)           // 15.00% in basis points
part, _   := fifteen.ApplyTo(total, money.RoundingHalfUp) // exact
// errors.Is(err, money.ErrCurrencyMismatch) on mixed currencies.
```

---

## 5. Dates, times, and time zones

- **Check-in is inclusive, check-out is exclusive.** June 10 → June 13 is
  exactly **three nights** (nights of 10, 11, 12). The property's local
  calendar dates drive pricing — never instants.
- `pricing.CalendarDate` is a pure civil-calendar value (proleptic Gregorian,
  integer math). **Daylight-saving transitions cannot corrupt night counts**:
  date arithmetic never adds 24 hours; "one day" is one calendar day.
- Convert instants at the boundary: `pricing.DateFromTime(t.In(propTZ))`.
- **Property timezone is explicit** (`Input.PropertyTimezone`, nil is rejected)
  and the **evaluation time is explicit** (`Input.EvaluationTime`, zero is
  rejected). Coupon validity is checked against the property-local evaluation
  date, so the same instant can legitimately be inside validity in one
  timezone and outside in another.
- Tariff/effectivity ranges are inclusive `pricing.DateRange`s; stays are
  `pricing.StayPeriod` (exclusive check-out). Both are JSON-serializable
  ISO-8601 values.

---

## 6. Tariffs: scopes, conditions, precedence

A tariff prices one night at a fixed Toman amount within an inclusive
validity range, for a **scope** under a **condition**.

**Scopes** (`tariff.Scope`), with an explicit ownership model:

| Level | Targeting | Precedence class |
|---|---|---|
| `PLATFORM` + `Mandatory=true` | global / one host / one property | **4 — platform-mandatory** (hard constraint) |
| `PROPERTY` | one property (+ owning host) | **3** |
| `HOST` | all properties of one host | **2** |
| `PLATFORM` (default) | global / one host / one property | **1** |

**Conditions** (`tariff.Condition`): `BASE`, `WEEKDAY` (explicit weekdays),
`WEEKEND` (weekend definition comes from the platform pricing policy),
`DATE_RANGE` (seasonal tariffs are date-range tariffs with a seasonal label),
`SPECIFIC_DATE`, `EVENT` (nights covered by referenced active events).
Conditions are strict: fields that do not belong to the selected kind are
validation errors, never silently ignored. The one explicitly supported
additional condition is `MinStayNights`.

**Documented precedence model** (lexicographic, in order):

1. **Ownership/scope class** — platform-mandatory > property > host >
   platform-default. **Priorities are never compared across classes.**
2. **Scope specificity** within one class — property-targeted > host-targeted
   > global.
3. **Condition specificity** — specific date (60) > event (50) > date range
   (40) > weekend (30) > weekday (20) > base (10).
4. **Numeric priority** — only after class and specificities tie.
5. **Remaining ties** — tariffs with identical prices resolve by the
   documented smallest-ID tiebreak (no business ambiguity); ties with
   **different prices are an `ErrAmbiguousResolution` failure**, never an
   arbitrary pick.

Every night's resolution returns an `Explanation`: every candidate traced
(`SELECTED`, `ELIMINATED_*` with the losing precedence, `TIED_EQUAL_PRICE_LOST`)
and the winner's full precedence key. Output slices are sorted by tariff ID.

---

## 7. Conflict detection

`tariff.DetectAllConflicts(rules, weekendDays, events)` (and the write-path
helpers `ValidateNewTariff` / `ValidateTariffChange`) implement the domain
rule:

> Two rules that can price the same property and local stay date with
> **equivalent resolution precedence** and **incompatible prices** conflict.

- Different classes, specificities or priorities resolve deterministically —
  **no conflict**.
- Equal precedence with identical prices — no conflict (shadowing is
  harmless).
- Equal precedence with different prices and at least one shared night —
  `tariff.Conflict` with overlap window and up to five sample nights.
- Co-applicability is decided **exactly**: enumerable conditions (weekday,
  weekend, specific date, event samples) enumerate their complete match set
  within a window and test the other condition pointwise; non-enumerable
  pairs (date range × date range / event) are resolved symbolically through
  window intersections. A property test in `tariff` verifies the decision
  against brute-force enumeration over thousands of random pairs.
- **Inactive tariffs may overlap freely**; activation revalidates the whole
  resulting active set (`ValidateRuleSet`). Changing any applicability or
  resolution field (scope, condition, validity, priority, price, min-stay,
  active flag) revalidates through `ValidateTariffChange`.
- Scope overlap is conservative: platform rules whose property↔host relation
  cannot be proven from the snapshot are treated as potentially overlapping
  (reporting a conflict is safer than silently allowing one).
- Conflicts are typed (`Conflict` implements `error`; sets return
  `*ConflictSetError`, comparable via `errors.Is(err,
  tariff.ErrConflictingTariffSet)`), deterministically sorted, and carry
  diagnostic context. **Nothing is ever resolved by input order, insertion
  order, map order, randomness, or raw ID ordering.**

```go
conflicts, err := tariff.ValidateNewTariff(candidate, activeSiblings, weekend, events)
if errors.Is(err, tariff.ErrConflictingTariffSet) {
    for _, c := range conflicts { log.Warn(c.Error()) }
    return fmt.Errorf("tariff rejected: %w", err)
}
```

---

## 8. Events

An `event.Event` is **calendar context, not a price or a discount**. It has a
type (`NOWRUZ`, `YALDA`, `NATIONAL_HOLIDAY`, `SEASONAL`, `SPECIAL_DATE`,
`CUSTOM`), an inclusive `Period`, an active flag, and an optional
`Recurrence`:

- `RecurrenceNone` — applies exactly within the period.
- `RecurrenceYearlyGregorian` — the period's month/day window repeats every
  year (wrapping across New Year when the period does, e.g. Dec 20 → Jan 5),
  optionally bounded by `Until`. **February 29 anchors simply do not occur in
  non-leap years** — they are never silently remapped.

Coverage is exposed two ways: `BuildCalendarIndex(events, horizon)` builds a
deterministic per-date index over a stay horizon (used per night), and
`Windows`/`CoversWindow` compute symbolic window intersections for conflict
detection. Referencing an event that is not in the snapshot is a loud
validation error (`event_reference_missing`), never a silent no-match.
Inactive events never cover dates.

*Extension point:* exact equinox-based Nowruz (Persian calendar) — supply
concrete Gregorian windows per year until a Persian-calendar adapter is added.

---

## 9. Campaigns

A campaign is a marketing program producing discount candidates. Supported:
platform / host / property levels, priority, check-in-based validity, minimum
booking amount, minimum/maximum guest counts, event-based conditions, minimum
stay, percentage or fixed discounts with caps, sponsor attribution, stack
group assignment, usage-limit metadata (informational — enforcement is the
Application Layer's), and an active/inactive lifecycle.

**Host ownership restriction (pure domain validation):**

```go
snap, err := campaign.NewOwnershipSnapshot("host-1", ownedPropertyIDs) // trusted data
err = campaign.ValidateHostOwnership(hostCampaign, snap)
// errors.Is(err, campaign.ErrHostMismatch | ErrPropertyNotOwned | ErrNotHostScoped)
```

Ownership comes from repositories/authorization, **never from the frontend**.
Platform campaigns have no host owner and fail ownership validation
explicitly. Eligibility checks run in a fixed order and collect **all**
failures as safe reason codes (`CAMPAIGN_INACTIVE`,
`CAMPAIGN_SCOPE_MISMATCH`, `CAMPAIGN_CHECKIN_OUTSIDE_VALIDITY`,
`CAMPAIGN_MIN_STAY_NOT_MET`, `CAMPAIGN_MIN_BOOKING_NOT_MET`,
`CAMPAIGN_GUEST_CONDITION_NOT_MET`, `CAMPAIGN_EVENT_CONDITION_NOT_MET`).

---

## 10. Coupons

Coupons support public assignment, user-list assignment (a single-user coupon
is a one-element list), validity (evaluation-date based, in the property
timezone), optional stay windows, minimum booking amounts, fixed/percentage
discounts with caps, campaign association, sponsors, global and per-user
usage limits, and an active flag.

Usage is a **snapshot** supplied by the caller (`UsageSnapshot{TotalUsed,
UsedByCustomer}`); the engine checks quota availability **at evaluation time
only**. It never decrements, reserves, consumes, or persists anything, and
eligibility never guarantees quota afterwards — redeem atomically in the
booking transaction.

Usage snapshots are required: every supplied coupon needs exactly one entry
and foreign entries are rejected (`usage_entry_missing` / `usage_entry_foreign`
/ `usage_entry_duplicate`). Rejection codes are safe and stable
(`COUPON_INACTIVE`, `COUPON_OUTSIDE_VALIDITY`, `COUPON_STAY_WINDOW_MISMATCH`,
`COUPON_MIN_BOOKING_NOT_MET`, `COUPON_NOT_ASSIGNED_TO_CUSTOMER`,
`COUPON_GLOBAL_LIMIT_REACHED`, `COUPON_USER_LIMIT_REACHED`). Codes are strict
tokens: 4–64 chars of `[A-Za-z0-9_.:-]` (fuzz-tested).

---

## 11. Discounts and StackGroup policy

Campaigns and coupons produce `discount.Candidate`s. The central
`discount.PlatformDiscountPolicy` decides everything explicitly:

- **Groups** are declared in **processing order** (the order in which they
  consume the discount budget). Candidates in undeclared groups are rejected
  (`STACK_GROUP_UNKNOWN`) — never guessed.
- **Winner selection** per group: `WinnerHighestPriority` (priority desc →
  larger nominal → smaller ID) or `WinnerLargestDiscount` (nominal desc →
  priority desc → smaller ID); or `AllowMultiple` (all candidates, ordered).
- **Combination matrix**: groups combine only via explicit, normalized,
  unordered `AllowedPairs`; otherwise `STACK_GROUP_COMBINATION_FORBIDDEN`.
- **Aggregate limit**: total discount ≤ N% of the discountable base; excess
  applications are skipped (`AGGREGATE_DISCOUNT_LIMIT_EXCEEDED`), never
  partially applied.
- **Minimum payable floor**: each application may consume at most the
  headroom above the floor; when no headroom remains the candidate is
  rejected (`MIN_PAYABLE_FLOOR_BREACH`). Partial application is recorded as
  nominal vs. effective amounts. A base below the floor is a policy error.
- **Rounding** and **sponsorship attribution** (`SPONSOR_PAYS_OWN`,
  `PLATFORM_PAYS_ALL`) are policy fields.
- Percentage discounts always compute against the **original pre-discount
  subtotal** (additive semantics, no compounding); fixed discounts are
  currency-checked against the base. Zero-value discounts are rejected
  (`DISCOUNT_ZERO_VALUE`).

Policies are validated (`Validate`) — duplicate groups, self/duplicate/unknown
pairs, undefined winner rules, negative floors and invalid rounding are
rejected. `discount.NewDefaultPolicy()` is the conservative documented
default: one group, single winner, no combinations, no limits, half-up.

The result lists applications **in application order** (meaningful — it
explains budget consumption), all rejections sorted by candidate ID with
safe codes, exact totals, sponsor split, and the payable amount.

---

## 12. The Quote Engine

`quote.Calculate(input) (Quote, error)` integrates everything.

**Input** (`quote.Input`) — the complete snapshot: property (base/max guests,
extra-guest fee, additional fees), customer, `StayPeriod`, `GuestCounts`,
tariffs, events, campaigns, coupons, coupon usage snapshots, pricing policy,
discount policy, evaluation time, property timezone, and the currency context.
Monetary values supplied by untrusted frontends must never enter this
snapshot directly — the Application Layer constructs it from trusted data.

**Output** (`quote.Quote`) — everything a caller needs to explain the price:

- currency (always `TOMAN`), nights, per-night breakdown;
- `SelectedTariffIDs`, `RelevantEventIDs`;
- `BasePrice`, `AdditionalGuestCharges`, `OtherFees`;
- `EligibleDiscounts`, `AppliedDiscounts` (nominal/effective/base per item),
  `RejectedDiscounts` (safe reason codes) and `Sponsorship`;
- `Subtotal`, `TotalDiscount`, `FinalPayable`;
- both policy versions, `EvaluatedAt`, optional `ExpiresAt` (policy TTL);
- `NightlyDiscountAllocation` — informational, largest-remainder spread of
  the total discount across nights that **sums exactly** to `TotalDiscount`.

Each `NightBreakdown` carries the winning tariff, the pre-bound resolved
price, any floor/cap policy adjustments, extra-guest charges, per-night fees,
covering event IDs, and the full resolution trace. Every night and every
discount decision is independently explainable.

---

## 13. Worked example

The reference scenario (also runnable via `go run ./examples/quote`):
villa, stay 2026-03-21 → 2026-03-26 (5 nights, Sat–Wed), Nowruz event Mar
20–24, 6 guests (base 4 + 2 × 300,000/night), 500,000 cleaning:

```
Base price               16,000,000 TOMAN   (4 × 3,500,000 event nights + 2,000,000)
Additional guest charge   3,000,000 TOMAN   (2 extra × 300,000 × 5 nights)
Cleaning fee                500,000 TOMAN
Subtotal                 19,500,000 TOMAN

Nowruz 15% campaign      -1,500,000 TOMAN   (15% = 2,925,000, capped; platform)
Host spring bonus          -400,000 TOMAN   (fixed; host)
WELCOME-10 coupon          -800,000 TOMAN   (10% = 1,950,000, capped; platform)
Sponsorship: platform 2,300,000 / host 400,000
Total discount            -2,700,000 TOMAN   (within the 40% aggregate limit)

Final payable            16,800,000 TOMAN   (≥ the 1,000,000 policy floor)
```

With an error-free, fully-traced decision record for every night.

---

## 14. Error handling

All errors are typed (`pricing.Error` with `Kind` + stable `Code`); sentinel
prototypes make `errors.Is` work on rich instances; `errors.As` works on
concrete types (`tariff.ConflictSetError`).

```go
q, err := quote.Calculate(in)
if err != nil {
    switch {
    case pricing.IsKind(err, pricing.KindValidation):
        // malformed snapshot: do not retry
    case pricing.IsKind(err, pricing.KindAmbiguous):
        // data defect: resolve via tariff conflict validation
    case pricing.IsKind(err, pricing.KindPolicy):
        // platform policy violation (e.g. base below min payable)
    case pricing.IsKind(err, pricing.KindArithmetic):
        // overflow / currency mismatch
    }
    code, _ := pricing.ErrorCode(err) // stable machine-readable code
}
```

Codes are stable identifiers (`currency_mismatch`, `money_overflow`,
`tariff_resolution_ambiguous`, `no_applicable_tariff`, `event_reference_missing`,
`usage_entry_missing`, `money_not_toman`, …) — match on codes, not messages.

---

## 15. Determinism guarantees

- The same input always produces a **deeply identical** quote (verified by
  shuffled-input and re-evaluation tests in every package).
- No input order dependence: tariffs, events, campaigns, coupons and
  candidates are processed in sorted or policy-declared order; every output
  slice is sorted deterministically.
- No map iteration order leaks into results; maps are used only for O(1)
  lookups.
- No hidden time (`Input.EvaluationTime` is the only clock) and no hidden
  randomness; the engine contains no `time.Now` and no `math/rand`.
- Inputs are never mutated (asserted by a dedicated purity test).
- Failures are deterministic too: ambiguous ties and uncovered nights fail
  with typed errors on every run.

---

## 16. Testing

```bash
go test ./...              # unit + determinism + property tests
go test -race ./...        # race detector
go test -fuzz=FuzzQuoteInvariants -fuzztime=30s ./quote
```

- **Unit tests** for every package and domain behavior (validation matrices,
  conflicts, precedence, eligibility, stacking, floors, caps, sponsors).
- **Determinism tests** (input reordering, repeated evaluation).
- **Property tests** with fixed seeds: co-applies vs. brute force (4,000
  random pairs), quote invariants over hundreds of random snapshots, money
  oracle tests against `math/big`.
- **Fuzz targets**: `FuzzAddSubOracle`, `FuzzPercentOracle`,
  `FuzzAllocateInvariants` (money), `FuzzCouponCodeValidation` (coupon codes),
  `FuzzApplyDiscountsInvariants` (stacking), `FuzzQuoteInvariants`
  (end-to-end). Seed corpora run as part of `go test`; use `-fuzztime` for
  continuous fuzzing.

---

## 17. Integration guidance

1. **Load trusted data** in the Application Layer (repositories +
   authorization): tariffs, events, campaigns, coupons, usage counters.
2. **Construct the snapshot**: build `quote.Input`; ownership checks for
   host-created campaigns run *before* persistence via
   `campaign.ValidateHostOwnership`; tariff writes are validated via
   `tariff.ValidateNewTariff` / `ValidateTariffChange`.
3. **Quote** with `quote.Calculate`; persist or cache the quote together with
   its policy versions and `ExpiresAt` metadata.
4. **Book atomically**: in one transaction — revalidate conditions, enforce
   coupon usage limits, redeem coupons, decrement counters, create the
   booking, and record ledger entries. The engine's output explains the
   price; the application guarantees it.
5. **Never** pass frontend-supplied amounts into the engine; only IDs, dates,
   and platform-loaded data are caller inputs.

---

## 18. Known limitations and extension points

- **Gregorian events only**: exact Persian-calendar (equinox Nowruz, lunar
  dates) recurrence is an extension point — supply per-year Gregorian windows.
- **Campaign usage metadata is informational**; enforcement and redemption
  are Application Layer responsibilities (by design).
- **Fixed nightly pricing** is the supported price model; per-guest tiered
  or metered pricing would extend `Tariff` and the nightly pipeline.
- **Discountable base** includes all fees (subtotal) — splitting
  fee-exclusive discounts is a policy extension.
- **`MaxAmount` = 10¹⁵ Toman** is a sanity ceiling for single constructed
  values, not a currency limit; aggregates stay exact up to `int64`.
- **Weekend definition** defaults to Thursday+Friday nights (Iranian market)
  and is fully policy-configurable.
- Additional conditions on tariffs (e.g. early-bird windows) can be added as
  new `ConditionKind`s; specificity ranks are documented constants.
- Currency support beyond TOMAN is deliberately out of scope; `Money` is
  currency-agnostic but the quote pipeline enforces the canonical unit.

---

## 19. Module layout

```
pricing-engine/
├── go.mod                 module github.com/skryldev/pricing-engine (go 1.24)
├── README.md
├── LICENSE                MIT
├── doc.go                 package documentation
├── errors.go              typed errors, kinds, codes, sentinels
├── ids.go                 typed identifiers, tokens, labels, Priority
├── calendar.go            CalendarDate, DateRange, StayPeriod (civil math)
├── money/                 currency.go, money.go, arithmetic.go + tests/fuzz
├── tariff/                model.go, validation.go, conflict.go, resolver.go + tests
├── event/                 model.go, validation.go, evaluator.go + tests
├── campaign/              model.go, validation.go, eligibility.go, evaluator.go + tests
├── coupon/                model.go, eligibility.go, evaluator.go + tests/fuzz
├── discount/              model.go, policy.go, stacking.go, calculator.go + tests/fuzz
├── policy/                model.go, evaluator.go + tests
├── quote/                 input.go, output.go, breakdown.go, calculator.go + tests/fuzz
└── examples/quote/        runnable end-to-end demo
```

Quality gates: `gofmt`, `go vet ./...`, `go test ./...`, `go test -race ./...`,
and fuzz targets with seed corpora — all clean at the time of delivery.
