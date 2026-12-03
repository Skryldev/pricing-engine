package money

import (
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"math/rand"
	"testing"
)

func TestNewMoneyValidation(t *testing.T) {
	if _, err := NewToman(100); err != nil {
		t.Fatalf("valid money rejected: %v", err)
	}
	if _, err := NewToman(-1); !errors.Is(err, ErrNegativeAmount) {
		t.Fatalf("negative amount: got %v", err)
	}
	if _, err := NewToman(MaxAmount + 1); !errors.Is(err, ErrAmountTooLarge) {
		t.Fatalf("amount above MaxAmount: got %v", err)
	}
	if _, err := NewMoney(5, ""); !errors.Is(err, ErrInvalidCurrency) {
		t.Fatalf("empty currency: got %v", err)
	}
	if _, err := NewMoney(5, Currency("BAD NAME")); !errors.Is(err, ErrInvalidCurrency) {
		t.Fatalf("malformed currency: got %v", err)
	}
	zero, err := Zero(CurrencyToman)
	if err != nil || !zero.IsZero() || zero.Amount() != 0 {
		t.Fatalf("Zero broken: %v %v", zero, err)
	}
}

func TestCurrencyMismatch(t *testing.T) {
	a := MustToman(100)
	b := mustMoney(t, 100, Currency("USD"))
	if _, err := a.Add(b); !errors.Is(err, ErrCurrencyMismatch) {
		t.Fatalf("Add mismatch: %v", err)
	}
	if _, err := a.Sub(b); !errors.Is(err, ErrCurrencyMismatch) {
		t.Fatalf("Sub mismatch: %v", err)
	}
	if _, err := a.Compare(b); !errors.Is(err, ErrCurrencyMismatch) {
		t.Fatalf("Compare mismatch: %v", err)
	}
	if _, err := a.Min(b); !errors.Is(err, ErrCurrencyMismatch) {
		t.Fatalf("Min mismatch: %v", err)
	}
}

