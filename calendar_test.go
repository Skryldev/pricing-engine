package pricing

import (
	"encoding/json"
	"testing"
	"time"
)

func mustDate(t *testing.T, y int, m time.Month, d int) CalendarDate {
	t.Helper()
	c, err := NewCalendarDate(y, m, d)
	if err != nil {
		t.Fatalf("NewCalendarDate(%d,%d,%d): %v", y, m, d, err)
	}
	return c
}

func mustRange(t *testing.T, from, to CalendarDate) DateRange {
	t.Helper()
	r, err := NewDateRange(from, to)
	if err != nil {
		t.Fatalf("NewDateRange(%s..%s): %v", from, to, err)
	}
	return r
}

func TestCalendarDateValidation(t *testing.T) {
	valid := []struct {
		y int
		m time.Month
		d int
	}{
		{1970, time.January, 1}, {2024, time.February, 29}, {2000, time.February, 29},
		{1900, time.February, 28}, {2026, time.December, 3}, {1, time.January, 1}, {9999, time.December, 31},
	}
	for _, c := range valid {
		if _, err := NewCalendarDate(c.y, c.m, c.d); err != nil {
			t.Errorf("expected valid %04d-%02d-%02d, got %v", c.y, c.m, c.d, err)
		}
	}
	invalid := []struct {
		y int
		m time.Month
		d int
	}{
		{2026, time.February, 30}, {2026, time.February, 29}, {2026, time.April, 31},
		{2026, time.Month(0), 10}, {2026, time.Month(13), 10}, {2026, time.January, 0},
		{0, time.January, 1}, {10000, time.January, 1}, {-1, time.March, 5},
	}
	for _, c := range invalid {
		if _, err := NewCalendarDate(c.y, c.m, c.d); err == nil {
			t.Errorf("expected invalid %04d-%02d-%02d to be rejected", c.y, c.m, c.d)
		}
	}
}

func TestCivilRoundTrip(t *testing.T) {
	// Known epoch anchor: 1970-01-01 is ordinal 0 and a Thursday.
	d := mustDate(t, 1970, time.January, 1)
	if DaysBetween(d, d) != 0 {
		t.Fatal("epoch day must be 0")
	}
	if d.Weekday() != time.Thursday {
		t.Fatalf("1970-01-01 must be Thursday, got %s", d.Weekday())
	}
	// Known weekday anchors.
	if mustDate(t, 2000, time.January, 1).Weekday() != time.Saturday {
		t.Fatal("2000-01-01 must be Saturday")
	}
	if mustDate(t, 2026, time.December, 3).Weekday() != time.Thursday {
		t.Fatal("2026-12-03 must be Thursday")
	}
	// Round-trip every day across leap and non-leap year boundaries.
	start := mustDate(t, 2023, time.December, 25)
	for i := 0; i < 800; i++ {
		cur, err := start.AddDays(i)
		if err != nil {
			t.Fatalf("AddDays(%d): %v", i, err)
		}
		if DaysBetween(start, cur) != int64(i) {
			t.Fatalf("DaysBetween drifted at %d: got %d", i, DaysBetween(start, cur))
		}
	}
}

func TestAddDaysBoundaries(t *testing.T) {
	// Leap-year February.
	feb28 := mustDate(t, 2024, time.February, 28)
	mar1, err := feb28.AddDays(2)
	if err != nil {
		t.Fatal(err)
	}
	if mar1.Month != time.March || mar1.Day != 1 {
		t.Fatalf("2024-02-28 + 2 days = %s, want 2024-03-01", mar1)
	}
	// Non-leap year: Feb 28 + 1 = Mar 1.
	nonLeap := mustDate(t, 2023, time.February, 28)
	next, _ := nonLeap.AddDays(1)
	if next.Month != time.March || next.Day != 1 {
		t.Fatalf("2023-02-28 + 1 day = %s, want 2023-03-01", next)
	}
	// Year boundary.
	dec31 := mustDate(t, 2025, time.December, 31)
	jan1, _ := dec31.AddDays(1)
	if jan1.Year != 2026 || jan1.Month != time.January || jan1.Day != 1 {
		t.Fatalf("year boundary broken: %s", jan1)
	}
	// Negative shift.
	back, _ := jan1.AddDays(-1)
	if back != dec31 {
		t.Fatalf("negative AddDays broken: %s", back)
	}
	// Era bounds.
	if _, err := mustDate(t, 1, time.January, 1).AddDays(-1); err == nil {
		t.Fatal("expected error before year 1")
	}
}

