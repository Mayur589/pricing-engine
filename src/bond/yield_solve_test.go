package bond

import (
	"strings"
	"testing"

	"github.com/cockroachdb/apd/v3"
)

func TestSolveYieldFromDirtyPrice(t *testing.T) {
	result := yieldTestCashFlows(t, "2025-01-02")
	target := apd.New(9925, -2)
	solved, err := result.SolveYield(SolveYieldOptions{target, DirtyPrice, PeriodicAct365F, 1})
	if err != nil {
		t.Fatal(err)
	}
	assertSolvedWithin(t, "annual yield", solved.AnnualYield, apd.New(54056736545134, -15), apd.New(1, -13))
	if solved.Iterations < 1 || solved.Iterations > 128 {
		t.Errorf("iterations = %d, want 1 to 128", solved.Iterations)
	}
	repriced, err := result.PriceYield(YieldPriceOptions{AnnualYield: solved.AnnualYield, Convention: PeriodicAct365F, CompoundsPerYear: 1})
	if err != nil {
		t.Fatal(err)
	}
	tolerance := apd.New(9925, -16)
	residual := assertSolvedWithin(t, "repriced dirty quote", repriced.DirtyPer100, target, tolerance)
	if solved.DirtyPer100.Cmp(repriced.DirtyPer100) != 0 || solved.PriceResidualPer100.Cmp(residual) != 0 {
		t.Errorf("solver price = %s and residual = %s, want %s and %s", solved.DirtyPer100, solved.PriceResidualPer100, repriced.DirtyPer100, residual)
	}
}

func TestSolveYieldNormalizesCleanPrice(t *testing.T) {
	result := yieldTestCashFlows(t, "2025-05-28")
	clean := apd.New(9925, -2)
	dirty := apd.New(10125, -2) // Clean quote plus 2 of accrued interest per 100.
	fromClean, err := result.SolveYield(SolveYieldOptions{clean, CleanPrice, PeriodicAct365F, 1})
	if err != nil {
		t.Fatal(err)
	}
	fromDirty, err := result.SolveYield(SolveYieldOptions{dirty, DirtyPrice, PeriodicAct365F, 1})
	if err != nil {
		t.Fatal(err)
	}
	if fromClean.AnnualYield.Cmp(fromDirty.AnnualYield) != 0 || fromClean.AccruedPer100.Cmp(apd.New(2, 0)) != 0 {
		t.Errorf("clean-input yield = %s, dirty-input yield = %s, accrued = %s", fromClean.AnnualYield, fromDirty.AnnualYield, fromClean.AccruedPer100)
	}
	assertSolvedWithin(t, "clean quote", fromClean.CleanPer100, clean, apd.New(10125, -16))
	assertSolvedWithin(t, "dirty quote", fromClean.DirtyPer100, dirty, apd.New(10125, -16))
}

func TestSolveYieldEndpointsAndOutOfRange(t *testing.T) {
	result := yieldTestCashFlows(t, "2025-01-02")
	for _, endpoint := range []*apd.Decimal{apd.New(-95, -2), apd.New(3, 0)} {
		price, err := result.PriceYield(YieldPriceOptions{AnnualYield: endpoint, Convention: PeriodicAct365F, CompoundsPerYear: 1})
		if err != nil {
			t.Fatal(err)
		}
		solved, err := result.SolveYield(SolveYieldOptions{price.DirtyPer100, DirtyPrice, PeriodicAct365F, 1})
		if err != nil || solved.AnnualYield.Cmp(endpoint) != 0 || solved.Iterations != 0 || solved.PriceResidualPer100.Sign() != 0 {
			t.Errorf("endpoint %s returned (%+v, %v), want exact yield with zero iterations and residual", endpoint, solved, err)
		}
	}
	for _, target := range []*apd.Decimal{apd.New(1, 0), apd.New(50000, 0)} {
		if _, err := result.SolveYield(SolveYieldOptions{target, DirtyPrice, PeriodicAct365F, 1}); err == nil || !strings.HasPrefix(err.Error(), "YIELD_OUT_OF_RANGE:") {
			t.Errorf("target %s returned %v, want YIELD_OUT_OF_RANGE", target, err)
		}
	}
}

func TestSolveYieldChecksNetEntitledPaymentsByDate(t *testing.T) {
	result := yieldTestCashFlows(t, "2025-01-02")
	first, last := result.Events[0].PaymentDate, result.Events[1].PaymentDate
	result.OutstandingPrincipal = apd.New(100, 0)
	result.Events = []CashFlow{
		{PaymentDate: last, Amount: apd.New(-10, 0)},
		{PaymentDate: first, Amount: apd.New(5, 0)},
		{PaymentDate: last, Amount: apd.New(110, 0)},
		{PaymentDate: last, Amount: apd.New(-500, 0), detached: true},
	}
	options := SolveYieldOptions{apd.New(105, 0), DirtyPrice, PeriodicAct365F, 1}
	solved, err := result.SolveYield(options)
	if err != nil {
		t.Fatal(err)
	}
	assertSolvedWithin(t, "yield with same-day signed payments", solved.AnnualYield, apd.New(0, 0), apd.New(1, -15))

	result.Events[0].PaymentDate = first
	if _, err := result.SolveYield(options); err == nil || !strings.HasPrefix(err.Error(), "INVALID_YIELD_CASH_FLOWS:") {
		t.Errorf("negative date group returned %v, want INVALID_YIELD_CASH_FLOWS", err)
	}
	result.Events = []CashFlow{{PaymentDate: first, Amount: apd.New(0, 0)}}
	if _, err := result.SolveYield(options); err == nil || !strings.HasPrefix(err.Error(), "INVALID_YIELD_CASH_FLOWS:") {
		t.Errorf("all-zero cash flows returned %v, want INVALID_YIELD_CASH_FLOWS", err)
	}
	result.Events = nil
	if _, err := result.SolveYield(options); err == nil || !strings.HasPrefix(err.Error(), "NO_REMAINING_CASH_FLOWS:") {
		t.Errorf("empty cash flows returned %v, want NO_REMAINING_CASH_FLOWS", err)
	}
}

func assertSolvedWithin(t *testing.T, label string, got, want, tolerance *apd.Decimal) *apd.Decimal {
	t.Helper()
	var delta apd.Decimal
	if _, err := workingContext.Sub(&delta, got, want); err != nil {
		t.Fatal(err)
	}
	if delta.Abs(&delta).Cmp(tolerance) > 0 {
		t.Errorf("%s = %s, want %s within %s", label, got, want, tolerance)
	}
	return &delta
}
