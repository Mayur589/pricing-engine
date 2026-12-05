package bond_test

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Mayur589/pricing-engine/src/bond"
	"github.com/Mayur589/pricing-engine/src/internal/benchdata"
	"github.com/Mayur589/pricing-engine/src/internal/cli"
	"github.com/cockroachdb/apd/v3"
)

type benchmarkCase struct {
	terms      cli.BondTerms
	settlement bond.Date
	curve      bond.CurvePriceOptions
}

type benchmarkWorkload struct {
	cases    []benchmarkCase
	calendar *bond.BusinessCalendar
	market   *bond.MarketSnapshot
}

var pricingWorkload = sync.OnceValues(loadBenchmarkWorkload)
var warmPricingFlows = sync.OnceValues(prepareBenchmarkFlows)

func loadBenchmarkWorkload() (benchmarkWorkload, error) {
	calendarData, termsData, marketData := benchdata.Datasets()
	calendars, err := cli.DecodeCalendars(calendarData)
	if err != nil {
		return benchmarkWorkload{}, err
	}
	terms, err := cli.DecodeTerms(termsData, calendars)
	if err != nil {
		return benchmarkWorkload{}, err
	}
	market, err := cli.DecodeMarket(marketData)
	if err != nil {
		return benchmarkWorkload{}, err
	}
	workload := benchmarkWorkload{cases: make([]benchmarkCase, benchdata.BondCount), market: market}
	for i := range workload.cases {
		index := benchdata.BondIndex(i)
		term := terms.Bonds[benchdata.BondID(index)]
		settlement, err := bond.ParseDate(benchdata.Settlement(index))
		if err != nil {
			return benchmarkWorkload{}, err
		}
		if len(term.Periods) != 24 || term.Periods[0].PaymentDate().Compare(settlement) <= 0 {
			return benchmarkWorkload{}, fmt.Errorf("%s must have 24 remaining coupons", term.ID)
		}
		workload.calendar = term.SettlementCalendar
		workload.cases[i] = benchmarkCase{term, settlement, bond.CurvePriceOptions{
			Currency: term.Currency, DiscountCurveID: benchdata.CurveID(index),
		}}
	}
	return workload, nil
}

func (fixture benchmarkCase) compile(calendar *bond.BusinessCalendar) ([]bond.CouponPeriod, error) {
	stub := bond.NoStub
	if fixture.terms.DayCount == bond.ActActICMA {
		stub = bond.ShortFirst
	}
	periods, err := bond.GenerateSchedule(fixture.terms.AccrualStart, fixture.terms.MaturityDate, 6,
		bond.ScheduleRoll{Convention: bond.DayOfMonth, Day: 2}, bond.StubTerms{Convention: stub})
	if err != nil {
		return nil, err
	}
	return bond.AdjustPaymentDates(periods, calendar, bond.Unadjusted)
}

func (fixture benchmarkCase) cashFlows(periods []bond.CouponPeriod, market *bond.MarketSnapshot) (bond.CashFlowResult, error) {
	terms := fixture.terms
	if terms.FloatingTerms != nil {
		return bond.FloatingCashFlows(periods, terms.DayCount, fixture.settlement, terms.FaceAmount,
			*terms.FloatingTerms, terms.Repayments, terms.RedemptionFactor, market)
	}
	return bond.AmortizingCashFlows(periods, terms.DayCount, fixture.settlement, terms.FaceAmount,
		terms.Rates, terms.Repayments, terms.RedemptionFactor)
}

func prepareBenchmarkFlows() ([]bond.CashFlowResult, error) {
	workload, err := pricingWorkload()
	if err != nil {
		return nil, err
	}
	flows := make([]bond.CashFlowResult, len(workload.cases))
	for i, fixture := range workload.cases {
		flows[i], err = fixture.cashFlows(fixture.terms.Periods, workload.market)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", fixture.terms.ID, err)
		}
	}
	return flows, nil
}

