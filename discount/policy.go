package discount

import (
	"github.com/skryldev/pricing-engine"
	"github.com/skryldev/pricing-engine/money"
)

// WinnerRule selects the winner of a stack group when multiple discounts are
// permitted. Sub-tiebreaks are documented, deterministic and explicit - they
// are policy, never implicit ordering.
type WinnerRule string

const (
	// WinnerHighestPriority: highest priority first; ties broken by larger
	// nominal discount, then by smallest candidate ID.
	WinnerHighestPriority WinnerRule = "HIGHEST_PRIORITY"
	// WinnerLargestDiscount: largest nominal discount first; ties broken by
	// higher priority, then by smallest candidate ID.
	WinnerLargestDiscount WinnerRule = "LARGEST_DISCOUNT"
)

// Valid reports whether the winner rule is defined.
func (r WinnerRule) Valid() bool {
	switch r {
	case WinnerHighestPriority, WinnerLargestDiscount:
		return true
	default:
		return false
	}
}

// StackGroupRule declares one stacking group.
type StackGroupRule struct {
	// Name is the group key referenced by candidates.
	Name string `json:"name"`
	// AllowMultiple permits all candidates of the group to apply together
	// (ordered by priority desc, then candidate ID asc). When false exactly
	// one winner is selected per group.
	AllowMultiple bool `json:"allow_multiple"`
	// WinnerRule selects the winner when AllowMultiple is false.
	WinnerRule WinnerRule `json:"winner_rule"`
}

// StackGroupPair declares that two groups may combine. Pairs are unordered
// and normalized (A <= B); self-pairs are meaningless and rejected.
type StackGroupPair struct {
	A string `json:"a"`
	B string `json:"b"`
}

// SponsorshipMode selects how applied discounts are attributed to sponsors.
type SponsorshipMode string

const (
	// SponsorPaysOwn attributes every discount to its own sponsor (default).
	SponsorPaysOwn SponsorshipMode = "SPONSOR_PAYS_OWN"
	// PlatformPaysAll attributes the whole discount volume to the platform
	// (e.g. when the platform reimburses hosts).
	PlatformPaysAll SponsorshipMode = "PLATFORM_PAYS_ALL"
)

// Valid reports whether the sponsorship mode is defined.
func (m SponsorshipMode) Valid() bool {
	switch m {
	case SponsorPaysOwn, PlatformPaysAll:
		return true
	default:
		return false
	}
}

// PlatformDiscountPolicy is the central, explicit stacking policy. It is a
// value object: policies are validated on construction paths and re-validated
// defensively by the resolver.
//
// Defaults when you need a conservative starting point: NewDefaultPolicy.
type PlatformDiscountPolicy struct {
	// Version is reported verbatim in every quote for auditability.
	Version string `json:"version"`
	// Groups declares the known stack groups in processing order. The order
	// is meaningful: it is the order in which groups consume the discount
	// budget. Candidates in unknown groups are rejected (never guessed).
	Groups []StackGroupRule `json:"groups"`
	// AllowedPairs declares which groups may combine (unordered pairs).
	// Groups without an explicit pair never combine.
	AllowedPairs []StackGroupPair `json:"allowed_pairs,omitempty"`
	// HasAggregateLimit enables AggregateLimit.
	HasAggregateLimit bool `json:"has_aggregate_limit"`
	// AggregateLimit caps the total discount as a percentage of the
	// discountable base. A limit of 0% disables all discounts.
	AggregateLimit money.Percent `json:"aggregate_limit,omitempty"`
	// MinPayable is the floor of the final payable amount (>= 0).
	MinPayable money.Money `json:"min_payable"`
	// Rounding is the deterministic rounding policy for percentage math.
	Rounding money.Rounding `json:"rounding"`
	// Sponsorship selects sponsor attribution.
	Sponsorship SponsorshipMode `json:"sponsorship"`
}

// NewDefaultPolicy returns the conservative documented default: one group,
// single winner by priority, no combinations, no aggregate limit, zero
// floor, half-up rounding, sponsor-pays-own attribution.
func NewDefaultPolicy() PlatformDiscountPolicy {
	return PlatformDiscountPolicy{
		Version:      "default-v1",
		Groups:       []StackGroupRule{{Name: "default", AllowMultiple: false, WinnerRule: WinnerHighestPriority}},
		AllowedPairs: nil,
		Rounding:     money.RoundingHalfUp,
		Sponsorship:  SponsorPaysOwn,
	}
}