func TestStayPeriodThreeNights(t *testing.T) {
	// Spec example: June 10 to June 13 is exactly three nights.
	in := mustDate(t, 2026, time.June, 10)
	out := mustDate(t, 2026, time.June, 13)
	stay, err := NewStayPeriod(in, out)
	if err != nil {
		t.Fatal(err)
	}
	if stay.Nights() != 3 {
		t.Fatalf("June 10..13 must be 3 nights, got %d", stay.Nights())
	}
	nights, err := stay.NightDates()
	if err != nil {
		t.Fatal(err)
	}
	want := []CalendarDate{in, in.AddDays1(t, 1), in.AddDays1(t, 2)}
	for i := range want {
		if nights[i] != want[i] {
			t.Fatalf("night %d = %s, want %s", i, nights[i], want[i])
		}
	}
	nr, err := stay.NightRange()
	if err != nil {
		t.Fatal(err)
	}
	if !nr.To.EqualDate(out.AddDays1(t, -1)) || !nr.From.EqualDate(in) {
		t.Fatalf("night range = %s, want 2026-06-10..2026-06-12", nr)
	}
	// Zero-night stay is rejected (check-out exclusive).
	if _, err := NewStayPeriod(in, in); err == nil {
		t.Fatal("check-out equal to check-in must be rejected")
	}
}

