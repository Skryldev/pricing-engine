package pricing

import (
	"encoding/json"
	"fmt"
	"time"
)

// MaxExpandDays bounds any date-range enumeration performed by the engine
// (roughly ten years). It protects validation paths from pathological inputs;
// accommodation stays are bounded far below this by policy.
const MaxExpandDays = 3660

// ErrDateRangeTooLarge is the sentinel for enumerations beyond MaxExpandDays.
var ErrDateRangeTooLarge = NewValidationError("date_range_too_large",
	"date range exceeds the maximum expandable length of %d days", MaxExpandDays)

// CalendarDate is a pure, timezone-free local calendar date.
//
// Accommodation pricing is driven by local property calendar dates, not by
// instants. Because a CalendarDate carries no time-of-day and no offset, all
// arithmetic is DST-immune by construction: "one day" is always exactly one
// calendar day, and adding 24 hours to an instant is never involved. Convert
// instants to local dates at the boundary with DateFromTime.
type CalendarDate struct {
	Year  int        `json:"year"`
	Month time.Month `json:"month"`
	Day   int        `json:"day"`
}

// NewCalendarDate validates and constructs a calendar date. Leap years are
// handled exactly (February 29 exists only in leap years).
func NewCalendarDate(year int, month time.Month, day int) (CalendarDate, error) {
	d := CalendarDate{Year: year, Month: month, Day: day}
	if err := d.Validate(); err != nil {
		return CalendarDate{}, err
	}
	return d, nil
}

// Validate reports whether the date is a real Gregorian calendar date in the
// supported era (years 1..9999).
func (d CalendarDate) Validate() error {
	if d.Year < 1 || d.Year > 9999 {
		return NewValidationError("date_year_out_of_range", "calendar year %d is outside 1..9999", d.Year)
	}
	if d.Month < time.January || d.Month > time.December {
		return NewValidationError("date_month_invalid", "calendar month %d is invalid", int(d.Month))
	}
	if !d.isRealDay() {
		return NewValidationError("date_day_invalid", "%04d-%02d-%02d is not a real calendar date", d.Year, int(d.Month), d.Day)
	}
	return nil
}

// isRealDay round-trips the date through the civil-day ordinal; a fabricated
// date such as February 30 maps to a different civil date and is rejected.
func (d CalendarDate) isRealDay() bool {
	back := civilFromDays(daysFromCivil(d.Year, d.Month, d.Day))
	return back.Year == d.Year && back.Month == d.Month && back.Day == d.Day
}

// IsZero reports whether the date is the zero value (an unset date).
func (d CalendarDate) IsZero() bool { return d == CalendarDate{} }

// DateFromTime converts an instant into the local calendar date of the
// location attached to t. Callers must attach the property timezone before
// calling (t.In(loc)); the engine never consults any ambient timezone.
func DateFromTime(t time.Time) CalendarDate {
	y, m, day := t.Date()
	return CalendarDate{Year: y, Month: m, Day: day}
}

// AddDays returns the date shifted by n calendar days. n may be negative.
// The operation is pure civil-calendar arithmetic and therefore DST-immune.
func (d CalendarDate) AddDays(n int) (CalendarDate, error) {
	res := civilFromDays(daysFromCivil(d.Year, d.Month, d.Day) + int64(n))
	if err := res.Validate(); err != nil {
		return CalendarDate{}, err
	}
	return res, nil
}

// DaysBetween returns b.ordinal - a.ordinal. It is negative when b is before a.
func DaysBetween(a, b CalendarDate) int64 {
	return daysFromCivil(b.Year, b.Month, b.Day) - daysFromCivil(a.Year, a.Month, a.Day)
}

// Weekday returns the day of week of the date.
func (d CalendarDate) Weekday() time.Weekday {
	// Day 0 of the ordinal (1970-01-01) was a Thursday.
	wd := (daysFromCivil(d.Year, d.Month, d.Day) + 4) % 7
	if wd < 0 {
		wd += 7
	}
	return time.Weekday(wd)
}

// Compare returns -1, 0, or 1 comparing d with o chronologically.
func (d CalendarDate) Compare(o CalendarDate) int {
	if d.Year != o.Year {
		return sign(d.Year - o.Year)
	}
	if d.Month != o.Month {
		return sign(int(d.Month) - int(o.Month))
	}
	return sign(d.Day - o.Day)
}

