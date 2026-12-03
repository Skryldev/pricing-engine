package tariff

import (
	"time"

	"github.com/skryldev/pricing-engine"
	"github.com/skryldev/pricing-engine/event"
)

// ErrConflictingTariffSet is the sentinel carried by conflict-set failures.
var ErrConflictingTariffSet = pricing.NewConflictError("tariff_set_conflict",
	"the active tariff rule set contains conflicts")

// ConflictSetError bundles every conflict found while validating a rule set.
// It implements error and lets callers inspect the individual conflicts.
type ConflictSetError struct {
	Conflicts []Conflict
}

// Error renders all conflicts deterministically.
func (e *ConflictSetError) Error() string {
	msg := "tariff rule set contains " + itoa(len(e.Conflicts)) + " conflict(s)"
	for _, c := range e.Conflicts {
		msg += "; " + c.Error()
	}
	return msg
}

// Unwrap exposes the sentinel so errors.Is(err, ErrConflictingTariffSet) works.
func (e *ConflictSetError) Unwrap() error { return ErrConflictingTariffSet }

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// ValidateTariffIDs validates every tariff and rejects duplicate identifiers:
// duplicated IDs make a snapshot ambiguous and are never collapsed silently.
func ValidateTariffIDs(rules []Tariff) error {
	seen := make(map[pricing.TariffID]struct{}, len(rules))
	for _, t := range rules {
		if err := t.Validate(); err != nil {
			return err
		}
		if _, dup := seen[t.ID]; dup {
			return pricing.NewValidationError("duplicate_tariff_id",
				"tariff snapshot contains duplicate id %q", t.ID)
		}
		seen[t.ID] = struct{}{}
	}
	return nil
}

// ValidateNewTariff validates a tariff creation (or activation) against the
// existing active rule set of the same universe: the candidate plus the
// active siblings must form a conflict-free set. Inactive siblings may
// overlap freely and are ignored. weekendDays is the platform weekend
// definition; events is the active event snapshot (every event referenced by
// any supplied tariff must be present).
//
// The returned slice contains all conflicts (deterministically ordered) and
// the error form is *ConflictSetError, comparable with
// errors.Is(err, ErrConflictingTariffSet).
func ValidateNewTariff(candidate Tariff, activeSiblings []Tariff, weekendDays []time.Weekday, events []event.Event) ([]Conflict, error) {
	combined := make([]Tariff, 0, len(activeSiblings)+1)
	combined = append(combined, activeSiblings...)
	combined = append(combined, candidate)
	return validateSet(combined, weekendDays, events)
}

// ValidateTariffChange validates an update of an existing tariff. The
// previous version (identified by tariff ID) is replaced by the changed one
// and the resulting active rule set is revalidated in full - this is what the
// domain contract requires whenever any field that affects applicability or
// resolution changes (scope, condition, validity, priority, price,
// min-stay, active flag).
func ValidateTariffChange(changed Tariff, currentSet []Tariff, weekendDays []time.Weekday, events []event.Event) ([]Conflict, error) {
	replaced := make([]Tariff, 0, len(currentSet)+1)
	for _, t := range currentSet {
		if t.ID != changed.ID {
			replaced = append(replaced, t)
		}
	}
	replaced = append(replaced, changed)
	return validateSet(replaced, weekendDays, events)
}

func validateSet(rules []Tariff, weekendDays []time.Weekday, events []event.Event) ([]Conflict, error) {
	conflicts, err := DetectAllConflicts(rules, weekendDays, events)
	if err != nil {
		return nil, err
	}
	if len(conflicts) > 0 {
		return conflicts, &ConflictSetError{Conflicts: conflicts}
	}
	return nil, nil
}
