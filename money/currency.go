// Package money provides the monetary value model of the pricing engine.
//
// The canonical internal currency is the TOMAN. All monetary amounts are
// int64; float32/float64 are never used for money anywhere in the engine.
// Rial is not an engine currency: no automatic Rial<->Toman conversion exists,
// and mixing currencies in one arithmetic operation is always an error.
package money

import (
	"github.com/skryldev/pricing-engine"
)

// Currency identifies a monetary unit.
type Currency string

// CurrencyToman is the engine's canonical calculation currency. Every quote
// produced by the engine is denominated in Toman.
const CurrencyToman Currency = "TOMAN"

// Sentinel errors for currency handling (match with errors.Is).
var (
	// ErrInvalidCurrency is returned for empty or malformed currency codes.
	ErrInvalidCurrency = pricing.NewValidationError("invalid_currency",
		"currency must be a non-empty code of letters, digits, '_', '-'")
	// ErrCurrencyMismatch is returned when two monetary values in different
	// currencies take part in one arithmetic operation.
	ErrCurrencyMismatch = pricing.NewArithmeticError("currency_mismatch",
		"monetary operation on values in different currencies is forbidden")
)

// Valid reports whether the currency code is well-formed. The engine does not
// maintain a currency registry; it enforces canonical Toman usage at the
// quote-input boundary instead.
func (c Currency) Valid() bool {
	if c == "" {
		return false
	}
	for _, r := range c {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '_' || r == '-':
		default:
			return false
		}
	}
	return true
}

// String returns the raw currency code.
func (c Currency) String() string { return string(c) }

// validate ensures the currency code is usable.
func (c Currency) validate() error {
	if !c.Valid() {
		return ErrInvalidCurrency
	}
	return nil
}
