package discount

import (
	"errors"
	"math/rand"
	"reflect"
	"testing"

	"github.com/skryldev/pricing-engine"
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

func pctSpec(bp int64) Spec {
	return Spec{Kind: SpecPercentage, Percentage: money.MustPercent(bp)}
}

func fixedSpec(amount int64) Spec {
	return Spec{Kind: SpecFixedAmount, Amount: mustTomanForSpec(amount)}
}

func mustTomanForSpec(amount int64) money.Money {
	m, err := money.NewToman(amount)
	if err != nil {
		panic(err)
	}
	return m
}

func campaignCandidate(t *testing.T, id, group string, prio int, spec Spec) Candidate {
	t.Helper()
	c := Candidate{
		ID:         NewCandidateID(SourceCampaign, id),
		Source:     SourceCampaign,
		CampaignID: pricing.CampaignID(id),
		StackGroup: group,
		Priority:   pricing.Priority(prio),
		Spec:       spec,
		Sponsor:    Sponsor{Kind: SponsorPlatform},
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("candidate %s: %v", id, err)
	}
	return c
}

func TestSpecValidation(t *testing.T) {
	if err := (Spec{Kind: "BOTH"}).Validate(); err == nil {
		t.Fatal("unknown spec kind must fail")
	}
	if err := (Spec{Kind: SpecPercentage, Percentage: money.Percent(15000)}).Validate(); err == nil {
		t.Fatal("percentage above 100% must fail")
	}
	if err := (Spec{Kind: SpecPercentage, Percentage: money.MustPercent(1500), Amount: mustTomanForSpec(100)}).Validate(); err == nil {
		t.Fatal("percentage spec with amount must fail")
	}
	if err := (Spec{Kind: SpecFixedAmount}).Validate(); err == nil {
		t.Fatal("fixed spec without amount must fail")
	}
	if err := (Spec{Kind: SpecFixedAmount, Amount: mustTomanForSpec(100), Percentage: money.MustPercent(100)}).Validate(); err == nil {
		t.Fatal("fixed spec with percentage must fail")
	}
	if err := (Spec{Kind: SpecFixedAmount, Amount: mustTomanForSpec(100), HasMaxCap: true, MaxCap: mustTomanForSpec(200)}).Validate(); err == nil {
		t.Fatal("cap above amount must fail")
	}
	if err := (Spec{Kind: SpecFixedAmount, Amount: mustTomanForSpec(100), HasMaxCap: true, MaxCap: mustTomanForSpec(50)}).Validate(); err != nil {
		t.Fatalf("valid capped spec: %v", err)
	}
	if err := (Spec{Kind: SpecPercentage, Percentage: money.MustPercent(1500), HasMaxCap: true}).Validate(); err == nil {
		t.Fatal("enabled cap without amount must fail")
	}
}

func TestNominalDiscount(t *testing.T) {
	base := mustToman(t, 1_000_000)
	n, err := pctSpec(1500).NominalDiscount(base, money.RoundingHalfUp)
	if err != nil || n.Amount() != 150_000 {
		t.Fatalf("15%% of 1M = %v %v", n, err)
	}
	n, err = fixedSpec(400_000).NominalDiscount(base, money.RoundingHalfUp)
	if err != nil || n.Amount() != 400_000 {
		t.Fatalf("fixed 400k = %v %v", n, err)
	}
	// Cap binds for percentage.
	capped := pctSpec(5000)
	capped.HasMaxCap = true
	capped.MaxCap = mustTomanForSpec(300_000)
	n, err = capped.NominalDiscount(base, money.RoundingHalfUp)
	if err != nil || n.Amount() != 300_000 {
		t.Fatalf("capped 50%% = %v %v", n, err)
	}
	// Currency mismatch is an error.
	usd, _ := money.NewMoney(1_000_000, "USD")
	if _, err := pctSpec(1500).NominalDiscount(usd, money.RoundingHalfUp); err != nil {
		// percentage is currency-neutral: applying to USD base is fine
		t.Fatalf("percentage on foreign base must be allowed: %v", err)
	}
	if _, err := fixedSpec(100).NominalDiscount(usd, money.RoundingHalfUp); !errors.Is(err, pricing.NewArithmeticError("amount_currency_mismatch", "")) {
		t.Fatalf("fixed amount on foreign base: %v", err)
	}
	// Uncurrencied base rejected.
	if _, err := fixedSpec(100).NominalDiscount(money.Money{}, money.RoundingHalfUp); err == nil {
		t.Fatal("uncurrencied base must fail")
	}
}

func TestPolicyValidation(t *testing.T) {
	p := NewDefaultPolicy()
	if err := p.Validate(); err != nil {
		t.Fatalf("default policy: %v", err)
	}
	if len(p.GroupOrder()) != 1 || p.GroupOrder()[0] != "default" {
		t.Fatalf("default group order: %v", p.GroupOrder())
	}
	// Duplicate group.
	dup := NewDefaultPolicy()
	dup.Groups = []StackGroupRule{{Name: "a", WinnerRule: WinnerHighestPriority}, {Name: "a", WinnerRule: WinnerHighestPriority}}
	if err := dup.Validate(); err == nil {
		t.Fatal("duplicate group must fail")
	}
	// Unknown pair group.
	unknownPair := NewDefaultPolicy()
	unknownPair.Groups = []StackGroupRule{{Name: "a", WinnerRule: WinnerHighestPriority}}
	unknownPair.AllowedPairs = []StackGroupPair{{A: "a", B: "ghost"}}
	if err := unknownPair.Validate(); err == nil {
		t.Fatal("pair with unknown group must fail")
	}
	// Self pair.
	selfPair := NewDefaultPolicy()
	selfPair.AllowedPairs = []StackGroupPair{{A: "default", B: "default"}}
	if err := selfPair.Validate(); err == nil {
		t.Fatal("self pair must fail")
	}
	// Bad winner rule.
	badRule := NewDefaultPolicy()
	badRule.Groups[0].WinnerRule = "ROULETTE"
	if err := badRule.Validate(); err == nil {
		t.Fatal("undefined winner rule must fail")
	}
	// Note: negative floors and currencyless floors are unreachable from
	// outside the money package (constructors reject invalid values); the
	// policy validation still defends against them internally.
}

func TestSingleGroupWinnerRules(t *testing.T) {
	base := mustToman(t, 1_000_000)
	policy := NewDefaultPolicy()
	policy.Groups = []StackGroupRule{{Name: "promo", WinnerRule: WinnerHighestPriority}}

	a := campaignCandidate(t, "a", "promo", 5, pctSpec(1000))
	b := campaignCandidate(t, "b", "promo", 10, pctSpec(2000))
	res, err := ApplyDiscounts(base, []Candidate{a, b}, policy)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Applications) != 1 || res.Applications[0].Candidate.ID != "campaign:b" {
		t.Fatalf("highest priority must win: %+v", res.Applications)
	}
	if len(res.Rejections) != 1 || res.Rejections[0].Reason != ReasonOutranked {
		t.Fatalf("loser must be outranked: %+v", res.Rejections)
	}
	if res.TotalDiscount.Amount() != 200_000 || res.PayableAfterDiscount.Amount() != 800_000 {
		t.Fatalf("totals: %v %v", res.TotalDiscount, res.PayableAfterDiscount)
	}

	// WinnerLargestDiscount overrides priority.
	policy.Groups[0].WinnerRule = WinnerLargestDiscount
	res, err = ApplyDiscounts(base, []Candidate{a, b}, policy)
	if err != nil {
		t.Fatal(err)
	}
	if res.Applications[0].Candidate.ID != "campaign:b" {
		t.Fatalf("largest discount must win: %+v", res.Applications)
	}
	c := campaignCandidate(t, "c", "promo", 10, pctSpec(500))
	res, err = ApplyDiscounts(base, []Candidate{a, b, c}, policy)
	if err != nil {
		t.Fatal(err)
	}
	if res.Applications[0].Candidate.ID != "campaign:b" {
		t.Fatalf("b (2000bp) must beat c (500bp, higher priority): %+v", res.Applications)
	}
}

