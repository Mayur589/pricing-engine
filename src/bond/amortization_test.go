package bond

import (
	"strings"
	"testing"

	"github.com/cockroachdb/apd/v3"
)

func TestAmortizingCashFlows(t *testing.T) {
	start := parseScheduleTestDate(t, "2025-01-02")
	repaymentDate := parseScheduleTestDate(t, "2026-01-02")
	maturity := parseScheduleTestDate(t, "2027-01-02")
	periods, err := RegularSchedule(start, maturity, 12, ScheduleRoll{Convention: DayOfMonth, Day: 2})
	if err != nil {
		t.Fatal(err)
	}
	face := apd.New(1000, 0)
	rates := []CouponRateStep{{start, apd.New(5, -2)}}
	repayments := []PrincipalRepayment{{repaymentDate, apd.New(400, 0)}}
	redemptionFactor := apd.New(102, -2)
	result, err := AmortizingCashFlows(periods, ThirtyE360, start, face, rates, repayments, redemptionFactor)
	if err != nil {
		t.Fatal(err)
	}
	want := []CashFlow{
		{Type: CouponPayment, PaymentDate: repaymentDate, Amount: apd.New(50, 0), OpeningPrincipal: face},
		{Type: PrincipalPayment, PaymentDate: repaymentDate, Amount: apd.New(400, 0), PrincipalRetired: apd.New(400, 0)},
		{Type: CouponPayment, PaymentDate: maturity, Amount: apd.New(30, 0), OpeningPrincipal: apd.New(600, 0)},
		{Type: PrincipalPayment, PaymentDate: maturity, Amount: apd.New(612, 0), PrincipalRetired: apd.New(600, 0)},
	}
	if len(result.Events) != len(want) {
		t.Fatalf("got %d payments, want %d", len(result.Events), len(want))
	}
	for i, expected := range want {
		got := result.Events[i]
		if got.Type != expected.Type || got.PaymentDate != expected.PaymentDate || got.Amount.Cmp(expected.Amount) != 0 {
			t.Errorf("payment %d = %+v, want %+v", i, got, expected)
		}
		if expected.OpeningPrincipal != nil && (got.OpeningPrincipal == nil || got.OpeningPrincipal.Cmp(expected.OpeningPrincipal) != 0) {
			t.Errorf("payment %d opening principal = %v, want %s", i, got.OpeningPrincipal, expected.OpeningPrincipal)
		}
		if expected.PrincipalRetired != nil && (got.PrincipalRetired == nil || got.PrincipalRetired.Cmp(expected.PrincipalRetired) != 0) {
			t.Errorf("payment %d principal retired = %v, want %s", i, got.PrincipalRetired, expected.PrincipalRetired)
		}
	}

	result, err = AmortizingCashFlows(periods, ThirtyE360, repaymentDate, face, rates, repayments, redemptionFactor)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Events) != 2 || result.Events[0].PaymentDate != maturity || result.Events[1].PaymentDate != maturity || result.OutstandingPrincipal.Cmp(apd.New(600, 0)) != 0 {
		t.Fatalf("repayment date result = %+v, want only maturity events and 600 outstanding", result)
	}
	price, err := result.Price(map[Date]*apd.Decimal{maturity: apd.New(1, 0)})
	if err != nil {
		t.Fatal(err)
	}
	if price.DirtyAmount.Cmp(apd.New(642, 0)) != 0 || price.DirtyPer100.Cmp(apd.New(107, 0)) != 0 {
		t.Errorf("price = %+v, want 642 currency and 107 per 100", price)
	}

	afterMaturity := parseScheduleTestDate(t, "2027-01-04")
	result, err = AmortizingCashFlows(periods, ThirtyE360, afterMaturity, face, rates, repayments, redemptionFactor)
	if err != nil || len(result.Events) != 0 || result.OutstandingPrincipal.Sign() != 0 {
		t.Errorf("final payment result = (%+v, %v), want no events and zero outstanding", result, err)
	}
}

