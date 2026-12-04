package bond

import (
	"slices"
	"testing"

	"github.com/cockroachdb/apd/v3"
)

func TestYearFraction(t *testing.T) {
	start, err := ParseDate("2025-01-02")
	if err != nil {
		t.Fatal(err)
	}
	end, err := ParseDate("2025-04-02")
	if err != nil {
		t.Fatal(err)
	}
	if got := start.DaysUntil(end); got != 90 {
		t.Fatalf("date difference = %d, want 90", got)
	}

	for _, tc := range []struct {
		convention DayCount
		want       string
	}{
		{Act360, "0.25"},
		{Act365F, "0.246575342465753424657534246575342465753425"},
		{ActActISDA, "0.246575342465753424657534246575342465753425"},
	} {
		t.Run(string(tc.convention), func(t *testing.T) {
			fraction, err := YearFraction(tc.convention, start, end)
			if err != nil {
				t.Fatal(err)
			}
			want, _, err := apd.NewFromString(tc.want)
			if err != nil {
				t.Fatal(err)
			}
			if fraction.Cmp(want) != 0 {
				t.Errorf("year fraction = %s, want %s", fraction.Text('f'), tc.want)
			}

			zero, err := YearFraction(tc.convention, start, start)
			if err != nil || zero.Text('f') != "0" {
				t.Errorf("year fraction for equal dates = (%v, %v), want zero", zero, err)
			}
			if _, err := YearFraction(tc.convention, end, start); err == nil {
				t.Error("year fraction for reversed dates succeeded")
			}
		})
	}

	if _, err := YearFraction(DayCount("UNKNOWN"), start, end); err == nil {
		t.Error("year fraction for unknown convention succeeded")
	}
}

func TestYearFractionActualActualISDA(t *testing.T) {
	for _, tc := range []struct {
		name, start, end, want string
	}{
		{"enter leap year", "2023-12-31", "2024-01-02", "0.00547196646455573021932779399655662849015644"},
		{"leave leap year", "2024-12-31", "2025-01-02", "0.00547196646455573021932779399655662849015644"},
		{"include leap day", "2024-02-28", "2024-03-02", "0.00819672131147540983606557377049180327868852"},
		{"century divisible by 400", "2000-01-01", "2001-01-01", "1"},
		// The two 1/365 segments are rounded before they are added.
		{"non-leap century", "2099-12-31", "2100-01-02", "0.00547945205479452054794520547945205479452054"},
		{"two complete years", "2023-01-01", "2025-01-01", "2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start, end := parseScheduleTestDate(t, tc.start), parseScheduleTestDate(t, tc.end)
			got, err := YearFraction(ActActISDA, start, end)
			if err != nil {
				t.Fatal(err)
			}
			want, _, err := apd.NewFromString(tc.want)
			if err != nil {
				t.Fatal(err)
			}
			if got.Cmp(want) != 0 {
				t.Errorf("year fraction = %s, want %s", got.Text('f'), tc.want)
			}
		})
	}
}

func TestCouponYearFractionActualActualICMA(t *testing.T) {
	start := parseScheduleTestDate(t, "2023-06-30")
	maturity := parseScheduleTestDate(t, "2025-02-28")
	periods, err := GenerateSchedule(start, maturity, 6, ScheduleRoll{Convention: EndOfMonth}, StubTerms{Convention: LongFirst})
	if err != nil {
		t.Fatal(err)
	}
	first := periods[0]
	for _, tc := range []struct {
		name string
		end  Date
		want string
	}{
		{"full long first coupon", first.End, "0.668478260869565217391304347826086956521739"},
		{"partial long first coupon", parseScheduleTestDate(t, "2023-08-31"), "0.168478260869565217391304347826086956521739"},
		{"equal dates", first.Start, "0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := first.YearFraction(ActActICMA, first.Start, tc.end)
			if err != nil {
				t.Fatal(err)
			}
			want, _, err := apd.NewFromString(tc.want)
			if err != nil {
				t.Fatal(err)
			}
			if got.Cmp(want) != 0 {
				t.Errorf("year fraction = %s, want %s", got.Text('f'), tc.want)
			}
		})
	}

	if len(periods) != 3 || periods[1].Start.DaysUntil(periods[1].End) == periods[2].Start.DaysUntil(periods[2].End) {
		t.Fatal("fixture needs two regular periods of different day counts")
	}
	for _, period := range periods[1:] {
		got, err := period.YearFraction(ActActICMA, period.Start, period.End)
		if err != nil || got.Cmp(apd.New(5, -1)) != 0 {
			t.Errorf("regular coupon %d year fraction = (%v, %v), want 0.5", period.Index, got, err)
		}
	}
}

func TestCouponYearFractionICMARejectsInvalidContext(t *testing.T) {
	start := parseScheduleTestDate(t, "2023-06-30")
	maturity := parseScheduleTestDate(t, "2024-02-29")
	periods, err := GenerateSchedule(start, maturity, 6, ScheduleRoll{Convention: EndOfMonth}, StubTerms{Convention: LongFirst})
	if err != nil {
		t.Fatal(err)
	}
	period := periods[0]
	if _, err := YearFraction(ActActICMA, start, maturity); err == nil {
		t.Error("ICMA calculation without a coupon period succeeded")
	}
	if _, err := period.YearFraction(ActActICMA, maturity, start); err == nil {
		t.Error("ICMA calculation with reversed dates succeeded")
	}
	for _, tc := range []struct {
		name   string
		change func(*CouponPeriod)
	}{
		{"missing references", func(p *CouponPeriod) { p.ReferencePeriods = nil }},
		{"uncovered start", func(p *CouponPeriod) { p.ReferencePeriods = p.ReferencePeriods[1:] }},
		{"uncovered end", func(p *CouponPeriod) { p.ReferencePeriods = p.ReferencePeriods[:1] }},
		{"gap", func(p *CouponPeriod) { p.ReferencePeriods[1].Start.dayIndex++ }},
		{"overlap", func(p *CouponPeriod) { p.ReferencePeriods[1].Start.dayIndex-- }},
		{"invalid frequency", func(p *CouponPeriod) { p.FrequencyMonths = 5 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			invalid := period
			invalid.ReferencePeriods = slices.Clone(period.ReferencePeriods)
			tc.change(&invalid)
			if _, err := invalid.YearFraction(ActActICMA, start, maturity); err == nil {
				t.Error("ICMA calculation with invalid context succeeded")
			}
		})
	}
}
