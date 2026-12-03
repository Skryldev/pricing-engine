package money

import (
	"encoding/json"
	"fmt"
	"math"

	"github.com/skryldev/pricing-engine"
)

// MaxAmount is the largest single monetary value the engine accepts
// (1,000,000,000,000,000 Toman). It is a data-sanity ceiling for individual
// prices, fees and discount values - several orders of magnitude above any
// conceivable accommodation transaction - chosen so that percentage
// arithmetic can be carried out in 128-bit intermediate precision without
// ever overflowing. Aggregate totals (subtotals of long stays) may exceed it
// and remain exact int64 values; only true int64 overflow is an error there.
const MaxAmount int64 = 1_000_000_000_000_000

// Sentinel errors for value construction and arithmetic.
var (
	// ErrNegativeAmount is returned when a monetary value is constructed
	// from a negative integer.
	ErrNegativeAmount = pricing.NewValidationError("negative_money",
		"monetary amount must not be negative")
	// ErrAmountTooLarge is returned when a monetary value exceeds MaxAmount.
	ErrAmountTooLarge = pricing.NewValidationError("amount_too_large",
		"monetary amount exceeds the engine maximum of %d", MaxAmount)
	// ErrOverflow is returned when an arithmetic operation would overflow
	// int64.
	ErrOverflow = pricing.NewArithmeticError("money_overflow",
		"monetary arithmetic would overflow int64")
	// ErrInvalidMoney marks malformed monetary values (missing currency,
	// negative domain values where non-negativity is required).
	ErrInvalidMoney = pricing.NewValidationError("invalid_money",
		"monetary value is invalid")
)

// Money is an exact int64 monetary value tagged with a currency. It is an
// immutable value object: all operations return new values, none mutate the
// receiver, and no operation ever converts or rescales currencies.
//
// Constructors (NewMoney, NewToman, Zero) guarantee non-negative amounts.
// Sub may produce a negative Money as an intermediate mathematical result;
// domain-facing values (prices, discounts, totals) must always be validated
// with EnsureNonNegative before being surfaced.
type Money struct {
	amount   int64
	currency Currency
}

// NewMoney validates amount and currency and returns the value.
func NewMoney(amount int64, cur Currency) (Money, error) {
	if err := cur.validate(); err != nil {
		return Money{}, err
	}
	if amount < 0 {
		return Money{}, ErrNegativeAmount
	}
	if amount > MaxAmount {
		return Money{}, ErrAmountTooLarge
	}
	return Money{amount: amount, currency: cur}, nil
}

// NewToman builds a Toman value; the canonical constructor for engine data.
func NewToman(amount int64) (Money, error) {
	return NewMoney(amount, CurrencyToman)
}

// MustToman is NewToman that panics on invalid input. Use it only for
// constant, obviously-valid literals in tests and examples.
func MustToman(amount int64) Money {
	m, err := NewToman(amount)
	if err != nil {
		panic(err)
	}
	return m
}

// Zero returns a zero value in the given currency.
func Zero(cur Currency) (Money, error) {
	return NewMoney(0, cur)
}

// Amount returns the integer amount in the value's currency unit (Toman).
func (m Money) Amount() int64 { return m.amount }

// Currency returns the currency of the value.
func (m Money) Currency() Currency { return m.currency }

// IsZero reports whether the amount is exactly zero.
func (m Money) IsZero() bool { return m.amount == 0 }

// IsPositive reports whether the amount is strictly greater than zero.
func (m Money) IsPositive() bool { return m.amount > 0 }

// IsNegative reports whether the amount is below zero (only possible for
// intermediate results of Sub).
func (m Money) IsNegative() bool { return m.amount < 0 }

// IsToman reports whether the value is denominated in the canonical currency.
func (m Money) IsToman() bool { return m.currency == CurrencyToman }

// EnsureNonNegative validates that a domain-facing value is not negative and
// carries a currency. what names the value in the error message.
func (m Money) EnsureNonNegative(what string) error {
	if m.currency == "" {
		return pricing.NewArithmeticError("money_no_currency", "%s carries no currency", what)
	}
	if m.amount < 0 {
		return pricing.NewArithmeticError("money_negative", "%s must not be negative, got %s", what, m)
	}
	return nil
}

// SameCurrency reports whether o carries the same currency.
func (m Money) SameCurrency(o Money) bool { return m.currency == o.currency }

