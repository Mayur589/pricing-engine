package bond

import (
	"math/rand/v2"
	"testing"
	"time"

	"github.com/cockroachdb/apd/v3"
)

func TestAdjustedPaymentsCanShareACalendarDate(t *testing.T) {
	start := parseScheduleTestDate(t, "2025-01-30")
	maturity := parseScheduleTestDate(t, "2025-03-31")
	periods, err := GenerateSchedule(start, maturity, 1, ScheduleRoll{Convention: DayOfMonth, Day: 30}, StubTerms{Convention: ShortLast})
	if err != nil {
		t.Fatal(err)
	}
	calendar := weekdayTestCalendar(t, "2025-01-01", "2025-12-31")
	periods, err = AdjustPaymentDates(periods, calendar, Following)
	if err != nil {
		t.Fatal(err)
	}
	settlement := parseScheduleTestDate(t, "2025-03-28")
	flows, err := CashFlows(periods, Act365F, settlement, apd.New(1000, 0), apd.New(5, -2), nil)
	if err != nil || len(flows.Events) != 3 {
		t.Fatalf("cash flows = %+v, %v, want the two colliding coupons and the redemption", flows, err)
	}
	for i, event := range flows.Events {
		typ := CouponPayment
		if i == 2 {
			typ = PrincipalPayment
		}
		if event.Type != typ || event.PaymentDate != maturity || event.PeriodIndex != min(i+1, 2) || !event.Entitled() {
			t.Errorf("unexpected event %d on shared payment date: %+v", i, event)
		}
	}
	flows, err = CashFlows(periods, Act365F, maturity, apd.New(1000, 0), apd.New(5, -2), nil)
	if err != nil || len(flows.Events) != 0 || flows.OutstandingPrincipal.Sign() != 0 {
		t.Errorf("settlement on shared payment date = %+v, %v, want all payments retired", flows, err)
	}
}

func TestSeededScheduleAndPricingInvariants(t *testing.T) {
	random := rand.New(rand.NewPCG(37, 2025))
	for sample := range 24 {
		rollDay := 1 + random.IntN(28)
		issue := time.Date(2000+random.IntN(38), time.Month(1+random.IntN(12)), rollDay, 0, 0, 0, 0, time.UTC)
		frequency := []int{1, 3, 6, 12}[random.IntN(4)]
		count := 2 + random.IntN(8)
		start := parseScheduleTestDate(t, issue.Format(time.DateOnly))
		end := parseScheduleTestDate(t, issue.AddDate(0, frequency*count, 0).Format(time.DateOnly))
		periods, err := RegularSchedule(start, end, frequency, ScheduleRoll{Convention: DayOfMonth, Day: rollDay})
		if err != nil || len(periods) != count {
			t.Fatalf("sample %d has %d periods, want %d: %v", sample, len(periods), count, err)
		}
		boundary := start
		for _, period := range periods {
			if period.Start != boundary || period.End.Compare(period.Start) <= 0 {
				t.Fatalf("sample %d has noncontiguous or empty period %+v", sample, period)
			}
			boundary = period.End
		}
		if boundary != end {
			t.Fatalf("sample %d ends at %s, want %s", sample, boundary, end)
		}
		face := apd.New(int64(1000+random.IntN(6000)), 0)
		rate := apd.New(int64(25+random.IntN(600)), -4)
		settlement := parseScheduleTestDate(t, issue.AddDate(0, 0, 1).Format(time.DateOnly))
		flows, err := AmortizingCashFlows(periods, Act365F, settlement, face, []CouponRateStep{{start, rate}},
			[]PrincipalRepayment{{periods[count/2-1].End, apd.New(int64(1+random.IntN(900)), 0)}}, apd.New(102, -2))
		if err != nil {
			t.Fatal(err)
		}
		var retired apd.Decimal
		for _, event := range flows.Events {
			if event.Type == PrincipalPayment {
				if _, err := apd.BaseContext.Add(&retired, &retired, event.PrincipalRetired); err != nil {
					t.Fatal(err)
				}
			}
		}
		if retired.Cmp(face) != 0 {
			t.Errorf("sample %d retires %s, want exactly %s", sample, &retired, face)
		}
		var previous *apd.Decimal
		for _, yield := range []int64{-5, 0, 10} {
			quote, err := flows.PriceYield(YieldPriceOptions{AnnualYield: apd.New(yield, -2), Convention: PeriodicAct365F, CompoundsPerYear: 2})
			if err != nil {
				t.Fatal(err)
			}
			if previous != nil && quote.DirtyPer100.Cmp(previous) >= 0 {
				t.Errorf("sample %d dirty quote increased to %s from %s", sample, quote.DirtyPer100, previous)
			}
			var clean apd.Decimal
			if _, err := workingContext.Sub(&clean, quote.DirtyPer100, quote.AccruedPer100); err != nil || clean.Cmp(quote.CleanPer100) != 0 {
				t.Errorf("sample %d dirty minus accrued = %s, want %s, error %v", sample, &clean, quote.CleanPer100, err)
			}
			previous = quote.DirtyPer100
		}
	}
}