func TestAmortizingCashFlowsUsesAdjustedPaymentForOutstandingPrincipal(t *testing.T) {
	start := parseScheduleTestDate(t, "2025-01-02")
	repaymentEnd := parseScheduleTestDate(t, "2026-01-02")
	repaymentDate := parseScheduleTestDate(t, "2026-01-05")
	maturity := parseScheduleTestDate(t, "2027-01-02")
	periods, err := RegularSchedule(start, maturity, 12, ScheduleRoll{Convention: DayOfMonth, Day: 2})
	if err != nil {
		t.Fatal(err)
	}
	calendar := weekdayTestCalendar(t, "2025-01-01", "2027-12-31", repaymentEnd)
	periods, err = AdjustPaymentDates(periods, calendar, Following)
	if err != nil {
		t.Fatal(err)
	}
	face := apd.New(1000, 0)
	rates := []CouponRateStep{{start, apd.New(5, -2)}, {repaymentEnd, apd.New(6, -2)}}
	repayments := []PrincipalRepayment{{repaymentEnd, apd.New(400, 0)}}
	result, err := AmortizingCashFlows(periods, ThirtyE360, repaymentEnd, face, rates, repayments, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Events) != 4 || result.Events[1].PaymentDate != repaymentDate || result.OutstandingPrincipal.Cmp(face) != 0 {
		t.Fatalf("delayed repayment result = %+v, want 1000 outstanding until %s", result, repaymentDate)
	}
	if result.AccruedAmount.Cmp(apd.New(50, 0)) != 0 || result.Events[2].OpeningPrincipal.Cmp(apd.New(600, 0)) != 0 || result.Events[2].Amount.Cmp(apd.New(36, 0)) != 0 {
		t.Errorf("delayed repayment result = %+v, want 50 accrued and a 36 second coupon on 600", result)
	}
	result, err = AmortizingCashFlows(periods, ThirtyE360, repaymentDate, face, rates, repayments, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.OutstandingPrincipal.Cmp(apd.New(600, 0)) != 0 || result.AccruedAmount.Cmp(apd.New(3, -1)) != 0 {
		t.Errorf("paid repayment result = %+v, want 600 outstanding and 0.3 accrued in the second period", result)
	}
}

func TestAmortizingCashFlowsRejectsInvalidRepayments(t *testing.T) {
	start := parseScheduleTestDate(t, "2025-01-02")
	firstEnd := parseScheduleTestDate(t, "2026-01-02")
	secondEnd := parseScheduleTestDate(t, "2027-01-02")
	maturity := parseScheduleTestDate(t, "2028-01-02")
	offGrid := parseScheduleTestDate(t, "2026-01-03")
	periods, err := RegularSchedule(start, maturity, 12, ScheduleRoll{Convention: DayOfMonth, Day: 2})
	if err != nil {
		t.Fatal(err)
	}
	first := PrincipalRepayment{firstEnd, apd.New(400, 0)}
	for _, tc := range []struct {
		name, want string
		repayments []PrincipalRepayment
	}{
		{"duplicate", "strictly increasing", []PrincipalRepayment{first, first}},
		{"descending", "strictly increasing", []PrincipalRepayment{{secondEnd, apd.New(100, 0)}, first}},
		{"inside period", "unadjusted coupon end before maturity", []PrincipalRepayment{{offGrid, first.Amount}}},
		{"at maturity", "unadjusted coupon end before maturity", []PrincipalRepayment{{maturity, first.Amount}}},
		{"zero amount", "finite and positive", []PrincipalRepayment{{firstEnd, apd.New(0, 0)}}},
		{"no residual", "positive principal at maturity", []PrincipalRepayment{first, {secondEnd, apd.New(600, 0)}}},
		{"overpayment", "positive principal at maturity", []PrincipalRepayment{first, {secondEnd, apd.New(601, 0)}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := AmortizingCashFlows(periods, ThirtyE360, start, apd.New(1000, 0), []CouponRateStep{{start, apd.New(5, -2)}}, tc.repayments, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
		})
	}
}