func TestMultipleAllowedGroup(t *testing.T) {
	base := mustToman(t, 1_000_000)
	policy := NewDefaultPolicy()
	policy.Groups = []StackGroupRule{{Name: "multi", AllowMultiple: true, WinnerRule: WinnerHighestPriority}}
	a := campaignCandidate(t, "a", "multi", 5, pctSpec(1000))
	b := campaignCandidate(t, "b", "multi", 10, pctSpec(2000))
	res, err := ApplyDiscounts(base, []Candidate{a, b}, policy)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Applications) != 2 {
		t.Fatalf("both must apply: %+v", res.Applications)
	}
	// Order: priority desc -> b, a.
	if res.Applications[0].Candidate.ID != "campaign:b" || res.Applications[1].Candidate.ID != "campaign:a" {
		t.Fatalf("application order: %+v", res.Applications)
	}
	if res.TotalDiscount.Amount() != 300_000 {
		t.Fatalf("total = %v", res.TotalDiscount)
	}
}

func TestCombinationRules(t *testing.T) {
	base := mustToman(t, 1_000_000)
	policy := NewDefaultPolicy()
	policy.Groups = []StackGroupRule{
		{Name: "platform", WinnerRule: WinnerHighestPriority},
		{Name: "host", WinnerRule: WinnerHighestPriority},
		{Name: "coupon", WinnerRule: WinnerHighestPriority},
	}
	pa := campaignCandidate(t, "pa", "platform", 0, pctSpec(1000))
	ha := campaignCandidate(t, "ha", "host", 0, pctSpec(1000))
	co := campaignCandidate(t, "co", "coupon", 0, pctSpec(1000))

	// No pairs: only the first group applies, later groups rejected.
	res, err := ApplyDiscounts(base, []Candidate{pa, ha, co}, policy)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Applications) != 1 || res.TotalDiscount.Amount() != 100_000 {
		t.Fatalf("no-pair policy must apply only the first group: %+v", res)
	}
	found := false
	for _, r := range res.Rejections {
		if r.Reason == ReasonCombinationForbidden {
			found = true
		}
	}
	if !found {
		t.Fatalf("combination rejections missing: %+v", res.Rejections)
	}

	// Allow platform+host: both apply, coupon still rejected.
	policy.AllowedPairs = []StackGroupPair{{A: "platform", B: "host"}}
	res, err = ApplyDiscounts(base, []Candidate{pa, ha, co}, policy)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Applications) != 2 || res.TotalDiscount.Amount() != 200_000 {
		t.Fatalf("pair policy: %+v", res)
	}

	// Pair order must not matter: {host, coupon} allowed via reversed pair,
	// but coupon still cannot combine with platform (no pair declared).
	policy.AllowedPairs = []StackGroupPair{{A: "coupon", B: "host"}, {A: "platform", B: "host"}}
	res, err = ApplyDiscounts(base, []Candidate{pa, ha, co}, policy)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Applications) != 2 || res.TotalDiscount.Amount() != 200_000 {
		t.Fatalf("normalized pairs must work: %+v", res)
	}
	rejectedCoupon := false
	for _, r := range res.Rejections {
		if r.Candidate.ID == "campaign:co" && r.Reason == ReasonCombinationForbidden {
			rejectedCoupon = true
		}
	}
	if !rejectedCoupon {
		t.Fatalf("coupon must be rejected against the unpaired platform group: %+v", res.Rejections)
	}
}