// requireSameCurrency centralizes the currency-mismatch guard.
func (m Money) requireSameCurrency(o Money) error {
	if m.currency != o.currency {
		return pricing.NewArithmeticErrorf("currency_mismatch",
			"currency mismatch: %s vs %s", m.currency, o.currency)
	}
	return nil
}

// Add returns m + o with overflow detection. Neither currency nor amount is
// ever converted.
func (m Money) Add(o Money) (Money, error) {
	if err := m.requireSameCurrency(o); err != nil {
		return Money{}, err
	}
	sum := m.amount + o.amount
	if (o.amount > 0 && sum < m.amount) || (o.amount < 0 && sum > m.amount) {
		return Money{}, ErrOverflow
	}
	return Money{amount: sum, currency: m.currency}, nil
}

// Sub returns m - o. The result may legitimately be negative (an
// intermediate result); callers must validate domain-facing values with
// EnsureNonNegative.
func (m Money) Sub(o Money) (Money, error) {
	if err := m.requireSameCurrency(o); err != nil {
		return Money{}, err
	}
	diff := m.amount - o.amount
	if (o.amount < 0 && diff < m.amount) || (o.amount > 0 && diff > m.amount) {
		return Money{}, ErrOverflow
	}
	return Money{amount: diff, currency: m.currency}, nil
}

// Times multiplies the amount by a non-negative integer count (nights,
// guests, occurrences) with overflow detection. Negative factors are
// rejected: counts in this domain are never negative.
func (m Money) Times(n int64) (Money, error) {
	if n < 0 {
		return Money{}, pricing.NewValidationError("negative_count", "multiplication factor must not be negative, got %d", n)
	}
	if n == 0 || m.amount == 0 {
		return Money{amount: 0, currency: m.currency}, nil
	}
	if m.amount > math.MaxInt64/n {
		return Money{}, ErrOverflow
	}
	return Money{amount: m.amount * n, currency: m.currency}, nil
}

// Compare returns -1, 0, 1 comparing m with o. Currency mismatch is an error.
func (m Money) Compare(o Money) (int, error) {
	if err := m.requireSameCurrency(o); err != nil {
		return 0, err
	}
	switch {
	case m.amount < o.amount:
		return -1, nil
	case m.amount > o.amount:
		return 1, nil
	default:
		return 0, nil
	}
}

// Min returns the smaller of the two values (currency-checked).
func (m Money) Min(o Money) (Money, error) {
	cmp, err := m.Compare(o)
	if err != nil {
		return Money{}, err
	}
	if cmp <= 0 {
		return m, nil
	}
	return o, nil
}

// Max returns the larger of the two values (currency-checked).
func (m Money) Max(o Money) (Money, error) {
	cmp, err := m.Compare(o)
	if err != nil {
		return Money{}, err
	}
	if cmp >= 0 {
		return m, nil
	}
	return o, nil
}

// String renders the value deterministically with thousands separators, for
// example "2,800,000 TOMAN". Values without a currency render as the bare
// amount.
func (m Money) String() string {
	if m.currency == "" {
		return fmt.Sprintf("%d", m.amount)
	}
	return formatGrouped(m.amount) + " " + m.currency.String()
}

// formatGrouped renders a non-negative int64 with comma thousands separators
// deterministically (no locale dependence).
func formatGrouped(v int64) string {
	neg := v < 0
	if neg {
		v = -v
	}
	var digits []byte
	for v >= 1000 {
		digits = append([]byte(fmt.Sprintf("%03d", v%1000)), digits...)
		v /= 1000
		digits = append([]byte{','}, digits...)
	}
	out := fmt.Sprintf("%d", v) + string(digits)
	if neg {
		out = "-" + out
	}
	return out
}

// MarshalJSON encodes Money as {"amount":<int>,"currency":"<code>"}.
func (m Money) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Amount   int64    `json:"amount"`
		Currency Currency `json:"currency"`
	}{Amount: m.amount, Currency: m.currency})
}

// UnmarshalJSON decodes and validates Money. Amounts must be non-negative
// and within MaxAmount; the currency code must be well-formed.
func (m *Money) UnmarshalJSON(data []byte) error {
	var raw struct {
		Amount   int64    `json:"amount"`
		Currency Currency `json:"currency"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return pricing.NewValidationError("money_json_invalid", "money must encode as {\"amount\":int,\"currency\":string}: %v", err)
	}
	v, err := NewMoney(raw.Amount, raw.Currency)
	if err != nil {
		return err
	}
	*m = v
	return nil
}