func sign(v int) int {
	switch {
	case v < 0:
		return -1
	case v > 0:
		return 1
	default:
		return 0
	}
}

// Before reports whether d is strictly before o.
func (d CalendarDate) Before(o CalendarDate) bool { return d.Compare(o) < 0 }

// After reports whether d is strictly after o.
func (d CalendarDate) After(o CalendarDate) bool { return d.Compare(o) > 0 }

// OnOrBefore reports whether d is before or equal to o.
func (d CalendarDate) OnOrBefore(o CalendarDate) bool { return d.Compare(o) <= 0 }

// OnOrAfter reports whether d is after or equal to o.
func (d CalendarDate) OnOrAfter(o CalendarDate) bool { return d.Compare(o) >= 0 }

// ToTime converts the date to midnight of that day in loc. A nil loc is
// treated as UTC. The result is a boundary instant; the engine never derives
// night counts from instants.
func (d CalendarDate) ToTime(loc *time.Location) time.Time {
	if loc == nil {
		loc = time.UTC
	}
	return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, loc)
}

// String renders the date as ISO-8601 "YYYY-MM-DD".
func (d CalendarDate) String() string {
	return fmt.Sprintf("%04d-%02d-%02d", d.Year, int(d.Month), d.Day)
}

// MarshalJSON encodes the date as an ISO-8601 string.
func (d CalendarDate) MarshalJSON() ([]byte, error) {
	return json.Marshal(d.String())
}

// UnmarshalJSON decodes an ISO-8601 "YYYY-MM-DD" string and validates it.
func (d *CalendarDate) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return NewValidationError("date_json_invalid", "calendar date must be a %q string: %v", "YYYY-MM-DD", err)
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return NewValidationError("date_json_invalid", "invalid calendar date %q: %v", s, err)
	}
	y, m, day := t.Date()
	*d = CalendarDate{Year: y, Month: m, Day: day}
	return d.Validate()
}

// daysFromCivil implements Howard Hinnant's days_from_civil algorithm: the
// number of days since 1970-01-01 for a proleptic Gregorian date. Pure
// integer arithmetic; years 1..9999 are all handled without float math.
func daysFromCivil(y int, m time.Month, d int) int64 {
	mm := int(m)
	if mm <= 2 {
		y--
	}
	era := int64(y / 400) // y >= 0 for the supported era after the February shift
	yoe := int64(y) - era*400
	doy := int64((153*(mm+mapThree(mm))+2)/5 + d - 1)
	doe := yoe*365 + yoe/4 - yoe/100 + doy
	return era*146097 + doe - 719468
}

func mapThree(m int) int {
	if m > 2 {
		return -3
	}
	return 9
}

// civilFromDays is the inverse of daysFromCivil (Hinnant's civil_from_days).
func civilFromDays(z int64) CalendarDate {
	z += 719468
	era := z / 146097
	doe := z - era*146097
	yoe := (doe - doe/1460 + doe/36524 - doe/146096) / 365
	y := int(yoe) + int(era)*400
	doy := doe - (365*yoe + yoe/4 - yoe/100)
	mp := (5*doy + 2) / 153
	day := doy - (153*mp+2)/5 + 1
	month := mp
	if mp >= 10 {
		month -= 9
	} else {
		month += 3
	}
	if month <= 2 {
		y++
	}
	return CalendarDate{Year: y, Month: time.Month(month), Day: int(day)}
}

// DateRange is a closed interval [From, To] of calendar dates, inclusive on
// both ends. It models effective/applicability windows of domain rules.
type DateRange struct {
	From CalendarDate `json:"from"`
	To   CalendarDate `json:"to"`
}

// NewDateRange validates both endpoints and requires From <= To.
func NewDateRange(from, to CalendarDate) (DateRange, error) {
	r := DateRange{From: from, To: to}
	if err := r.Validate(); err != nil {
		return DateRange{}, err
	}
	return r, nil
}

// Validate checks endpoints and ordering.
func (r DateRange) Validate() error {
	if err := r.From.Validate(); err != nil {
		return err
	}
	if err := r.To.Validate(); err != nil {
		return err
	}
	if r.From.After(r.To) {
		return NewValidationError("date_range_order", "date range From (%s) must not be after To (%s)", r.From, r.To)
	}
	return nil
}