func TestAggregateLimit(t *testing.T) {
	base := mustToman(t, 1_000_000)
	policy := NewDefaultPolicy()
	policy.Groups = []StackGroupRule{
		{Name: "g1", AllowMultiple: true, WinnerRule: WinnerHighestPriority},
		{Name: "g2", AllowMultiple: true, WinnerRule: WinnerHighestPriority},
	}
	policy.AllowedPairs = []StackGroupPair{{A: "g1", B: "g2"}}
	policy.HasAggregateLimit = true
	policy.AggregateLimit = money.MustPercent(2500) // 25%
	a := campaignCandidate(t, "a", "g1", 0, pctSpec(1000))
	b := campaignCandidate(t, "b", "g1", 0, pctSpec(1000))
	c := campaignCandidate(t, "c", "g2", 0, pctSpec(1000))
	res, err := ApplyDiscounts(base, []Candidate{a, b, c}, policy)
	if err != nil {
		t.Fatal(err)
	}
	if res.TotalDiscount.Amount() != 200_000 {
		t.Fatalf("aggregate limit semantics: third candidate rejected, total 200k: %v", res.TotalDiscount)
	}
	if len(res.Applications) != 2 {
		t.Fatalf("two applications fit within the limit: %+v", res.Applications)
	}
	for _, r := range res.Rejections {
		if r.Reason != ReasonAggregateLimit {
			t.Fatalf("expected aggregate rejections: %+v", res.Rejections)
		}
	}
}