// small helpers to keep the test readable
func (d CalendarDate) AddDays1(t *testing.T, n int) CalendarDate {
	t.Helper()
	res, err := d.AddDays(n)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func (d CalendarDate) EqualDate(o CalendarDate) bool { return d == o }

func TestDateRangeOps(t *testing.T) {
	a := mustRange(t, mustDate(t, 2026, time.March, 1), mustDate(t, 2026, time.March, 10))
	b := mustRange(t, mustDate(t, 2026, time.March, 5), mustDate(t, 2026, time.March, 15))
	if !a.Overlaps(b) || !b.Overlaps(a) {
		t.Fatal("ranges must overlap")
	}
	ix, ok := a.Intersection(b)
	if !ok || !ix.From.EqualDate(mustDate(t, 2026, time.March, 5)) || !ix.To.EqualDate(mustDate(t, 2026, time.March, 10)) {
		t.Fatalf("intersection = %s", ix)
	}
	if ix.Days() != 6 {
		t.Fatalf("inclusive day count = %d, want 6", ix.Days())
	}
	c := mustRange(t, mustDate(t, 2026, time.April, 1), mustDate(t, 2026, time.April, 2))
	if a.Overlaps(c) {
		t.Fatal("ranges must not overlap")
	}
	if _, ok := a.Intersection(c); ok {
		t.Fatal("disjoint ranges must not intersect")
	}
	if !a.Contains(mustDate(t, 2026, time.March, 1)) || !a.Contains(mustDate(t, 2026, time.March, 10)) {
		t.Fatal("range must be inclusive on both ends")
	}
	if _, err := NewDateRange(mustDate(t, 2026, time.March, 10), mustDate(t, 2026, time.March, 1)); err == nil {
		t.Fatal("reversed range must be rejected")
	}
}

func TestDateRangeEnumerationCap(t *testing.T) {
	long := mustRange(t, mustDate(t, 2000, time.January, 1), mustDate(t, 2020, time.January, 1))
	if long.Days() <= MaxExpandDays {
		t.Fatalf("test range must exceed the cap, got %d", long.Days())
	}
	if _, err := long.Dates(); err == nil {
		t.Fatal("expected ErrDateRangeTooLarge")
	}
}

func TestDateFromTimeTimezone(t *testing.T) {
	tehran := time.FixedZone("Asia/Tehran", 12600) // UTC+03:30
	// 2026-03-24 21:30 UTC is already 2026-03-25 in Tehran.
	inst := time.Date(2026, time.March, 24, 21, 30, 0, 0, time.UTC)
	local := DateFromTime(inst.In(tehran))
	if local.Year != 2026 || local.Month != time.March || local.Day != 25 {
		t.Fatalf("Tehran local date = %s, want 2026-03-25", local)
	}
	utc := DateFromTime(inst.In(time.UTC))
	if utc.Day != 24 {
		t.Fatalf("UTC date = %s, want 2026-03-24", utc)
	}
}

func TestCalendarJSONRoundTrip(t *testing.T) {
	d := mustDate(t, 2026, time.March, 21)
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `"2026-03-21"` {
		t.Fatalf("JSON = %s", raw)
	}
	var back CalendarDate
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back != d {
		t.Fatalf("round trip = %s", back)
	}
	if err := json.Unmarshal([]byte(`"2026-02-30"`), &back); err == nil {
		t.Fatal("invalid JSON date must be rejected")
	}
	if err := json.Unmarshal([]byte(`"not-a-date"`), &back); err == nil {
		t.Fatal("garbage JSON date must be rejected")
	}
}

func TestDateCompareHelpers(t *testing.T) {
	a := mustDate(t, 2026, time.March, 10)
	b := mustDate(t, 2026, time.March, 11)
	c := mustDate(t, 2026, time.March, 10)
	if !a.Before(b) || b.Before(a) || a.After(a) {
		t.Fatal("compare helpers broken")
	}
	if !a.OnOrBefore(c) || !a.OnOrAfter(c) {
		t.Fatal("inclusive compare broken")
	}
}

func TestStayPeriodJSON(t *testing.T) {
	stay := StayPeriod{CheckIn: mustDate(t, 2026, time.June, 10), CheckOut: mustDate(t, 2026, time.June, 13)}
	raw, err := json.Marshal(stay)
	if err != nil {
		t.Fatal(err)
	}
	var back StayPeriod
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back != stay {
		t.Fatalf("stay round trip = %s", back)
	}
}

func FuzzCalendarDateArithmetic(f *testing.F) {
	f.Add(2026, 3, 21, 30)
	f.Add(2024, 2, 29, 1)
	f.Add(1970, 1, 1, 0)
	f.Add(1, 1, 1, -1)
	f.Add(9999, 12, 31, 1)
	f.Fuzz(func(t *testing.T, year, month, day, shift int) {
		if year < 1 || year > 9999 || month < 1 || month > 12 || day < 1 || day > 31 || shift < -2000 || shift > 2000 {
			return
		}
		d, err := NewCalendarDate(year, time.Month(month), day)
		if err != nil {
			return // invalid dates rejected deterministically
		}
		// Round-trip through the civil ordinal must be exact.
		if DaysBetween(d, d) != 0 {
			t.Fatalf("self distance nonzero for %s", d)
		}
		fwd, err := d.AddDays(shift)
		if err == nil {
			back, err := fwd.AddDays(-shift)
			if err != nil || back != d {
				t.Fatalf("AddDays not invertible: %s +%d -> %s -> %s", d, shift, fwd, back)
			}
			// Distances must be exact and monotonic in shift.
			if DaysBetween(d, fwd) != int64(shift) {
				t.Fatalf("distance drift: %s -> %s = %d, want %d", d, fwd, DaysBetween(d, fwd), shift)
			}
			if shift > 0 && !fwd.After(d) {
				t.Fatalf("positive shift must move forward: %s -> %s", d, fwd)
			}
		} else if shift == 0 {
			t.Fatalf("zero shift must never fail: %v", err)
		}
		// Weekday must be a valid value.
		if d.Weekday() < time.Sunday || d.Weekday() > time.Saturday {
			t.Fatalf("invalid weekday %s for %s", d.Weekday(), d)
		}
	})
}
