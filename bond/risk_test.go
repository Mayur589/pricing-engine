package bond

import (
	"testing"

	"github.com/cockroachdb/apd/v3"
)

func TestCurveAndYieldDV01(t *testing.T) {
	audit := yieldTestCashFlows(t, "2025-01-02")
	snapshot := curvePricingTestSnapshot(t)
	curveOptions := CurvePriceOptions{Currency: "USD", DiscountCurveID: "issuer", IncludeRisk: true}
	curve, err := audit.PriceCurve(snapshot, curveOptions)
	if err != nil {
		t.Fatal(err)
	}
	if curve.CurveRisk == nil || curve.CurveRisk.Duration == nil || curve.CurveRisk.DurationReason != "" {
		t.Fatalf("curve risk = %+v, want DV01 and duration", curve.CurveRisk)
	}
	yieldOptions := YieldPriceOptions{AnnualYield: apd.New(5, -2), Convention: PeriodicAct365F, CompoundsPerYear: 1, IncludeRisk: true}
	yield, err := audit.PriceYield(yieldOptions)
	if err != nil {
		t.Fatal(err)
	}
	if yield.YieldDV01 == nil {
		t.Fatal("yield price is missing DV01")
	}

	// Independent Python decimal calculations use explicit exp(-spread*t) and
	// 1/(1+yield)^t for the two annual payment dates.
	assertYieldQuote(t, "curve DV01 amount", curve.CurveRisk.Amount, "0.193750001267916669190625002400942461650925")
	assertYieldQuote(t, "curve DV01 per 100", curve.CurveRisk.Per100, "0.0193750001267916669190625002400942461650925")
	assertYieldQuote(t, "curve duration", curve.CurveRisk.Duration, "1.95214107070948785078715367658380314005969")
	assertYieldQuote(t, "yield DV01 amount", yield.YieldDV01.Amount, "0.185941046415845294810523688370601012968369")
	assertYieldQuote(t, "yield DV01 per 100", yield.YieldDV01.Per100, "0.0185941046415845294810523688370601012968369")

	curveOptions.IncludeRisk, yieldOptions.IncludeRisk = false, false
	for _, tc := range []struct {
		name    string
		dv01    DV01
		priceAt func(int64) (PriceBreakdown, error)
	}{
		{"curve", curve.CurveRisk.DV01, func(bump int64) (PriceBreakdown, error) {
			curveOptions.Spread = apd.New(bump, -4)
			return audit.PriceCurve(snapshot, curveOptions)
		}},
		{"yield", *yield.YieldDV01, func(bump int64) (PriceBreakdown, error) {
			yieldOptions.AnnualYield = apd.New(500+bump, -4)
			price, err := audit.PriceYield(yieldOptions)
			return price.PriceBreakdown, err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			down, err := tc.priceAt(-1)
			if err != nil {
				t.Fatal(err)
			}
			up, err := tc.priceAt(1)
			if err != nil {
				t.Fatal(err)
			}
			if down.DirtyPer100.Cmp(up.DirtyPer100) <= 0 || tc.dv01.Per100.Sign() <= 0 || tc.dv01.Amount.Sign() <= 0 {
				t.Fatalf("down price = %s, up price = %s, DV01 = %+v", down.DirtyPer100, up.DirtyPer100, tc.dv01)
			}
			for _, tc := range []struct {
				got, down, up *apd.Decimal
			}{{tc.dv01.Amount, down.DirtyAmount, up.DirtyAmount}, {tc.dv01.Per100, down.DirtyPer100, up.DirtyPer100}} {
				var want apd.Decimal
				if _, err := workingContext.Sub(&want, tc.down, tc.up); err != nil {
					t.Fatal(err)
				}
				if _, err := workingContext.Mul(&want, &want, apd.New(5, -1)); err != nil {
					t.Fatal(err)
				}
				if tc.got.Cmp(&want) != 0 {
					t.Errorf("DV01 = %s, want half the independently bumped price difference %s", tc.got, &want)
				}
			}
		})
	}
}

