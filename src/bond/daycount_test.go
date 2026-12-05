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

func TestYearFractionThirty360(t *testing.T) {
	eom := ScheduleRoll{Convention: EndOfMonth}
	day31 := ScheduleRoll{Convention: DayOfMonth, Day: 31}
	for _, tc := range []struct {
		name, start, end, maturity string
		convention                 DayCount
		frequency, days            int
		roll                       ScheduleRoll
	}{
		{"European February end", "2025-01-31", "2025-02-28", "2025-02-28", ThirtyE360, 1, 28, eom},
		{"ISDA ordinary February end", "2025-01-31", "2025-02-28", "2025-03-31", ThirtyE360ISDA, 1, 30, eom},
		{"ISDA February maturity", "2025-01-31", "2025-02-28", "2025-02-28", ThirtyE360ISDA, 1, 28, eom},
		{"ISDA February start", "2025-02-28", "2025-03-31", "2025-03-31", ThirtyE360ISDA, 1, 30, eom},
		{"ISDA leap-day maturity", "2024-01-31", "2024-02-29", "2024-02-29", ThirtyE360ISDA, 1, 29, eom},
		{"US month end with EOM roll", "2025-02-28", "2025-03-31", "2025-03-31", ThirtyU360, 1, 30, eom},
		{"US month end with day-31 roll", "2025-02-28", "2025-03-31", "2025-03-31", ThirtyU360, 1, 33, day31},
		{"US two February ends with EOM roll", "2024-02-29", "2025-02-28", "2025-02-28", ThirtyU360, 12, 360, eom},
		{"US two February ends with day-31 roll", "2024-02-29", "2025-02-28", "2025-02-28", ThirtyU360, 12, 359, day31},
		{"US February end only", "2025-01-31", "2025-02-28", "2025-02-28", ThirtyU360, 1, 28, eom},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := parseScheduleTestDate(t, tc.start)
			end := parseScheduleTestDate(t, tc.end)
			maturity := parseScheduleTestDate(t, tc.maturity)
			periods, err := RegularSchedule(start, maturity, tc.frequency, tc.roll)
			if err != nil {
				t.Fatal(err)
			}
			period := periods[0]
			got, err := period.YearFraction(tc.convention, start, end)
			if err != nil {
				t.Fatal(err)
			}
			var want apd.Decimal
			if _, err := workingContext.Quo(&want, apd.New(int64(tc.days), 0), apd.New(360, 0)); err != nil {
				t.Fatal(err)
			}
			if got.Cmp(&want) != 0 {
				t.Errorf("year fraction = %s, want %d/360 (%s)", got, tc.days, &want)
			}
			if zero, err := period.YearFraction(tc.convention, end, end); err != nil || zero.Sign() != 0 {
				t.Errorf("equal dates = (%v, %v), want zero", zero, err)
			}
			if _, err := period.YearFraction(tc.convention, end, start); err == nil {
				t.Error("reversed dates succeeded")
			}
		})
	}
}

func TestYearFractionThirty360RequiresContext(t *testing.T) {
	start := parseScheduleTestDate(t, "2025-01-31")
	end := parseScheduleTestDate(t, "2025-02-28")
	period := CouponPeriod{DateInterval: DateInterval{Start: start, End: end}}
	for _, convention := range []DayCount{ThirtyU360, ThirtyE360ISDA} {
		if _, err := YearFraction(convention, start, end); err == nil {
			t.Errorf("%s without a coupon period succeeded", convention)
		}
		if _, err := period.YearFraction(convention, start, end); err == nil {
			t.Errorf("%s with missing schedule context succeeded", convention)
		}
	}
}

func TestCashFlowsThirtyE360ISDAUsesContractualMaturity(t *testing.T) {
	start := parseScheduleTestDate(t, "2025-01-31")
	maturity := parseScheduleTestDate(t, "2025-02-28")
	calendar := weekdayTestCalendar(t, "2025-01-01", "2025-12-31", maturity)
	periods, err := RegularSchedule(start, maturity, 1, ScheduleRoll{Convention: EndOfMonth})
	if err != nil {
		t.Fatal(err)
	}
	periods, err = AdjustPaymentDates(periods, calendar, Following)
	if err != nil {
		t.Fatal(err)
	}
	audit, err := CashFlows(periods, ThirtyE360ISDA, maturity, apd.New(360, 0), apd.New(1, 0), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(audit.Events) != 2 || audit.Events[0].PaymentDate.String() != "2025-03-03" {
		t.Fatalf("future events = %+v, want coupon and principal on March 3", audit.Events)
	}
	if want := apd.New(28, 0); audit.Events[0].Amount.Cmp(want) != 0 || audit.AccruedAmount.Cmp(want) != 0 {
		t.Errorf("coupon = %s and accrued = %s, want 28 for both", audit.Events[0].Amount, audit.AccruedAmount)
	}
}