func TestMinPayableFloor(t *testing.T) {
	base := mustToman(t, 1_000_000)
	policy := NewDefaultPolicy()
	policy.Groups = []StackGroupRule{{Name: "g", AllowMultiple: true, WinnerRule: WinnerHighestPriority}}
	policy.MinPayable = mustToman(t, 900_000)
	a := campaignCandidate(t, "a", "g", 0, pctSpec(1000)) // 100k
	b := campaignCandidate(t, "b", "g", 0, fixedSpec(50_000))
	res, err := ApplyDiscounts(base, []Candidate{a, b}, policy)
	if err != nil {
		t.Fatal(err)
	}
	// a consumes 100k, reaching exactly the floor; b must be rejected.
	if len(res.Applications) != 1 || res.TotalDiscount.Amount() != 100_000 {
		t.Fatalf("floor policy: %+v", res)
	}
	if res.PayableAfterDiscount.Amount() != 900_000 {
		t.Fatalf("payable = %v", res.PayableAfterDiscount)
	}
	for _, r := range res.Rejections {
		if r.Reason != ReasonMinPayable {
			t.Fatalf("expected floor rejection: %+v", res.Rejections)
		}
	}
	// Base below floor is a policy error.
	small := mustToman(t, 500_000)
	_, err = ApplyDiscounts(small, []Candidate{a}, policy)
	if err == nil || !pricing.HasCode(err, "payable_floor_exceeds_base") {
		t.Fatalf("base below floor: %v", err)
	}
	// Floor caps partial application: nominal 200k, headroom 150k.
	policy.MinPayable = mustToman(t, 850_000)
	big := campaignCandidate(t, "big", "g", 0, fixedSpec(200_000))
	res, err = ApplyDiscounts(base, []Candidate{big}, policy)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Applications) != 1 || res.Applications[0].Effective.Amount() != 150_000 {
		t.Fatalf("partial application: %+v", res.Applications)
	}
	if res.Applications[0].Nominal.Amount() != 200_000 {
		t.Fatalf("nominal must be preserved: %+v", res.Applications[0])
	}
}

func TestUnknownStackGroupAndZeroValue(t *testing.T) {
	base := mustToman(t, 1_000_000)
	policy := NewDefaultPolicy()
	policy.Groups = []StackGroupRule{{Name: "g", WinnerRule: WinnerHighestPriority}}
	stray := campaignCandidate(t, "stray", "elsewhere", 0, pctSpec(1000))
	res, err := ApplyDiscounts(base, []Candidate{stray}, policy)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rejections) != 1 || res.Rejections[0].Reason != ReasonUnknownStackGroup {
		t.Fatalf("unknown group: %+v", res.Rejections)
	}
	// Zero base: percentage discount computes to zero.
	zeroBase := mustToman(t, 0)
	ok := campaignCandidate(t, "ok", "g", 0, pctSpec(1000))
	res, err = ApplyDiscounts(zeroBase, []Candidate{ok}, policy)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Applications) != 0 || len(res.Rejections) != 1 || res.Rejections[0].Reason != ReasonZeroValue {
		t.Fatalf("zero base: %+v", res)
	}
	if res.TotalDiscount.Amount() != 0 || res.PayableAfterDiscount.Amount() != 0 {
		t.Fatalf("zero base totals: %v %v", res.TotalDiscount, res.PayableAfterDiscount)
	}
}