// Contains reports whether d lies within the range (inclusive).
func (r DateRange) Contains(d CalendarDate) bool {
	return d.OnOrAfter(r.From) && d.OnOrBefore(r.To)
}

// Overlaps reports whether the two ranges share at least one date.
func (r DateRange) Overlaps(o DateRange) bool {
	return r.From.OnOrBefore(o.To) && o.From.OnOrBefore(r.To)
}

// Intersection returns the overlapping portion of two ranges and whether one
// exists.
func (r DateRange) Intersection(o DateRange) (DateRange, bool) {
	from := maxDate(r.From, o.From)
	to := minDate(r.To, o.To)
	if from.After(to) {
		return DateRange{}, false
	}
	return DateRange{From: from, To: to}, true
}

func maxDate(a, b CalendarDate) CalendarDate {
	if a.After(b) {
		return a
	}
	return b
}

func minDate(a, b CalendarDate) CalendarDate {
	if a.Before(b) {
		return a
	}
	return b
}

// Days returns the inclusive day count of the range (>= 1).
func (r DateRange) Days() int64 {
	return DaysBetween(r.From, r.To) + 1
}

// Dates enumerates every date in the range in ascending order. Ranges longer
// than MaxExpandDays are rejected to bound work.
func (r DateRange) Dates() ([]CalendarDate, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	if r.Days() > MaxExpandDays {
		return nil, ErrDateRangeTooLarge
	}
	out := make([]CalendarDate, 0, r.Days())
	d := r.From
	for d.OnOrBefore(r.To) {
		out = append(out, d)
		next, err := d.AddDays(1)
		if err != nil {
			return nil, err
		}
		d = next
	}
	return out, nil
}

// String renders the range as "From..To".
func (r DateRange) String() string {
	return r.From.String() + ".." + r.To.String()
}

// StayPeriod models an accommodation stay using booking semantics:
// CheckIn is inclusive and CheckOut is exclusive. June 10 to June 13 is
// exactly three nights (10, 11, 12).
type StayPeriod struct {
	CheckIn  CalendarDate `json:"check_in"`
	CheckOut CalendarDate `json:"check_out"`
}

// NewStayPeriod validates endpoints and requires CheckOut strictly after
// CheckIn (at least one night).
func NewStayPeriod(checkIn, checkOut CalendarDate) (StayPeriod, error) {
	s := StayPeriod{CheckIn: checkIn, CheckOut: checkOut}
	if err := s.Validate(); err != nil {
		return StayPeriod{}, err
	}
	return s, nil
}

// Validate checks endpoints and the exclusive check-out ordering rule.
func (s StayPeriod) Validate() error {
	if err := s.CheckIn.Validate(); err != nil {
		return err
	}
	if err := s.CheckOut.Validate(); err != nil {
		return err
	}
	if !s.CheckOut.After(s.CheckIn) {
		return NewValidationError("stay_period_order",
			"check-out (%s) must be strictly after check-in (%s); check-in is inclusive, check-out is exclusive", s.CheckOut, s.CheckIn)
	}
	return nil
}

// Nights returns the number of nights (check-in inclusive, check-out
// exclusive). June 10 to June 13 yields 3.
func (s StayPeriod) Nights() int64 {
	return DaysBetween(s.CheckIn, s.CheckOut)
}

// NightDates enumerates the local calendar dates of the stay's nights in
// ascending order: [CheckIn, CheckOut).
func (s StayPeriod) NightDates() ([]CalendarDate, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	if s.Nights() > MaxExpandDays {
		return nil, ErrDateRangeTooLarge
	}
	out := make([]CalendarDate, 0, s.Nights())
	d := s.CheckIn
	for d.Before(s.CheckOut) {
		out = append(out, d)
		next, err := d.AddDays(1)
		if err != nil {
			return nil, err
		}
		d = next
	}
	return out, nil
}

// NightRange returns the stay's nights as an inclusive date range
// [CheckIn, CheckOut-1].
func (s StayPeriod) NightRange() (DateRange, error) {
	if err := s.Validate(); err != nil {
		return DateRange{}, err
	}
	last, err := s.CheckOut.AddDays(-1)
	if err != nil {
		return DateRange{}, err
	}
	return NewDateRange(s.CheckIn, last)
}

// String renders the stay as "check-in/check-out".
func (s StayPeriod) String() string {
	return s.CheckIn.String() + "/" + s.CheckOut.String()
}
