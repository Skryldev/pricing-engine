package money

import (
	"fmt"
	"math"
	"math/big"
	"math/bits"
	"sort"

	"github.com/skryldev/pricing-engine"
)

// Rounding selects the deterministic rounding policy applied when a
// percentage computation yields a fractional Toman value.
//
// The engine default is RoundingHalfUp (it is the zero value of the type, so
// an unset policy field always means half-up). Both policies are defined for
// non-negative amounts only; monetary inputs to rounding are always
// non-negative domain values.
type Rounding int

const (
	// RoundingHalfUp rounds .5 and above away from zero (up, for
	// non-negative amounts). Engine default.
	RoundingHalfUp Rounding = iota
	// RoundingHalfEven rounds exact ties to the nearest even value
	// (banker's rounding); other fractions round to nearest.
	RoundingHalfEven
)

// Valid reports whether r is a defined rounding policy.
func (r Rounding) Valid() bool {
	return r == RoundingHalfUp || r == RoundingHalfEven
}

// String renders the policy name deterministically.
func (r Rounding) String() string {
	switch r {
	case RoundingHalfUp:
		return "HALF_UP"
	case RoundingHalfEven:
		return "HALF_EVEN"
	default:
		return "INVALID"
	}
}

// basisPointsTotal is 100% expressed in basis points.
const basisPointsTotal int64 = 10_000

// Percent is a percentage expressed in integer basis points: 1 bp = 0.01%,
// 10,000 bp = 100%. Storing percentages as exact integers keeps every
// percentage computation float-free and deterministic; 12.5% is 1,250 bp.
type Percent int64

// Sentinel errors for percentage and allocation arithmetic.
var (
	// ErrInvalidPercent is returned for basis points outside [0, 10000].
	ErrInvalidPercent = pricing.NewValidationError("invalid_percent",
		"percent must be between 0 and %d basis points", basisPointsTotal)
	// ErrCannotAllocate is returned when a positive total cannot be split
	// across the supplied weights.
	ErrCannotAllocate = pricing.NewValidationError("cannot_allocate",
		"allocation requires at least one positive weight for a positive total")
)

// NewPercent validates basis points into a Percent value.
func NewPercent(basisPoints int64) (Percent, error) {
	if basisPoints < 0 || basisPoints > basisPointsTotal {
		return 0, ErrInvalidPercent
	}
	return Percent(basisPoints), nil
}

// MustPercent is NewPercent that panics on invalid input; test/example use.
func MustPercent(basisPoints int64) Percent {
	p, err := NewPercent(basisPoints)
	if err != nil {
		panic(err)
	}
	return p
}

// PercentFromRatio converts numerator/denominator into a Percent, rounded
// half-up to the nearest basis point. The ratio must be in [0, 1].
func PercentFromRatio(numerator, denominator int64) (Percent, error) {
	if denominator <= 0 {
		return 0, pricing.NewValidationError("ratio_denominator", "denominator must be positive, got %d", denominator)
	}
	if numerator < 0 {
		return 0, pricing.NewValidationError("ratio_negative", "numerator must not be negative, got %d", numerator)
	}
	// Exact 128-bit numerator*10000 / denominator with half-up rounding.
	prod := new(big.Int).Mul(big.NewInt(numerator), big.NewInt(basisPointsTotal))
	den := big.NewInt(denominator)
	q, r := new(big.Int).QuoRem(prod, den, new(big.Int))
	// Half-up on non-negative values: 2r > d, or 2r == d rounds up.
	twiceR := new(big.Int).Add(r, r)
	if twiceR.Cmp(den) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() || q.Int64() > basisPointsTotal {
		return 0, pricing.NewValidationError("ratio_over_100_percent",
			"ratio %d/%d exceeds 100%%", numerator, denominator)
	}
	return Percent(q.Int64()), nil
}

// BasisPoints returns the raw basis-point value.
func (p Percent) BasisPoints() int64 { return int64(p) }

// Validate checks the basis-point range.
func (p Percent) Validate() error {
	if int64(p) < 0 || int64(p) > basisPointsTotal {
		return ErrInvalidPercent
	}
	return nil
}

// String renders the percentage deterministically, e.g. 1250 bp -> "12.50%".
func (p Percent) String() string {
	whole := int64(p) / 100
	frac := int64(p) % 100
	return fmt.Sprintf("%d.%02d%%", whole, frac)
}