func BenchmarkPricing(b *testing.B) {
	workload, err := pricingWorkload()
	if err != nil {
		b.Fatal(err)
	}
	b.Run("CompileSchedule", func(b *testing.B) {
		for i := 0; b.Loop(); i++ {
			fixture := workload.cases[i%len(workload.cases)]
			if _, err := fixture.compile(workload.calendar); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("CurveInterpolation", func(b *testing.B) {
		for i := 0; b.Loop(); i++ {
			if _, err := workload.market.DiscountFactor("USD-SPARSE", workload.cases[i%len(workload.cases)].settlement); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("ColdCurve", func(b *testing.B) {
		for i := 0; b.Loop(); i++ {
			fixture := workload.cases[i%len(workload.cases)]
			periods, err := fixture.compile(workload.calendar)
			if err != nil {
				b.Fatal(err)
			}
			priceBenchmarkFixture(b, workload.market, fixture, periods)
		}
	})
	for _, kind := range []struct {
		name string
		keep func(benchmarkCase) bool
	}{
		{"FloatingCurve", func(c benchmarkCase) bool { return c.terms.FloatingTerms != nil }},
		{"StubCurve", func(c benchmarkCase) bool { return c.terms.DayCount == bond.ActActICMA }},
	} {
		var fixtures []benchmarkCase
		for _, fixture := range workload.cases {
			if kind.keep(fixture) {
				fixtures = append(fixtures, fixture)
			}
		}
		b.Run(kind.name, func(b *testing.B) {
			for i := 0; b.Loop(); i++ {
				fixture := fixtures[i%len(fixtures)]
				priceBenchmarkFixture(b, workload.market, fixture, fixture.terms.Periods)
			}
		})
	}

	flows, err := warmPricingFlows()
	if err != nil {
		b.Fatal(err)
	}
	var nonzero [4]*apd.Decimal
	for i := range nonzero {
		nonzero[i], err = bond.ParseDecimal(benchdata.NonzeroSpread(i))
		if err != nil {
			b.Fatal(err)
		}
	}
	for _, scenario := range []struct {
		name    string
		spreads []*apd.Decimal
	}{
		{"ZeroSpread", []*apd.Decimal{nil}},
		{"NonzeroSpread", nonzero[:]},
	} {
		price := func(i uint64) error {
			index := i % uint64(len(flows))
			options := workload.cases[index].curve
			options.Spread = scenario.spreads[benchdata.SpreadIndex(int(i))%len(scenario.spreads)]
			_, err := flows[index].PriceCurve(workload.market, options)
			return err
		}
		b.Run("WarmCurve/"+scenario.name+"/Serial", func(b *testing.B) {
			for i := uint64(0); b.Loop(); i++ {
				if err := price(i); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("WarmCurve/"+scenario.name+"/Parallel", func(b *testing.B) {
			var next atomic.Uint64
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					if err := price(next.Add(1) - 1); err != nil {
						b.Error(err)
						return
					}
				}
			})
		})
	}
	b.Run("YTMSolve", func(b *testing.B) {
		options := bond.SolveYieldOptions{TargetPrice: apd.New(100, 0), TargetPriceType: bond.DirtyPrice,
			Convention: bond.PeriodicAct365F, CompoundsPerYear: 2}
		for i := 0; b.Loop(); i++ {
			if _, err := flows[i%len(flows)].SolveYield(options); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func priceBenchmarkFixture(b *testing.B, market *bond.MarketSnapshot, fixture benchmarkCase, periods []bond.CouponPeriod) {
	b.Helper()
	flows, err := fixture.cashFlows(periods, market)
	if err != nil {
		b.Fatal(err)
	}
	if _, err := flows.PriceCurve(market, fixture.curve); err != nil {
		b.Fatal(err)
	}
}

func BenchmarkDemandScenarios(b *testing.B) {
	basis := bond.DemandBasis{PriceType: bond.CleanPrice, Currency: "USD", QuantityUnit: bond.Bonds}
	options := bond.DemandModelOptions{BasePrice: apd.New(100, 0), BaseQuantity: apd.New(1000, 0), Elasticity: apd.New(-2, 0)}
	for price := int64(90); price <= 110; price++ {
		options.ScenarioPrices = append(options.ScenarioPrices, apd.New(price, 0))
	}
	for b.Loop() {
		if _, err := bond.DemandModel(basis, options); err != nil {
			b.Fatal(err)
		}
	}
}