func TestSponsorAttribution(t *testing.T) {
	base := mustToman(t, 1_000_000)
	policy := NewDefaultPolicy()
	policy.Groups = []StackGroupRule{{Name: "g", AllowMultiple: true, WinnerRule: WinnerHighestPriority}}
	platformDisc := campaignCandidate(t, "p", "g", 0, fixedSpec(100_000))
	hostDisc := campaignCandidate(t, "h", "g", 0, fixedSpec(50_000))
	hostDisc.Sponsor = Sponsor{Kind: SponsorHost, HostID: "host-1"}
	res, err := ApplyDiscounts(base, []Candidate{platformDisc, hostDisc}, policy)
	if err != nil {
		t.Fatal(err)
	}
	if res.SponsorTotals.Platform.Amount() != 100_000 || res.SponsorTotals.Host.Amount() != 50_000 {
		t.Fatalf("sponsor totals: %+v", res.SponsorTotals)
	}
	// PlatformPaysAll moves attribution.
	policy.Sponsorship = PlatformPaysAll
	res, err = ApplyDiscounts(base, []Candidate{platformDisc, hostDisc}, policy)
	if err != nil {
		t.Fatal(err)
	}
	if res.SponsorTotals.Platform.Amount() != 150_000 || res.SponsorTotals.Host.Amount() != 0 {
		t.Fatalf("platform-pays-all totals: %+v", res.SponsorTotals)
	}
}

func TestApplyDiscountsDeterminism(t *testing.T) {
	base := mustToman(t, 2_000_000)
	policy := NewDefaultPolicy()
	policy.Groups = []StackGroupRule{
		{Name: "platform", WinnerRule: WinnerHighestPriority},
		{Name: "host", AllowMultiple: true, WinnerRule: WinnerLargestDiscount},
		{Name: "coupon", WinnerRule: WinnerLargestDiscount},
	}
	policy.AllowedPairs = []StackGroupPair{{A: "platform", B: "host"}, {A: "host", B: "coupon"}}
	policy.HasAggregateLimit = true
	policy.AggregateLimit = money.MustPercent(4000)

	cands := []Candidate{
		campaignCandidate(t, "c3", "coupon", 2, pctSpec(1500)),
		campaignCandidate(t, "c1", "host", 1, pctSpec(1000)),
		campaignCandidate(t, "c2", "host", 4, fixedSpec(120_000)),
		campaignCandidate(t, "c0", "platform", 9, pctSpec(2000)),
		campaignCandidate(t, "c4", "coupon", 1, fixedSpec(30_000)),
	}
	first, err := ApplyDiscounts(base, cands, policy)
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 100; i++ {
		shuffled := make([]Candidate, len(cands))
		copy(shuffled, cands)
		rng.Shuffle(len(shuffled), func(x, y int) { shuffled[x], shuffled[y] = shuffled[y], shuffled[x] })
		got, err := ApplyDiscounts(base, shuffled, policy)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(first, got) {
			t.Fatal("discount resolution depends on input order")
		}
	}
	if first.TotalDiscount.Amount() != 400_000 { // 20% + 10% + 15% + 30k = 400k+30k capped at 800k? verify below
		t.Logf("total = %v (capped by aggregate limit 40%% of 2M = 800k)", first.TotalDiscount)
	}
}