// ApplyTo computes percentage * m under the given rounding policy.
//
// The product is computed in exact 128-bit integer precision (math/bits), so
// no intermediate float and no silent truncation ever occurs. For
// constructor-valid amounts (<= MaxAmount) the result always fits int64
// because percentage <= 100%. Non-negative amounts only.
func (p Percent) ApplyTo(m Money, r Rounding) (Money, error) {
	if err := p.Validate(); err != nil {
		return Money{}, err
	}
	if !r.Valid() {
		return Money{}, pricing.NewValidationError("invalid_rounding", "rounding policy %d is not defined", int(r))
	}
	if err := m.EnsureNonNegative("percentage base"); err != nil {
		return Money{}, err
	}

	// Exact 128-bit product amount * basisPoints.
	hi, lo := bits.Mul64(uint64(m.amount), uint64(uint64(p)))
	const d = uint64(basisPointsTotal)

	qh := hi / d  // high word of quotient
	rem := hi % d // always < d, safe for bits.Div64
	ql, rem := bits.Div64(rem, lo, d)
	if qh != 0 {
		return Money{}, ErrOverflow
	}
	if ql > uint64(math.MaxInt64) {
		return Money{}, ErrOverflow
	}
	q := int64(ql)

	twice := rem * 2 // rem < 10000, no overflow
	switch {
	case twice > d:
		q++
	case twice == d && r == RoundingHalfUp:
		q++
	case twice == d && r == RoundingHalfEven && q%2 != 0:
		q++
	}
	// q <= amount for percentage <= 100%; both fit int64.
	return Money{amount: q, currency: m.currency}, nil
}

// Allocate splits total across weights using the deterministic
// largest-remainder method. The returned shares always sum exactly to total;
// remainder units go to the largest fractional remainders, ties broken by the
// lower index. Weights may be zero (those entries receive nothing); negative
// weights are rejected. All arithmetic is exact integer math (math/big), no
// floats.
func Allocate(total Money, weights []int64) ([]Money, error) {
	if err := total.EnsureNonNegative("allocation total"); err != nil {
		return nil, err
	}
	if len(weights) == 0 {
		return nil, pricing.NewValidationError("allocation_no_weights", "allocation requires at least one weight")
	}
	var sum int64
	for _, w := range weights {
		if w < 0 {
			return nil, pricing.NewValidationError("allocation_negative_weight",
				"allocation weights must not be negative, got %d", w)
		}
		if w > 0 && sum > math.MaxInt64-w {
			return nil, ErrOverflow
		}
		sum += w
	}
	out := make([]Money, len(weights))
	for i := range out {
		out[i] = Money{amount: 0, currency: total.currency}
	}
	if total.amount == 0 || sum == 0 {
		if total.amount > 0 && sum == 0 {
			return nil, ErrCannotAllocate
		}
		return out, nil
	}

	T := big.NewInt(total.amount)
	W := big.NewInt(sum)
	type fracEntry struct {
		frac *big.Int
		idx  int
	}
	fracs := make([]fracEntry, 0, len(weights))
	allocated := int64(0)
	for i, w := range weights {
		if w == 0 {
			continue
		}
		prod := new(big.Int).Mul(T, big.NewInt(w))
		q := new(big.Int).Quo(prod, W)
		r := new(big.Int).Mod(prod, W)
		if !q.IsInt64() {
			return nil, ErrOverflow
		}
		out[i].amount = q.Int64()
		allocated += q.Int64()
		fracs = append(fracs, fracEntry{frac: r, idx: i})
	}
	remainder := big.NewInt(0).Sub(T, big.NewInt(allocated))
	sort.SliceStable(fracs, func(i, j int) bool {
		// Largest fractional remainder first; ties by lower index (stable
		// sort keeps index order because entries were built in index order).
		c := fracs[i].frac.Cmp(fracs[j].frac)
		if c != 0 {
			return c > 0
		}
		return fracs[i].idx < fracs[j].idx
	})
	for _, e := range fracs {
		if remainder.Sign() <= 0 {
			break
		}
		out[e.idx].amount++
		remainder.Sub(remainder, big.NewInt(1))
	}
	// Defensive exactness check; cannot fail by construction.
	if remainder.Sign() != 0 {
		return nil, ErrOverflow
	}
	return out, nil
}
