package bond

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/cockroachdb/apd/v3"
)

type oraclePrice struct {
	DirtyPer100, CleanPer100, AccruedPer100 string
	DirtyAmount, CleanAmount, AccruedAmount string
	DV01Amount, DV01Per100, Duration        string
}

type oraclePricingCase struct {
	Name, Issue, Settlement, CurveEnd  string
	IssuerEndFactor, FundingEndFactor  string
	Face, Accrued, Spread, AnnualYield string
	Frequency                          int
	Payments                           []struct{ Date, Amount string }
	Curve, Yield                       oraclePrice
}

type oracleCore struct {
	Fixed                                                 oraclePrice
	ExactYield, ZeroDirtyPer100, ICMAStub, ISDALeap       string
	FloatingAmount, RemainingPrincipal                    string
	MidpointDiscountFactor, DemandQuantity, ArcElasticity string
	AmortizingAmounts                                     []string
	ExCoupon                                              []struct {
		Settlement, Accrued string
		Entitled            bool
	}
	SeededPrices []oraclePricingCase
	DemandLimits []struct {
		Base, Price, Exponent string
		Quantity              *string
	}
}

func loadOracleCore(t *testing.T) oracleCore {
	t.Helper()
	data, err := os.ReadFile("../../fixtures/v1/oracle-core.json")
	if err != nil {
		t.Fatal(err)
	}
	var expected oracleCore
	if err := json.Unmarshal(data, &expected); err != nil {
		t.Fatal(err)
	}
	return expected
}

const (
	oracleQuoteTolerance  = "1e-16"
	oracleAmountTolerance = "1e-12"
)

func oracleDecimal(t *testing.T, value string) *apd.Decimal {
	t.Helper()
	number, _, err := apd.NewFromString(value)
	if err != nil || number.Form != apd.Finite {
		t.Fatalf("invalid fixture decimal %q: %v", value, err)
	}
	return number
}

func checkOracleDecimal(t *testing.T, name string, got *apd.Decimal, expected, floor string) {
	t.Helper()
	want := oracleDecimal(t, expected)
	tolerance := oracleDecimal(t, floor)
	// Preserve the oracle coefficient when scaling by the relative tolerance.
	scaled := new(apd.Decimal).Abs(want)
	scaled.Exponent -= 24
	if scaled.Cmp(tolerance) > 0 {
		tolerance = scaled
	}
	if got == nil || got.Form != apd.Finite {
		t.Fatalf("%s = %v, want finite %s", name, got, want)
	}
	var difference apd.Decimal
	if _, err := apd.BaseContext.Sub(&difference, got, want); err != nil {
		t.Fatal(err)
	}
	if difference.Abs(&difference).Cmp(tolerance) > 0 {
		t.Errorf("%s = %s, want %s within %s (difference %s)", name, got, want, tolerance, &difference)
	}
}

func checkOraclePrice(t *testing.T, got PriceBreakdown, want oraclePrice) {
	t.Helper()
	checkOracleDecimal(t, "dirty per 100", got.DirtyPer100, want.DirtyPer100, oracleQuoteTolerance)
	checkOracleDecimal(t, "clean per 100", got.CleanPer100, want.CleanPer100, oracleQuoteTolerance)
	checkOracleDecimal(t, "accrued per 100", got.AccruedPer100, want.AccruedPer100, oracleQuoteTolerance)
	checkOracleDecimal(t, "dirty amount", got.DirtyAmount, want.DirtyAmount, oracleAmountTolerance)
	checkOracleDecimal(t, "clean amount", got.CleanAmount, want.CleanAmount, oracleAmountTolerance)
	checkOracleDecimal(t, "accrued amount", got.AccruedAmount, want.AccruedAmount, oracleAmountTolerance)
}