func mustMoney(t *testing.T, amount int64, cur Currency) Money {
	t.Helper()
	m, err := NewMoney(amount, cur)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestAddSubExactness(t *testing.T) {
	a := MustToman(2500)
	b := MustToman(1750)
	sum, err := a.Add(b)
	if err != nil || sum.Amount() != 4250 {
		t.Fatalf("Add: %v %v", sum, err)
	}
	diff, err := sum.Sub(b)
	if err != nil || diff != a {
		t.Fatalf("Sub: %v %v", diff, err)
	}
	// Sub may go negative as an intermediate result.
	neg, err := MustToman(10).Sub(MustToman(25))
	if err != nil || !neg.IsNegative() || neg.Amount() != -15 {
		t.Fatalf("negative intermediate: %v %v", neg, err)
	}
	if err := neg.EnsureNonNegative("payable"); err == nil {
		t.Fatal("EnsureNonNegative must reject negative domain values")
	}
	// Zero-value handling.
	if z, _ := a.Add(MustToman(0)); z != a {
		t.Fatal("adding zero must be identity")
	}
}

func TestOverflowDetection(t *testing.T) {
	// Constructors are capped, so build raw values to probe the guards.
	huge := Money{amount: math.MaxInt64, currency: CurrencyToman}
	if _, err := huge.Add(Money{amount: 1, currency: CurrencyToman}); !errors.Is(err, ErrOverflow) {
		t.Fatalf("Add overflow undetected: %v", err)
	}
	if _, err := huge.Times(2); !errors.Is(err, ErrOverflow) {
		t.Fatalf("Times overflow undetected: %v", err)
	}
	if _, err := MustToman(5).Times(-1); err == nil {
		t.Fatal("negative factor must be rejected")
	}
	if got, err := MustToman(12345).Times(0); err != nil || !got.IsZero() {
		t.Fatalf("Times(0): %v %v", got, err)
	}
	if got, err := MustToman(12345).Times(3); err != nil || got.Amount() != 37035 {
		t.Fatalf("Times(3): %v %v", got, err)
	}
	// MaxInt64 - 1 + 1 overflows; MaxInt64/2 + MaxInt64/2 does not.
	half := Money{amount: math.MaxInt64 / 2, currency: CurrencyToman}
	if _, err := half.Add(half); err != nil {
		t.Fatalf("in-range add flagged as overflow: %v", err)
	}
}

func TestPercentValidationAndString(t *testing.T) {
	if _, err := NewPercent(-1); !errors.Is(err, ErrInvalidPercent) {
		t.Fatalf("negative percent: %v", err)
	}
	if _, err := NewPercent(10001); !errors.Is(err, ErrInvalidPercent) {
		t.Fatalf("percent above 100%%: %v", err)
	}
	p, err := NewPercent(1250)
	if err != nil || p.String() != "12.50%" {
		t.Fatalf("percent string: %s %v", p, err)
	}
	if MustPercent(10000).String() != "100.00%" {
		t.Fatal("100% string broken")
	}
}

func TestPercentApplyRounding(t *testing.T) {
	cases := []struct {
		amount   int64
		bp       int64
		rounding Rounding
		want     int64
	}{
		{2_000_000, 1500, RoundingHalfUp, 300_000},      // 15% exact
		{1_000_005, 1500, RoundingHalfUp, 150_001},      // 150000.75 -> up
		{999_999, 1250, RoundingHalfUp, 125_000},        // 124999.875 -> up
		{1, 5000, RoundingHalfUp, 1},                    // 0.5 -> up (half-up)
		{1, 5000, RoundingHalfEven, 0},                  // 0.5 -> down (tie to even)
		{3, 5000, RoundingHalfEven, 2},                  // 1.5 -> tie to even (2)
		{100, 3333, RoundingHalfUp, 33},                 // 33.33 -> down
		{MaxAmount, 10000, RoundingHalfUp, MaxAmount},   // 100% identity at cap
		{MaxAmount, 1, RoundingHalfUp, 100_000_000_000}, // 0.01% of 1e15 = 1e11
		{0, 5000, RoundingHalfUp, 0},
	}
	for _, c := range cases {
		p := MustPercent(c.bp)
		got, err := p.ApplyTo(MustToman(c.amount), c.rounding)
		if err != nil {
			t.Fatalf("%d bp of %d: %v", c.bp, c.amount, err)
		}
		if got.Amount() != c.want {
			t.Errorf("%d bp of %d (%s) = %d, want %d", c.bp, c.amount, c.rounding, got.Amount(), c.want)
		}
	}
	// Currency is preserved.
	got, _ := MustPercent(1000).ApplyTo(mustMoney(t, 500, Currency("USD")), RoundingHalfUp)
	if got.Currency() != Currency("USD") || got.Amount() != 50 {
		t.Fatalf("currency not preserved: %v", got)
	}
	// Negative base rejected.
	if _, err := MustPercent(1000).ApplyTo(Money{amount: -5, currency: CurrencyToman}, RoundingHalfUp); err == nil {
		t.Fatal("negative base must be rejected")
	}
}

func TestPercentFromRatio(t *testing.T) {
	p, err := PercentFromRatio(1, 8) // 12.5%
	if err != nil || p != 1250 {
		t.Fatalf("1/8 = %s %v", p, err)
	}
	if p, _ := PercentFromRatio(2, 3); p != 6667 { // 66.666...% -> 6667 half-up
		t.Fatalf("2/3 = %s", p)
	}
	if _, err := PercentFromRatio(2, 1); err == nil {
		t.Fatal("ratio above 100%% must be rejected")
	}
	if _, err := PercentFromRatio(1, 0); err == nil {
		t.Fatal("zero denominator must be rejected")
	}
}

func bigOraclePercent(amount, bp int64, halfEven bool) int64 {
	q := new(big.Int).Mul(big.NewInt(amount), big.NewInt(bp))
	r := new(big.Int).Mod(q, big.NewInt(10000))
	q.Quo(q, big.NewInt(10000))
	twice := new(big.Int).Add(r, r)
	switch {
	case twice.Cmp(big.NewInt(10000)) > 0:
		q.Add(q, big.NewInt(1))
	case twice.Cmp(big.NewInt(10000)) == 0:
		if !halfEven {
			q.Add(q, big.NewInt(1))
		} else if q.Bit(0) == 1 {
			q.Add(q, big.NewInt(1))
		}
	}
	return q.Int64()
}

func TestAllocateLargestRemainder(t *testing.T) {
	total := MustToman(100)
	shares, err := Allocate(total, []int64{1, 1, 1})
	if err != nil {
		t.Fatal(err)
	}
	want := []int64{34, 33, 33}
	sum := int64(0)
	for i, s := range shares {
		sum += s.Amount()
		if s.Amount() != want[i] {
			t.Errorf("share %d = %d, want %d", i, s.Amount(), want[i])
		}
	}
	if sum != 100 {
		t.Fatalf("shares sum %d, want 100", sum)
	}
	// Remainder units go to largest fractional part.
	shares, _ = Allocate(MustToman(10), []int64{1, 1, 1})
	if shares[0].Amount() != 4 || shares[1].Amount() != 3 || shares[2].Amount() != 3 {
		t.Fatalf("10/3 allocation = %v", shares)
	}
	// Zero total distributes zeros.
	shares, _ = Allocate(MustToman(0), []int64{5, 5})
	if shares[0].Amount() != 0 || shares[1].Amount() != 0 {
		t.Fatal("zero total must distribute zeros")
	}
	// Zero weights with positive total.
	if _, err := Allocate(MustToman(10), []int64{0, 0}); !errors.Is(err, ErrCannotAllocate) {
		t.Fatalf("all-zero weights: %v", err)
	}
	// Negative weight.
	if _, err := Allocate(MustToman(10), []int64{1, -1}); err == nil {
		t.Fatal("negative weight must be rejected")
	}
	// Zero-weight entries stay zero.
	shares, _ = Allocate(MustToman(7), []int64{0, 1, 1})
	if shares[0].Amount() != 0 || shares[1].Amount()+shares[2].Amount() != 7 {
		t.Fatalf("zero-weight allocation = %v", shares)
	}
}

func TestMoneyJSONRoundTrip(t *testing.T) {
	m := MustToman(1234567)
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var back Money
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back != m {
		t.Fatalf("round trip = %v", back)
	}
	if err := json.Unmarshal([]byte(`{"amount":-5,"currency":"TOMAN"}`), &back); err == nil {
		t.Fatal("negative JSON money must be rejected")
	}
	if err := json.Unmarshal([]byte(`{"amount":5,"currency":""}`), &back); err == nil {
		t.Fatal("missing currency must be rejected")
	}
}

func TestMoneyString(t *testing.T) {
	if got := MustToman(2800000).String(); got != "2,800,000 TOMAN" {
		t.Fatalf("String = %q", got)
	}
	if got := MustToman(0).String(); got != "0 TOMAN" {
		t.Fatalf("zero String = %q", got)
	}
	if got := (Money{}).String(); got != "0" {
		t.Fatalf("uncurrencied String = %q", got)
	}
}

// ---------- deterministic property loops ----------

func TestMoneyPropertiesSeeded(t *testing.T) {
	rng := rand.New(rand.NewSource(20260321))
	for i := 0; i < 2000; i++ {
		a := rng.Int63n(MaxAmount)
		b := rng.Int63n(MaxAmount)
		ma, _ := NewToman(a)
		mb, _ := NewToman(b)
		sum, err := ma.Add(mb)
		if err != nil {
			t.Fatalf("sum of in-range values must not overflow: %v", err)
		}
		if sum.Amount() != a+b {
			t.Fatalf("Add inexact: %d+%d -> %d", a, b, sum.Amount())
		}
		if a >= b {
			diff, err := ma.Sub(mb)
			if err != nil || diff.Amount() != a-b {
				t.Fatalf("Sub inexact: %v %v", diff, err)
			}
		}
		bp := rng.Int63n(10001)
		rounding := RoundingHalfUp
		if i%2 == 1 {
			rounding = RoundingHalfEven
		}
		p := MustPercent(bp)
		got, err := p.ApplyTo(ma, rounding)
		if err != nil {
			t.Fatalf("percent of in-range value failed: %v", err)
		}
		want := bigOraclePercent(a, bp, rounding == RoundingHalfEven)
		if got.Amount() != want {
			t.Fatalf("percent %d bp of %d = %d, oracle %d", bp, a, got.Amount(), want)
		}
		if got.Amount() > a {
			t.Fatalf("percent result exceeds base: %d > %d", got.Amount(), a)
		}
	}
}

func TestAllocatePropertiesSeeded(t *testing.T) {
	rng := rand.New(rand.NewSource(4711))
	for i := 0; i < 1000; i++ {
		total := rng.Int63n(10_000_000)
		n := 1 + rng.Intn(8)
		weights := make([]int64, n)
		anyPositive := false
		for j := range weights {
			weights[j] = int64(rng.Intn(1000))
			if weights[j] > 0 {
				anyPositive = true
			}
		}
		m, _ := NewToman(total)
		shares, err := Allocate(m, weights)
		if total > 0 && !anyPositive {
			if err == nil {
				t.Fatal("expected ErrCannotAllocate")
			}
			continue
		}
		if err != nil {
			t.Fatalf("allocate: %v", err)
		}
		sum := int64(0)
		for _, s := range shares {
			sum += s.Amount()
		}
		if sum != total {
			t.Fatalf("allocation sum %d != total %d", sum, total)
		}
		// Determinism: same inputs, same outputs.
		shares2, _ := Allocate(m, weights)
		for j := range shares {
			if shares[j] != shares2[j] {
				t.Fatal("allocation not deterministic")
			}
		}
	}
}

// ---------- fuzz targets ----------

func FuzzAddSubOracle(f *testing.F) {
	f.Add(int64(100), int64(200))
	f.Add(int64(0), int64(0))
	f.Add(int64(math.MaxInt64), int64(1))
	f.Add(int64(math.MinInt64), int64(-1))
	f.Fuzz(func(t *testing.T, a, b int64) {
		ma := Money{amount: a, currency: CurrencyToman}
		mb := Money{amount: b, currency: CurrencyToman}
		sum, err := ma.Add(mb)
		if err == nil {
			// Exactness via big.Int oracle.
			want := new(big.Int).Add(big.NewInt(a), big.NewInt(b))
			if !want.IsInt64() || want.Int64() != sum.Amount() {
				t.Fatalf("Add wrong result: %d+%d -> %d", a, b, sum.Amount())
			}
		} else {
			want := new(big.Int).Add(big.NewInt(a), big.NewInt(b))
			if want.IsInt64() {
				t.Fatalf("Add overflowed although %d fits int64", want.Int64())
			}
		}
		diff, err := ma.Sub(mb)
		if err == nil {
			want := new(big.Int).Sub(big.NewInt(a), big.NewInt(b))
			if !want.IsInt64() || want.Int64() != diff.Amount() {
				t.Fatalf("Sub wrong result: %d-%d -> %d", a, b, diff.Amount())
			}
		}
	})
}

func FuzzPercentOracle(f *testing.F) {
	f.Add(int64(1000), int64(1500))
	f.Add(int64(1), int64(5000))
	f.Add(int64(MaxAmount), int64(10000))
	f.Fuzz(func(t *testing.T, amount, bp int64) {
		if amount < 0 || bp < 0 || bp > 10000 {
			// Constructive paths reject out-of-range values; test raw apply.
			m := Money{amount: amount, currency: CurrencyToman}
			p := Percent(bp)
			_, err := p.ApplyTo(m, RoundingHalfUp)
			valid := amount >= 0 && bp >= 0 && bp <= 10000
			if valid && err != nil {
				t.Fatalf("valid apply rejected: %v", err)
			}
			return
		}
		m := Money{amount: amount, currency: CurrencyToman}
		got, err := Percent(bp).ApplyTo(m, RoundingHalfUp)
		if err != nil {
			t.Fatalf("in-range percent failed: %v", err)
		}
		want := bigOraclePercent(amount, bp, false)
		if got.Amount() != want {
			t.Fatalf("percent %d of %d = %d, oracle %d", bp, amount, got.Amount(), want)
		}
		if got.Amount() > amount {
			t.Fatalf("percent exceeds base: %d > %d", got.Amount(), amount)
		}
	})
}

func FuzzAllocateInvariants(f *testing.F) {
	f.Add(int64(1000), uint8(3), int64(1), int64(2), int64(3), int64(0))
	f.Add(int64(0), uint8(2), int64(0), int64(0), int64(0), int64(0))
	f.Add(int64(7), uint8(3), int64(1), int64(1), int64(1), int64(0))
	f.Fuzz(func(t *testing.T, total int64, n uint8, w1, w2, w3, w4 int64) {
		raw := []int64{w1, w2, w3, w4}
		weights := raw[:min(int(n), len(raw))]
		if len(weights) == 0 {
			return
		}
		for _, w := range weights {
			if w < 0 || w > 1<<40 {
				return
			}
		}
		if total < 0 || total > 1<<50 {
			return
		}
		m := Money{amount: total, currency: CurrencyToman}
		shares, err := Allocate(m, weights)
		if err != nil {
			return
		}
		sum := int64(0)
		for _, s := range shares {
			if s.Amount() < 0 {
				t.Fatalf("negative share: %v", shares)
			}
			sum += s.Amount()
		}
		if sum != total {
			t.Fatalf("allocation sum %d != total %d", sum, total)
		}
	})
}
