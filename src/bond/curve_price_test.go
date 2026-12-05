package bond

import (
	"strings"
	"testing"

	"github.com/cockroachdb/apd/v3"
)

func TestPriceCurveFixedBond(t *testing.T) {
	snapshot := curvePricingTestSnapshot(t)
	issue := snapshot.ValuationDate()
	maturity := parseScheduleTestDate(t, "2027-01-02")
	periods, err := RegularSchedule(issue, maturity, 12, ScheduleRoll{Convention: DayOfMonth, Day: 2})
	if err != nil {
		t.Fatal(err)
	}
	result, err := CashFlows(periods, Act365F, issue, apd.New(1000, 0), apd.New(5, -2), nil)
	if err != nil {
		t.Fatal(err)
	}
	price, err := result.PriceCurve(snapshot, CurvePriceOptions{Currency: "USD", DiscountCurveID: "issuer"})
	if err != nil {
		t.Fatal(err)
	}
	if price.SettlementDate != issue || price.OutstandingPrincipal.Cmp(apd.New(1000, 0)) != 0 {
		t.Errorf("settlement = %s, outstanding = %s, want %s and 1000", price.SettlementDate, price.OutstandingPrincipal, issue)
	}
	if price.DirtyAmount.Cmp(apd.New(99250, -2)) != 0 || price.DirtyPer100.Cmp(apd.New(9925, -2)) != 0 || price.CleanPer100.Cmp(price.DirtyPer100) != 0 {
		t.Errorf("price = %+v, want 992.50 and 99.25 per 100 with zero accrued", price)
	}
}

func TestPriceCurveSeparateSettlementCurveAndSpread(t *testing.T) {
	snapshot := curvePricingTestSnapshot(t)
	settlement := parseScheduleTestDate(t, "2026-01-02")
	payment := parseScheduleTestDate(t, "2027-01-02")
	result := CashFlowResult{
		SettlementDate:       settlement,
		OutstandingPrincipal: apd.New(100, 0),
		AccruedAmount:        apd.New(0, 0),
		Events:               []CashFlow{{Type: PrincipalPayment, PaymentDate: payment, Amount: apd.New(100, 0)}},
	}
	options := CurvePriceOptions{Currency: "USD", DiscountCurveID: "issuer", SettlementCurveID: "settlement", Spread: apd.New(0, 0)}
	zeroSpread, err := result.PriceCurve(snapshot, options)
	if err != nil {
		t.Fatal(err)
	}
	if zeroSpread.DirtyPer100.Cmp(apd.New(9375, -2)) != 0 {
		t.Errorf("zero-spread price = %s, want 100 × 0.90 / 0.96 = 93.75", zeroSpread.DirtyPer100)
	}

	options.Spread = apd.New(1, -2)
	withSpread, err := result.PriceCurve(snapshot, options)
	if err != nil {
		t.Fatal(err)
	}
	// Python decimal at precision 60 evaluates 93.75 × exp(-0.01 × 365/365).
	want, _, err := apd.NewFromString("92.8171719139845050225536853606284272911324")
	if err != nil {
		t.Fatal(err)
	}
	var difference apd.Decimal
	if _, err := workingContext.Sub(&difference, withSpread.DirtyPer100, want); err != nil {
		t.Fatal(err)
	}
	if withSpread.DirtyPer100.Cmp(zeroSpread.DirtyPer100) >= 0 || difference.Abs(&difference).Cmp(apd.New(1, -38)) > 0 {
		t.Errorf("positive-spread price = %s, want %s and below %s", withSpread.DirtyPer100, want, zeroSpread.DirtyPer100)
	}
}

func TestPriceCurveRejectsInvalidInputs(t *testing.T) {
	snapshot := curvePricingTestSnapshot(t)
	payment := parseScheduleTestDate(t, "2027-01-02")
	for _, tc := range []struct {
		name, want string
		change     func(*CurvePriceOptions, *CashFlowResult)
	}{
		{"required discount curve", "INVALID_REQUEST", func(o *CurvePriceOptions, _ *CashFlowResult) { o.DiscountCurveID = "" }},
		{"missing issuer curve", "MISSING_CURVE", func(o *CurvePriceOptions, _ *CashFlowResult) { o.DiscountCurveID = "missing" }},
		{"missing settlement curve", "MISSING_CURVE", func(o *CurvePriceOptions, _ *CashFlowResult) { o.SettlementCurveID = "missing" }},
		{"currency mismatch", "CURRENCY_MISMATCH", func(o *CurvePriceOptions, _ *CashFlowResult) { o.SettlementCurveID = "foreign" }},
		{"spread out of range", "INVALID_REQUEST", func(o *CurvePriceOptions, _ *CashFlowResult) { o.Spread = apd.New(51, -2) }},
		{"settlement before valuation", "INVALID_SETTLEMENT", func(_ *CurvePriceOptions, r *CashFlowResult) { r.SettlementDate.dayIndex-- }},
		{"settlement before accrual start", "INVALID_SETTLEMENT", func(_ *CurvePriceOptions, r *CashFlowResult) { r.accrualStart = &payment }},
		{"payment outside issuer coverage", "CURVE_OUT_OF_RANGE", func(_ *CurvePriceOptions, r *CashFlowResult) { r.Events[0].PaymentDate.dayIndex++ }},
		{"settlement outside curve coverage", "CURVE_OUT_OF_RANGE", func(o *CurvePriceOptions, r *CashFlowResult) {
			o.SettlementCurveID = "settlement"
			r.SettlementDate = Date{dayIndex: payment.dayIndex - 1}
		}},
		{"matured beyond curve coverage", "NO_REMAINING_CASH_FLOWS", func(_ *CurvePriceOptions, r *CashFlowResult) {
			r.Events = nil
			r.SettlementDate = Date{dayIndex: payment.dayIndex + 1}
			r.OutstandingPrincipal = apd.New(0, 0)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := CurvePriceOptions{Currency: "USD", DiscountCurveID: "issuer"}
			result := CashFlowResult{
				SettlementDate:       snapshot.ValuationDate(),
				OutstandingPrincipal: apd.New(100, 0),
				AccruedAmount:        apd.New(0, 0),
				Events:               []CashFlow{{PaymentDate: payment, Amount: apd.New(100, 0)}},
			}
			tc.change(&options, &result)
			if _, err := result.PriceCurve(snapshot, options); err == nil || !strings.HasPrefix(err.Error(), tc.want+":") {
				t.Errorf("price error = %v, want %s", err, tc.want)
			}
		})
	}
}

func curvePricingTestSnapshot(t *testing.T) *MarketSnapshot {
	t.Helper()
	valuation := parseScheduleTestDate(t, "2025-01-02")
	first := parseScheduleTestDate(t, "2026-01-02")
	last := parseScheduleTestDate(t, "2027-01-02")
	snapshot, err := NewMarketSnapshot(MarketSnapshotInput{
		SnapshotID: "pricing-snapshot", ValuationDate: valuation, AsOf: valuation.utcMidnight(),
		Curves: []Curve{
			{CurveID: "issuer", Currency: "USD", Nodes: []CurveNode{{valuation, apd.New(1, 0)}, {first, apd.New(95, -2)}, {last, apd.New(90, -2)}}},
			{CurveID: "settlement", Currency: "USD", Nodes: []CurveNode{{valuation, apd.New(1, 0)}, {first, apd.New(96, -2)}}},
			{CurveID: "foreign", Currency: "EUR", Nodes: []CurveNode{{valuation, apd.New(1, 0)}, {last, apd.New(9, -1)}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}
