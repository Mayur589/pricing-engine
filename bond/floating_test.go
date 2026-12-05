package bond

import (
	"strings"
	"testing"

	"github.com/cockroachdb/apd/v3"
)

func TestFloatingCashFlowsPublishedFixing(t *testing.T) {
	start := parseScheduleTestDate(t, "2025-01-02")
	end := parseScheduleTestDate(t, "2025-04-02")
	periods := floatingTestPeriods(t, start, end)
	calendar := weekdayTestCalendar(t, "2024-12-01", "2025-12-31")
	for _, tc := range []struct {
		name              string
		fixing            int64 // Basis points.
		gearing           *apd.Decimal
		floor, cap        *apd.Decimal
		wantRate, wantPay *apd.Decimal
	}{
		{"spread", 400, nil, nil, nil, apd.New(45, -3), apd.New(1125, -2)},
		{"gearing then spread", 400, apd.New(15, -1), nil, nil, apd.New(65, -3), apd.New(1625, -2)},
		{"floor binds", 400, nil, apd.New(5, -2), apd.New(6, -2), apd.New(5, -2), apd.New(125, -1)},
		{"cap binds", 400, nil, apd.New(4, -2), apd.New(43, -3), apd.New(43, -3), apd.New(1075, -2)},
		{"neither bound binds", 400, nil, apd.New(4, -2), apd.New(5, -2), apd.New(45, -3), apd.New(1125, -2)},
		{"signed coupon", -400, nil, nil, nil, apd.New(-35, -3), apd.New(-875, -2)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := floatingTestMarket(t, start, end, Fixing{"USD-INDEX", start, apd.New(tc.fixing, -4), start.utcMidnight()})
			terms := FloatingCouponTerms{Currency: "USD", IndexID: "USD-INDEX", FixingCalendar: calendar,
				Gearing: tc.gearing, Spread: apd.New(5, -3), Floor: tc.floor, Cap: tc.cap}
			result, err := FloatingCashFlows(periods, Act360, start, apd.New(1000, 0), terms, nil, nil, snapshot)
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Events) != 2 || result.Events[0].Type != CouponPayment || result.Events[1].Type != PrincipalPayment {
				t.Fatalf("events = %+v, want one coupon and principal", result.Events)
			}
			coupon := result.Events[0]
			if coupon.FixingDate == nil || *coupon.FixingDate != start || coupon.RateSource != FixingRate {
				t.Errorf("coupon source = %s on %v, want FIXING on %s", coupon.RateSource, coupon.FixingDate, start)
			}
			if coupon.AnnualRate.Cmp(tc.wantRate) != 0 || coupon.Amount.Cmp(tc.wantPay) != 0 || coupon.YearFraction.Cmp(apd.New(25, -2)) != 0 {
				t.Errorf("coupon rate = %s and amount = %s over %s years, want %s and %s over 0.25 years", coupon.AnnualRate, coupon.Amount, coupon.YearFraction, tc.wantRate, tc.wantPay)
			}
		})
	}
}