func TestDV01InternalBumpsAtRequestLimits(t *testing.T) {
	audit := yieldTestCashFlows(t, "2025-01-02")
	snapshot := curvePricingTestSnapshot(t)
	for _, spread := range []*apd.Decimal{apd.New(-5, -1), apd.New(5, -1)} {
		price, err := audit.PriceCurve(snapshot, CurvePriceOptions{Currency: "USD", DiscountCurveID: "issuer", Spread: spread, IncludeRisk: true})
		if err != nil || price.CurveRisk == nil || price.CurveRisk.Per100.Sign() <= 0 {
			t.Errorf("spread %s risk = (%+v, %v), want positive DV01", spread, price.CurveRisk, err)
		}
	}
	for _, yield := range []*apd.Decimal{apd.New(-95, -2), apd.New(3, 0)} {
		price, err := audit.PriceYield(YieldPriceOptions{AnnualYield: yield, Convention: PeriodicAct365F, CompoundsPerYear: 1, IncludeRisk: true})
		if err != nil || price.YieldDV01 == nil || price.YieldDV01.Per100.Sign() <= 0 {
			t.Errorf("yield %s risk = (%+v, %v), want positive DV01", yield, price.YieldDV01, err)
		}
	}
}

func TestCurveRiskNonPositivePrice(t *testing.T) {
	audit := yieldTestCashFlows(t, "2025-01-02")
	audit.Events = []CashFlow{{PaymentDate: audit.Events[0].PaymentDate, Amount: apd.New(-50, 0)}}
	snapshot := curvePricingTestSnapshot(t)
	price, err := audit.PriceCurve(snapshot, CurvePriceOptions{Currency: "USD", DiscountCurveID: "issuer", IncludeRisk: true})
	if err != nil {
		t.Fatal(err)
	}
	risk := price.CurveRisk
	if risk == nil || risk.Duration != nil || risk.DurationReason != "NON_POSITIVE_PRICE" || risk.Per100.Sign() >= 0 {
		t.Errorf("risk = %+v, want negative DV01 and NON_POSITIVE_PRICE duration reason", risk)
	}
}

func TestCurveDV01FreezesProjectedFloatingCoupon(t *testing.T) {
	valuation := parseScheduleTestDate(t, "2025-01-01")
	start := parseScheduleTestDate(t, "2025-01-02")
	end := parseScheduleTestDate(t, "2025-04-02")
	periods := floatingTestPeriods(t, start, end)
	snapshot, err := NewMarketSnapshot(MarketSnapshotInput{
		SnapshotID: "floating-risk", ValuationDate: valuation, AsOf: valuation.utcMidnight(),
		Curves: []Curve{{CurveID: "projection", Currency: "USD", Nodes: []CurveNode{
			{valuation, apd.New(1, 0)}, {start, apd.New(1, 0)}, {end, apd.New(99, -2)},
		}}},
		Indices: []IndexDefinition{{"USD-INDEX", "USD", "projection", Act360}},
	})
	if err != nil {
		t.Fatal(err)
	}
	terms := FloatingCouponTerms{Currency: "USD", IndexID: "USD-INDEX", FixingCalendar: weekdayTestCalendar(t, "2025-01-01", "2025-12-31")}
	audit, err := FloatingCashFlows(periods, Act360, start, apd.New(1000, 0), terms, nil, nil, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	coupon := audit.Events[0]
	if coupon.RateSource != ProjectionRate {
		t.Fatalf("coupon source = %s, want PROJECTION", coupon.RateSource)
	}
	wantCoupon := new(apd.Decimal).Set(coupon.Amount)
	wantAccrued := new(apd.Decimal).Set(audit.AccruedAmount)
	price, err := audit.PriceCurve(snapshot, CurvePriceOptions{Currency: "USD", DiscountCurveID: "projection", IncludeRisk: true})
	if err != nil {
		t.Fatal(err)
	}
	// Both bumps discount the same 1000 + 1000/99 payment, which has an
	// unbumped settlement value of 1000 after the 0.99 curve factor.
	assertYieldQuote(t, "floating DV01 amount", price.CurveRisk.Amount, "0.0246575342490739479252308986706578635060")
	assertYieldQuote(t, "floating DV01 per 100", price.CurveRisk.Per100, "0.00246575342490739479252308986706578635060")
	if audit.Events[0].Amount.Cmp(wantCoupon) != 0 || audit.AccruedAmount.Cmp(wantAccrued) != 0 {
		t.Fatal("risk valuation changed the resolved coupon or accrued interest")
	}
}
