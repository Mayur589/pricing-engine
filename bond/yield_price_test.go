package bond

import (
	"strings"
	"testing"

	"github.com/cockroachdb/apd/v3"
)

func TestPriceYieldTwoYearBond(t *testing.T) {
	result := yieldTestCashFlows(t, "2025-01-02")
	for _, tc := range []struct {
		name        string
		yieldPct    int64
		compounding int
		want        string
	}{
		{"annual par", 5, 1, "100"},
		{"higher annual yield", 6, 1, "98.1666073335706657173371306514773940904236"},
		{"negative yield", -5, 1, "121.606648199445983379501385041551246537396"},
		{"zero yield", 0, 1, "110"},
		{"monthly compounding with annual coupons", 12, 12, "87.1316895058165273088903057183821091260770"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			yield := apd.New(tc.yieldPct, -2)
			price, err := result.PriceYield(YieldPriceOptions{AnnualYield: yield, Convention: PeriodicAct365F, CompoundsPerYear: tc.compounding})
			if err != nil {
				t.Fatal(err)
			}
			assertYieldQuote(t, "dirty quote", price.DirtyPer100, tc.want)
			if price.AnnualYield.Cmp(yield) != 0 || price.Convention != PeriodicAct365F || price.CompoundsPerYear != tc.compounding {
				t.Errorf("yield metadata = %+v, want %s with %d compounds per year", price, yield, tc.compounding)
			}
			if price.CleanPer100.Cmp(price.DirtyPer100) != 0 || price.AccruedAmount.Sign() != 0 {
				t.Errorf("issue-date clean quote = %s, want dirty quote %s with zero accrued", price.CleanPer100, price.DirtyPer100)
			}
		})
	}
}

func TestPriceYieldUsesSettlementDaysAndAccruedInterest(t *testing.T) {
	result := yieldTestCashFlows(t, "2025-05-28")
	price, err := result.PriceYield(YieldPriceOptions{AnnualYield: apd.New(5, -2), Convention: PeriodicAct365F, CompoundsPerYear: 1})
	if err != nil {
		t.Fatal(err)
	}
	// The remaining payments are 219 and 584 days after settlement.
	assertYieldQuote(t, "dirty quote", price.DirtyPer100, "101.970774901498394647405915527419968286018")
	assertYieldQuote(t, "clean quote", price.CleanPer100, "99.970774901498394647405915527419968286018")
	if price.AccruedAmount.Cmp(apd.New(20, 0)) != 0 || price.AccruedPer100.Cmp(apd.New(2, 0)) != 0 {
		t.Errorf("accrued in currency = %s and per 100 = %s, want 20 and 2", price.AccruedAmount, price.AccruedPer100)
	}
}

func TestPriceYieldValidatesInputs(t *testing.T) {
	result := yieldTestCashFlows(t, "2025-01-02")
	for _, tc := range []struct {
		name, want string
		options    YieldPriceOptions
	}{
		{"missing yield", "INVALID_REQUEST", YieldPriceOptions{Convention: PeriodicAct365F, CompoundsPerYear: 1}},
		{"unsupported convention", "INVALID_REQUEST", YieldPriceOptions{AnnualYield: apd.New(5, -2), CompoundsPerYear: 1}},
		{"unsupported compounding", "INVALID_REQUEST", YieldPriceOptions{AnnualYield: apd.New(5, -2), Convention: PeriodicAct365F, CompoundsPerYear: 3}},
		{"below range", "YIELD_OUT_OF_RANGE", YieldPriceOptions{AnnualYield: apd.New(-96, -2), Convention: PeriodicAct365F, CompoundsPerYear: 1}},
		{"above range", "YIELD_OUT_OF_RANGE", YieldPriceOptions{AnnualYield: apd.New(301, -2), Convention: PeriodicAct365F, CompoundsPerYear: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := result.PriceYield(tc.options); err == nil || !strings.HasPrefix(err.Error(), tc.want+":") {
				t.Errorf("error = %v, want %s", err, tc.want)
			}
		})
	}
	for _, yield := range []*apd.Decimal{apd.New(-95, -2), apd.New(3, 0)} {
		if _, err := result.PriceYield(YieldPriceOptions{AnnualYield: yield, Convention: PeriodicAct365F, CompoundsPerYear: 1}); err != nil {
			t.Errorf("yield endpoint %s failed: %v", yield, err)
		}
	}
	for _, tc := range []struct {
		settlement, want string
	}{
		{"2025-01-01", "INVALID_SETTLEMENT"},
		{"2027-01-04", "NO_REMAINING_CASH_FLOWS"},
	} {
		result := yieldTestCashFlows(t, tc.settlement)
		if _, err := result.PriceYield(YieldPriceOptions{AnnualYield: apd.New(5, -2), Convention: PeriodicAct365F, CompoundsPerYear: 1}); err == nil || !strings.HasPrefix(err.Error(), tc.want+":") {
			t.Errorf("settlement %s returned %v, want %s", tc.settlement, err, tc.want)
		}
	}
}

func yieldTestCashFlows(t *testing.T, settlement string) CashFlowResult {
	t.Helper()
	start := parseScheduleTestDate(t, "2025-01-02")
	maturity := parseScheduleTestDate(t, "2027-01-02")
	periods, err := RegularSchedule(start, maturity, 12, ScheduleRoll{Convention: DayOfMonth, Day: 2})
	if err != nil {
		t.Fatal(err)
	}
	result, err := CashFlows(periods, Act365F, parseScheduleTestDate(t, settlement), apd.New(1000, 0), apd.New(5, -2), nil)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func assertYieldQuote(t *testing.T, label string, got *apd.Decimal, expected string) {
	t.Helper()
	want, _, err := apd.NewFromString(expected)
	if err != nil {
		t.Fatal(err)
	}
	var difference apd.Decimal
	if _, err := workingContext.Sub(&difference, got, want); err != nil {
		t.Fatal(err)
	}
	if difference.Abs(&difference).Cmp(apd.New(1, -35)) > 0 {
		t.Errorf("%s = %s, want %s", label, got, want)
	}
}