func TestFloatingCashFlowsFixingCalendarAndAccruedInterest(t *testing.T) {
	start := parseScheduleTestDate(t, "2025-01-05") // Sunday.
	end := parseScheduleTestDate(t, "2025-04-05")
	settlement := parseScheduleTestDate(t, "2025-01-23")
	fixingDate := parseScheduleTestDate(t, "2025-01-01")
	closedFriday := parseScheduleTestDate(t, "2025-01-03")
	calendar := weekdayTestCalendar(t, "2024-12-01", "2025-12-31", closedFriday)
	periods := floatingTestPeriods(t, start, end)
	snapshot := floatingTestMarket(t, start, end, Fixing{"USD-INDEX", fixingDate, apd.New(4, -2), fixingDate.utcMidnight()})
	terms := FloatingCouponTerms{Currency: "USD", IndexID: "USD-INDEX", FixingCalendar: calendar, FixingLagBusinessDays: 1, Spread: apd.New(5, -3)}
	result, err := FloatingCashFlows(periods, Act360, settlement, apd.New(1000, 0), terms, nil, nil, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if coupon := result.Events[0]; coupon.FixingDate == nil || *coupon.FixingDate != fixingDate || result.AccruedAmount.Cmp(apd.New(225, -2)) != 0 {
		t.Errorf("fixing date = %v and accrued = %s, want preceding anchor Jan 2, then lag to Jan 1 and 2.25 accrued", coupon.FixingDate, result.AccruedAmount)
	}
}

func TestFloatingCashFlowsRequiresOnlyOutstandingFixings(t *testing.T) {
	start := parseScheduleTestDate(t, "2025-01-02")
	firstPayment := parseScheduleTestDate(t, "2025-04-02")
	maturity := parseScheduleTestDate(t, "2025-07-02")
	periods := floatingTestPeriods(t, start, maturity)
	terms := FloatingCouponTerms{Currency: "USD", IndexID: "USD-INDEX", FixingCalendar: weekdayTestCalendar(t, "2025-01-01", "2025-12-31")}
	face := apd.New(1000, 0)
	missing := floatingTestMarket(t, firstPayment, maturity)
	if _, err := FloatingCashFlows(periods, Act360, firstPayment, face, terms, nil, nil, missing); err == nil || !strings.HasPrefix(err.Error(), "MISSING_FIXING:") {
		t.Fatalf("missing same-day fixing returned %v, want MISSING_FIXING", err)
	}
	snapshot := floatingTestMarket(t, firstPayment, maturity, Fixing{"USD-INDEX", firstPayment, apd.New(4, -2), firstPayment.utcMidnight()})
	result, err := FloatingCashFlows(periods, Act360, firstPayment, face, terms, nil, nil, snapshot)
	if err != nil || len(result.Events) != 2 || result.Events[0].PeriodIndex != 1 {
		t.Errorf("fixed second coupon with no paid fixing = (%+v, %v), want two maturity events", result, err)
	}
	if _, err := FloatingCashFlows(periods, Act360, firstPayment, face, terms, nil, nil, nil); err == nil || !strings.HasPrefix(err.Error(), "MISSING_MARKET:") {
		t.Errorf("outstanding coupon without a snapshot returned %v, want MISSING_MARKET", err)
	}
	result, err = FloatingCashFlows(periods, Act360, maturity, face, terms, nil, nil, nil)
	if err != nil || len(result.Events) != 0 || result.OutstandingPrincipal.Sign() != 0 {
		t.Errorf("maturity audit = (%+v, %v), want no future cash flows and zero outstanding", result, err)
	}
}

func TestFloatingCashFlowsValidatesEffectiveRateAfterClamping(t *testing.T) {
	start := parseScheduleTestDate(t, "2025-01-02")
	end := parseScheduleTestDate(t, "2025-04-02")
	periods := floatingTestPeriods(t, start, end)
	snapshot := floatingTestMarket(t, start, end, Fixing{"USD-INDEX", start, apd.New(4, -1), start.utcMidnight()})
	terms := FloatingCouponTerms{Currency: "USD", IndexID: "USD-INDEX",
		FixingCalendar: weekdayTestCalendar(t, "2025-01-01", "2025-12-31"), Gearing: apd.New(10, 0)}
	if _, err := FloatingCashFlows(periods, Act360, start, apd.New(1000, 0), terms, nil, nil, snapshot); err == nil || !strings.HasPrefix(err.Error(), "NUMERIC_RANGE:") {
		t.Fatalf("unbounded rate returned %v, want NUMERIC_RANGE", err)
	}
	terms.Cap = apd.New(3, 0)
	result, err := FloatingCashFlows(periods, Act360, start, apd.New(1000, 0), terms, nil, nil, snapshot)
	if err != nil || result.Events[0].AnnualRate.Cmp(terms.Cap) != 0 {
		t.Errorf("clamped result = (%+v, %v), want a valid rate of 3", result, err)
	}
}

func TestFloatingCashFlowsProjectsFutureResetThenUsesFixing(t *testing.T) {
	valuation := parseScheduleTestDate(t, "2024-12-31")
	fixingDate := parseScheduleTestDate(t, "2025-01-01")
	start := parseScheduleTestDate(t, "2025-01-02")
	laterValuation := parseScheduleTestDate(t, "2025-01-03")
	end := parseScheduleTestDate(t, "2025-04-02")
	rolledPayment := parseScheduleTestDate(t, "2025-04-03")
	periods := floatingTestPeriods(t, start, end)
	paymentCalendar := weekdayTestCalendar(t, "2025-01-01", "2025-12-31", end)
	periods, err := AdjustPaymentDates(periods, paymentCalendar, Following)
	if err != nil {
		t.Fatal(err)
	}
	terms := FloatingCouponTerms{
		Currency: "USD", IndexID: "USD-INDEX", FixingLagBusinessDays: 1,
		FixingCalendar: weekdayTestCalendar(t, "2024-12-01", "2025-12-31"),
	}
	makeSnapshot := func(id string, date Date, nodes []CurveNode, fixings ...Fixing) *MarketSnapshot {
		t.Helper()
		snapshot, err := NewMarketSnapshot(MarketSnapshotInput{
			SnapshotID: id, ValuationDate: date, AsOf: date.utcMidnight(),
			Curves:  []Curve{{CurveID: "projection", Currency: "USD", Nodes: nodes}},
			Indices: []IndexDefinition{{"USD-INDEX", "USD", "projection", Act360}},
			Fixings: fixings,
		})
		if err != nil {
			t.Fatal(err)
		}
		return snapshot
	}
	projected := makeSnapshot("before-reset", valuation, []CurveNode{
		{valuation, apd.New(1, 0)}, {fixingDate, apd.New(101, -2)},
		{start, apd.New(1, 0)}, {end, apd.New(99, -2)},
	})
	face := apd.New(1000, 0)
	result, err := FloatingCashFlows(periods, Act365F, start, face, terms, nil, nil, projected)
	if err != nil {
		t.Fatal(err)
	}
	coupon := result.Events[0]
	if coupon.RateSource != ProjectionRate || coupon.FixingDate == nil || *coupon.FixingDate != fixingDate || coupon.PaymentDate != rolledPayment {
		t.Fatalf("projected coupon = %+v, want PROJECTION on %s and payment on %s", coupon, fixingDate, rolledPayment)
	}
	assertFloatingFraction(t, "projected annual rate", coupon.AnnualRate, 4, 99)
	assertFloatingFraction(t, "bond coupon year fraction", coupon.YearFraction, 90, 365)
	assertFloatingFraction(t, "projected coupon amount", coupon.Amount, 8000, 803)

	adjustedTerms := terms
	adjustedTerms.Gearing, adjustedTerms.Spread, adjustedTerms.Cap = apd.New(2, 0), apd.New(5, -3), apd.New(6, -2)
	result, err = FloatingCashFlows(periods, Act365F, start, face, adjustedTerms, nil, nil, projected)
	if err != nil || result.Events[0].AnnualRate.Cmp(adjustedTerms.Cap) != 0 {
		t.Errorf("adjusted projection = (%+v, %v), want rate capped at 6%%", result, err)
	}

	// At the later valuation the projection curve starts after the accrual
	// start. The published fixing still resolves the coupon.
	historical := makeSnapshot("after-reset", laterValuation, []CurveNode{
		{laterValuation, apd.New(1, 0)}, {end, apd.New(98, -2)},
	}, Fixing{"USD-INDEX", fixingDate, apd.New(5, -2), laterValuation.utcMidnight()})
	result, err = FloatingCashFlows(periods, Act365F, laterValuation, face, terms, nil, nil, historical)
	if err != nil {
		t.Fatal(err)
	}
	coupon = result.Events[0]
	if coupon.RateSource != FixingRate || coupon.FixingDate == nil || *coupon.FixingDate != fixingDate || coupon.AnnualRate.Cmp(apd.New(5, -2)) != 0 {
		t.Errorf("historical coupon = %+v, want the 5%% FIXING on %s", coupon, fixingDate)
	}
	assertFloatingFraction(t, "fixed coupon amount", coupon.Amount, 4500, 365)
	assertFloatingFraction(t, "fixed coupon accrued interest", result.AccruedAmount, 50, 365)
}

func TestFloatingCashFlowsProjectionRequiresCurveCoverage(t *testing.T) {
	valuation := parseScheduleTestDate(t, "2025-01-01")
	start := parseScheduleTestDate(t, "2025-01-02")
	end := parseScheduleTestDate(t, "2025-04-02")
	snapshot := floatingTestMarket(t, valuation, start)
	terms := FloatingCouponTerms{Currency: "USD", IndexID: "USD-INDEX", FixingCalendar: weekdayTestCalendar(t, "2025-01-01", "2025-12-31")}
	_, err := FloatingCashFlows(floatingTestPeriods(t, start, end), Act360, start, apd.New(1000, 0), terms, nil, nil, snapshot)
	if err == nil || !strings.HasPrefix(err.Error(), "CURVE_OUT_OF_RANGE:") {
		t.Errorf("projection error = %v, want CURVE_OUT_OF_RANGE", err)
	}
}

func assertFloatingFraction(t *testing.T, label string, got *apd.Decimal, numerator, denominator int) {
	t.Helper()
	var want, difference apd.Decimal
	if _, err := workingContext.Quo(&want, apd.New(int64(numerator), 0), apd.New(int64(denominator), 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := workingContext.Sub(&difference, got, &want); err != nil {
		t.Fatal(err)
	}
	if difference.Abs(&difference).Cmp(apd.New(1, -37)) > 0 {
		t.Errorf("%s = %s, want %d/%d", label, got, numerator, denominator)
	}
}

func floatingTestPeriods(t *testing.T, start, end Date) []CouponPeriod {
	t.Helper()
	periods, err := RegularSchedule(start, end, 3, ScheduleRoll{Convention: DayOfMonth, Day: start.utcMidnight().Day()})
	if err != nil {
		t.Fatal(err)
	}
	return periods
}

func floatingTestMarket(t *testing.T, valuation, end Date, fixings ...Fixing) *MarketSnapshot {
	t.Helper()
	snapshot, err := NewMarketSnapshot(MarketSnapshotInput{
		SnapshotID: "floating-test", ValuationDate: valuation, AsOf: valuation.utcMidnight(),
		Curves: []Curve{{CurveID: "projection", Currency: "USD", Nodes: []CurveNode{
			{valuation, apd.New(1, 0)}, {end, apd.New(99, -2)},
		}}},
		Indices: []IndexDefinition{{"USD-INDEX", "USD", "projection", Act365F}},
		Fixings: fixings,
	})
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}