// Validate enforces all policy invariants.
func (p PlatformDiscountPolicy) Validate() error {
	if err := pricing.ValidateLabel("discount policy version", p.Version, 64); err != nil {
		return err
	}
	if len(p.Groups) == 0 {
		return pricing.NewValidationError("policy_groups_required",
			"the discount policy must declare at least one stack group")
	}
	known := make(map[string]struct{}, len(p.Groups))
	for _, g := range p.Groups {
		if err := pricing.ValidateToken("stack group name", g.Name, 1, 64); err != nil {
			return err
		}
		if _, dup := known[g.Name]; dup {
			return pricing.NewValidationError("policy_group_duplicate",
				"stack group %q is declared twice", g.Name)
		}
		known[g.Name] = struct{}{}
		if !g.WinnerRule.Valid() {
			return pricing.NewValidationError("policy_winner_rule_invalid",
				"stack group %q has an undefined winner rule %q", g.Name, g.WinnerRule)
		}
	}
	seenPair := make(map[StackGroupPair]struct{}, len(p.AllowedPairs))
	for _, pair := range p.AllowedPairs {
		a, b := pair.A, pair.B
		if a > b {
			a, b = b, a
		}
		if a == b {
			return pricing.NewValidationError("policy_pair_self",
				"stack group %q cannot be paired with itself; use allow_multiple instead", a)
		}
		for _, side := range []string{a, b} {
			if _, ok := known[side]; !ok {
				return pricing.NewValidationError("policy_pair_unknown_group",
					"stack group pair references undeclared group %q", side)
			}
		}
		norm := StackGroupPair{A: a, B: b}
		if _, dup := seenPair[norm]; dup {
			return pricing.NewValidationError("policy_pair_duplicate",
				"stack group pair %q/%q is declared twice", a, b)
		}
		seenPair[norm] = struct{}{}
	}
	if p.HasAggregateLimit {
		if err := p.AggregateLimit.Validate(); err != nil {
			return err
		}
	}
	if p.MinPayable.Amount() < 0 {
		return pricing.NewValidationError("policy_min_payable_negative",
			"min payable must not be negative")
	}
	if p.MinPayable.IsPositive() && p.MinPayable.Currency() == "" {
		return pricing.NewValidationError("policy_min_payable_currency",
			"min payable must carry a currency when positive")
	}
	if !p.Rounding.Valid() {
		return pricing.NewValidationError("policy_rounding_invalid",
			"rounding policy %d is not defined", int(p.Rounding))
	}
	if !p.Sponsorship.Valid() {
		return pricing.NewValidationError("policy_sponsorship_invalid",
			"sponsorship mode %q is not defined", p.Sponsorship)
	}
	return nil
}

// GroupOrder returns the declared group names in processing order.
func (p PlatformDiscountPolicy) GroupOrder() []string {
	out := make([]string, 0, len(p.Groups))
	for _, g := range p.Groups {
		out = append(out, g.Name)
	}
	return out
}

// GroupRule returns the rule of a declared group.
func (p PlatformDiscountPolicy) GroupRule(name string) (StackGroupRule, bool) {
	for _, g := range p.Groups {
		if g.Name == name {
			return g, true
		}
	}
	return StackGroupRule{}, false
}

// PairAllowed reports whether two groups may combine (order-independent).
func (p PlatformDiscountPolicy) PairAllowed(a, b string) bool {
	if a > b {
		a, b = b, a
	}
	for _, pair := range p.AllowedPairs {
		x, y := pair.A, pair.B
		if x > y {
			x, y = y, x
		}
		if x == a && y == b {
			return true
		}
	}
	return false
}

// aggregateMaxAmount computes the aggregate discount ceiling for base.
func (p PlatformDiscountPolicy) aggregateMaxAmount(base money.Money) (money.Money, bool, error) {
	if !p.HasAggregateLimit {
		return money.Money{}, false, nil
	}
	max, err := p.AggregateLimit.ApplyTo(base, p.Rounding)
	if err != nil {
		return money.Money{}, false, err
	}
	return max, true, nil
}