func TestOracleHandWorkedCalculations(t *testing.T) {
	want := loadOracleCore(t)
	fixed := yieldTestCashFlows(t, "2025-01-02")
	market := curvePricingTestSnapshot(t)
	price, err := fixed.PriceCurve(market, CurvePriceOptions{Currency: "USD", DiscountCurveID: "issuer"})
	if err != nil {
		t.Fatal(err)
	}
	checkOraclePrice(t, price, want.Fixed)
	solved, err := fixed.SolveYield(SolveYieldOptions{oracleDecimal(t, want.Fixed.DirtyPer100), DirtyPrice, PeriodicAct365F, 1})
	if err != nil {
		t.Fatal(err)
	}
	assertSolvedWithin(t, "closed-form annual yield", solved.AnnualYield, oracleDecimal(t, want.ExactYield), apd.New(1, -13))

	start := parseScheduleTestDate(t, "2025-01-02")
	first := parseScheduleTestDate(t, "2026-01-02")
	zero, err := ZeroCouponCashFlows(start, first, start, apd.New(1000, 0), apd.New(102, -2))
	if err != nil {
		t.Fatal(err)
	}
	price, err = zero.PriceCurve(market, CurvePriceOptions{Currency: "USD", DiscountCurveID: "issuer"})
	if err != nil {
		t.Fatal(err)
	}
	checkOracleDecimal(t, "zero-coupon dirty per 100", price.DirtyPer100, want.ZeroDirtyPer100, oracleQuoteTolerance)

	stubStart := parseScheduleTestDate(t, "2023-06-30")
	stubEnd := parseScheduleTestDate(t, "2025-02-28")
	periods, err := GenerateSchedule(stubStart, stubEnd, 6, ScheduleRoll{Convention: EndOfMonth}, StubTerms{Convention: LongFirst})
	if err != nil {
		t.Fatal(err)
	}
	fraction, err := periods[0].YearFraction(ActActICMA, stubStart, periods[0].End)
	if err != nil || periods[0].End.String() != "2024-02-29" {
		t.Fatalf("long-first period: %+v, %v", periods[0], err)
	}
	checkOracleDecimal(t, "ICMA stub fraction", fraction, want.ICMAStub, oracleQuoteTolerance)
	leap, err := YearFraction(ActActISDA, parseScheduleTestDate(t, "2023-12-31"), parseScheduleTestDate(t, "2024-01-02"))
	if err != nil {
		t.Fatal(err)
	}
	checkOracleDecimal(t, "ISDA leap fraction", leap, want.ISDALeap, oracleQuoteTolerance)

	periods, err = RegularSchedule(start, parseScheduleTestDate(t, "2027-01-02"), 12, ScheduleRoll{Convention: DayOfMonth, Day: 2})
	if err != nil {
		t.Fatal(err)
	}
	face, redemption := apd.New(1000, 0), apd.New(102, -2)
	rates := []CouponRateStep{{start, apd.New(5, -2)}}
	repayments := []PrincipalRepayment{{first, apd.New(400, 0)}}
	amortizing, err := AmortizingCashFlows(periods, ThirtyE360, start, face, rates, repayments, redemption)
	if err != nil || len(amortizing.Events) != len(want.AmortizingAmounts) {
		t.Fatalf("amortizing flows = %+v, %v", amortizing, err)
	}
	for i, event := range amortizing.Events {
		checkOracleDecimal(t, "amortizing payment", event.Amount, want.AmortizingAmounts[i], oracleAmountTolerance)
	}
	amortizing, err = AmortizingCashFlows(periods, ThirtyE360, first, face, rates, repayments, redemption)
	if err != nil || len(amortizing.Events) != 2 || amortizing.Events[0].PaymentDate.Compare(first) <= 0 {
		t.Fatalf("amortizing flows after first payment = %+v, %v", amortizing, err)
	}
	if remaining := oracleDecimal(t, want.RemainingPrincipal); amortizing.OutstandingPrincipal.Cmp(remaining) != 0 {
		t.Errorf("remaining principal = %s, want exactly %s", amortizing.OutstandingPrincipal, remaining)
	}

	floatingEnd := parseScheduleTestDate(t, "2025-04-02")
	floatingMarket := floatingTestMarket(t, start, floatingEnd, Fixing{"USD-INDEX", start, apd.New(4, -2), start.utcMidnight()})
	terms := FloatingCouponTerms{Currency: "USD", IndexID: "USD-INDEX", FixingCalendar: weekdayTestCalendar(t, "2025-01-01", "2025-12-31"), Spread: apd.New(5, -3)}
	floating, err := FloatingCashFlows(floatingTestPeriods(t, start, floatingEnd), Act360, start, face, terms, nil, nil, floatingMarket)
	if err != nil || len(floating.Events) != 2 || floating.Events[0].RateSource != FixingRate || floating.Events[0].FixingDate == nil || *floating.Events[0].FixingDate != start {
		t.Fatalf("floating fixing = %+v, %v", floating, err)
	}
	checkOracleDecimal(t, "fixed floating coupon", floating.Events[0].Amount, want.FloatingAmount, oracleAmountTolerance)

	interpolationMarket, err := NewMarketSnapshot(MarketSnapshotInput{
		SnapshotID: "oracle-midpoint", ValuationDate: start, AsOf: start.utcMidnight(),
		Curves: []Curve{{CurveID: "issuer", Currency: "USD", Nodes: []CurveNode{
			{start, apd.New(1, 0)}, {parseScheduleTestDate(t, "2025-01-04"), apd.New(81, -2)},
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	midpoint, err := interpolationMarket.DiscountFactor("issuer", parseScheduleTestDate(t, "2025-01-03"))
	if err != nil {
		t.Fatal(err)
	}
	checkOracleDecimal(t, "midpoint discount factor", midpoint, want.MidpointDiscountFactor, oracleQuoteTolerance)
}

func TestOracleExCoupon(t *testing.T) {
	want := loadOracleCore(t)
	start := parseScheduleTestDate(t, "2025-01-01")
	end := parseScheduleTestDate(t, "2025-07-01")
	periods, err := RegularSchedule(start, end, 6, ScheduleRoll{Convention: DayOfMonth, Day: 1})
	if err != nil {
		t.Fatal(err)
	}
	periods, err = AdjustPaymentDatesWithExCoupon(periods, weekdayTestCalendar(t, "2025-01-01", "2025-12-31"), Unadjusted, ExCouponTerms{BusinessDays: 2})
	if err != nil || periods[0].DetachmentDate().String() != "2025-06-27" {
		t.Fatalf("ex-coupon schedule = %+v, %v", periods, err)
	}
	for _, tc := range want.ExCoupon {
		t.Run(tc.Settlement, func(t *testing.T) {
			settlement := parseScheduleTestDate(t, tc.Settlement)
			flows, err := CashFlows(periods, ActActICMA, settlement, apd.New(100, 0), apd.New(6, -2), nil)
			if err != nil {
				t.Fatal(err)
			}
			if settlement == end {
				if len(flows.Events) != 0 || flows.OutstandingPrincipal.Sign() != 0 {
					t.Errorf("payment-date cash flows = %+v", flows)
				}
			} else if len(flows.Events) != 2 || flows.Events[0].Type != CouponPayment || flows.Events[0].Entitled() != tc.Entitled {
				t.Errorf("settlement events = %+v, coupon entitlement expected %t", flows.Events, tc.Entitled)
			}
			checkOracleDecimal(t, "accrual", flows.AccruedAmount, tc.Accrued, oracleAmountTolerance)
		})
	}
}

func TestOracleSeededPricingAndRisk(t *testing.T) {
	for _, tc := range loadOracleCore(t).SeededPrices {
		t.Run(tc.Name, func(t *testing.T) {
			issue := parseScheduleTestDate(t, tc.Issue)
			end := parseScheduleTestDate(t, tc.CurveEnd)
			snapshot, err := NewMarketSnapshot(MarketSnapshotInput{
				SnapshotID: "oracle", ValuationDate: issue, AsOf: issue.utcMidnight(), Curves: []Curve{
					{CurveID: "issuer", Currency: "USD", Nodes: []CurveNode{{issue, apd.New(1, 0)}, {end, oracleDecimal(t, tc.IssuerEndFactor)}}},
					{CurveID: "funding", Currency: "USD", Nodes: []CurveNode{{issue, apd.New(1, 0)}, {end, oracleDecimal(t, tc.FundingEndFactor)}}},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			flows := CashFlowResult{
				SettlementDate: parseScheduleTestDate(t, tc.Settlement), OutstandingPrincipal: oracleDecimal(t, tc.Face),
				AccruedAmount: oracleDecimal(t, tc.Accrued),
			}
			for _, payment := range tc.Payments {
				flows.Events = append(flows.Events, CashFlow{PaymentDate: parseScheduleTestDate(t, payment.Date), Amount: oracleDecimal(t, payment.Amount)})
			}
			curve, err := flows.PriceCurve(snapshot, CurvePriceOptions{
				Currency: "USD", DiscountCurveID: "issuer", SettlementCurveID: "funding", Spread: oracleDecimal(t, tc.Spread), IncludeRisk: true,
			})
			if err != nil || curve.CurveRisk == nil {
				t.Fatalf("curve price = %+v, %v", curve, err)
			}
			checkOraclePrice(t, curve, tc.Curve)
			checkOracleDecimal(t, "curve DV01 per 100", curve.CurveRisk.Per100, tc.Curve.DV01Per100, oracleQuoteTolerance)
			checkOracleDecimal(t, "curve DV01 amount", curve.CurveRisk.Amount, tc.Curve.DV01Amount, oracleAmountTolerance)
			checkOracleDecimal(t, "curve duration", curve.CurveRisk.Duration, tc.Curve.Duration, oracleQuoteTolerance)

			annualYield := oracleDecimal(t, tc.AnnualYield)
			quoted, err := flows.PriceYield(YieldPriceOptions{annualYield, PeriodicAct365F, tc.Frequency, true})
			if err != nil || quoted.YieldDV01 == nil {
				t.Fatalf("yield price = %+v, %v", quoted, err)
			}
			checkOraclePrice(t, quoted.PriceBreakdown, tc.Yield)
			checkOracleDecimal(t, "yield DV01 per 100", quoted.YieldDV01.Per100, tc.Yield.DV01Per100, oracleQuoteTolerance)
			checkOracleDecimal(t, "yield DV01 amount", quoted.YieldDV01.Amount, tc.Yield.DV01Amount, oracleAmountTolerance)
			solved, err := flows.SolveYield(SolveYieldOptions{oracleDecimal(t, tc.Yield.CleanPer100), CleanPrice, PeriodicAct365F, tc.Frequency})
			if err != nil {
				t.Fatal(err)
			}
			assertSolvedWithin(t, "yield from oracle clean quote", solved.AnnualYield, annualYield, apd.New(1, -13))
		})
	}
}

func TestOracleDemandAndNumericalLimits(t *testing.T) {
	want := loadOracleCore(t)
	basis := DemandBasis{PriceType: CleanPrice, Currency: "USD", QuantityUnit: Bonds}
	model, err := DemandModel(basis, DemandModelOptions{
		BasePrice: apd.New(100, 0), BaseQuantity: apd.New(1000, 0), Elasticity: apd.New(-2, 0), ScenarioPrices: []*apd.Decimal{apd.New(110, 0)},
	})
	if err != nil {
		t.Fatal(err)
	}
	checkOracleDecimal(t, "modeled quantity", model.Scenarios[0].Quantity, want.DemandQuantity, oracleAmountTolerance)
	arc, err := DemandArc(basis, DemandObservation{apd.New(100, 0), apd.New(1000, 0)}, DemandObservation{apd.New(110, 0), apd.New(800, 0)})
	if err != nil {
		t.Fatal(err)
	}
	checkOracleDecimal(t, "arc elasticity", arc.ArcElasticity, want.ArcElasticity, oracleAmountTolerance)

	for _, tc := range want.DemandLimits {
		t.Run(tc.Exponent, func(t *testing.T) {
			model, err := DemandModel(basis, DemandModelOptions{
				BasePrice: oracleDecimal(t, tc.Base), BaseQuantity: apd.New(1, 0), Elasticity: apd.New(-20, 0),
				ScenarioPrices: []*apd.Decimal{oracleDecimal(t, tc.Price)},
			})
			if tc.Quantity == nil {
				if err == nil || !strings.HasPrefix(err.Error(), "NUMERIC_RANGE:") {
					t.Fatalf("out-of-range demand returned %v, want NUMERIC_RANGE", err)
				}
				return
			}
			if err != nil || len(model.Scenarios) != 1 {
				t.Fatalf("in-range demand returned %+v, %v", model, err)
			}
			// Require relative agreement even for quantities smaller than the absolute tolerance.
			checkOracleDecimal(t, "near-limit demand quantity", model.Scenarios[0].Quantity, *tc.Quantity, "0")
		})
	}
}