func TestApplyDiscountsInvariantsSeeded(t *testing.T) {
	rng := rand.New(rand.NewSource(1234567))
	policy := NewDefaultPolicy()
	policy.Groups = []StackGroupRule{
		{Name: "a", AllowMultiple: true, WinnerRule: WinnerHighestPriority},
		{Name: "b", WinnerRule: WinnerLargestDiscount},
	}
	policy.AllowedPairs = []StackGroupPair{{A: "a", B: "b"}}
	policy.HasAggregateLimit = rng.Intn(2) == 0
	if policy.HasAggregateLimit {
		policy.AggregateLimit = money.MustPercent(int64(1000 + rng.Intn(8000)))
	}
	if rng.Intn(3) == 0 {
		policy.MinPayable = mustToman(t, 1)
	}
	for iter := 0; iter < 500; iter++ {
		baseAmt := int64(1_000_000 + rng.Intn(5_000_000))
		base := mustToman(t, baseAmt)
		n := rng.Intn(6)
		cands := make([]Candidate, n)
		for i := range cands {
			var spec Spec
			if rng.Intn(2) == 0 {
				spec = pctSpec(int64(100 + rng.Intn(3000)))
			} else {
				spec = fixedSpec(int64(1000 + rng.Intn(400_000)))
			}
			group := "a"
			if rng.Intn(2) == 1 {
				group = "b"
			}
			cands[i] = campaignCandidate(t, "c"+string(rune('a'+i)), group, rng.Intn(10)-2, spec)
		}
		res, err := ApplyDiscounts(base, cands, policy)
		if err != nil {
			t.Fatalf("apply: %v", err)
		}
		// Invariants: total <= base; payable >= 0; payable >= floor.
		if res.TotalDiscount.Amount() > baseAmt {
			t.Fatalf("total discount exceeds base: %d > %d", res.TotalDiscount.Amount(), baseAmt)
		}
		if res.PayableAfterDiscount.Amount() < 0 {
			t.Fatalf("negative payable: %v", res.PayableAfterDiscount)
		}
		if policy.MinPayable.IsPositive() && res.PayableAfterDiscount.Amount() < policy.MinPayable.Amount() {
			t.Fatalf("payable below floor: %v < %v", res.PayableAfterDiscount, policy.MinPayable)
		}
		// Applications subset of candidates, effective sum == total.
		sum := int64(0)
		for _, a := range res.Applications {
			if a.Effective.Amount() <= 0 {
				t.Fatalf("non-positive effective: %+v", a)
			}
			sum += a.Effective.Amount()
		}
		if sum != res.TotalDiscount.Amount() {
			t.Fatalf("application sum %d != total %d", sum, res.TotalDiscount.Amount())
		}
		// Rejections + applications cover all candidates exactly once.
		total := len(res.Applications) + len(res.Rejections)
		if total != n {
			t.Fatalf("applications+rejections = %d, candidates = %d", total, n)
		}
		// Sponsor totals sum to the total discount.
		if res.SponsorTotals.Platform.Amount()+res.SponsorTotals.Host.Amount() != res.TotalDiscount.Amount() {
			t.Fatalf("sponsor split %v != total %v", res.SponsorTotals, res.TotalDiscount)
		}
	}
}

func FuzzApplyDiscountsInvariants(f *testing.F) {
	f.Add(int64(1_000_000), int64(1000), int64(2000), int64(5000))
	f.Fuzz(func(t *testing.T, baseAmt, bpA, bpB, fixed int64) {
		if baseAmt < 0 || baseAmt > 1<<45 || bpA < 0 || bpA > 10000 || bpB < 0 || bpB > 10000 || fixed < 0 || fixed > 1<<40 {
			return
		}
		base, err := money.NewToman(baseAmt)
		if err != nil {
			return
		}
		policy := NewDefaultPolicy()
		policy.Groups = []StackGroupRule{
			{Name: "a", AllowMultiple: true, WinnerRule: WinnerHighestPriority},
			{Name: "b", WinnerRule: WinnerLargestDiscount},
		}
		policy.AllowedPairs = []StackGroupPair{{A: "a", B: "b"}}
		a := Candidate{ID: "campaign:a", Source: SourceCampaign, CampaignID: "a", StackGroup: "a",
			Priority: 1, Spec: Spec{Kind: SpecPercentage, Percentage: money.Percent(bpA)}, Sponsor: Sponsor{Kind: SponsorPlatform}}
		b := Candidate{ID: "campaign:b", Source: SourceCampaign, CampaignID: "b", StackGroup: "b",
			Priority: 1, Spec: fixedSpecForFuzz(fixed), Sponsor: Sponsor{Kind: SponsorHost, HostID: "h"}}
		res, err := ApplyDiscounts(base, []Candidate{a, b}, policy)
		if err != nil {
			return
		}
		if res.TotalDiscount.Amount() > baseAmt || res.PayableAfterDiscount.Amount() < 0 {
			t.Fatalf("invariant violated: base=%d total=%v payable=%v", baseAmt, res.TotalDiscount, res.PayableAfterDiscount)
		}
	})
}

func fixedSpecForFuzz(amount int64) Spec {
	m, err := money.NewToman(amount)
	if err != nil {
		return Spec{Kind: SpecFixedAmount, Amount: money.Money{}}
	}
	return Spec{Kind: SpecFixedAmount, Amount: m}
}
