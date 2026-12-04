package bond

import (
	"strings"
	"testing"

	"github.com/cockroachdb/apd/v3"
)

func TestStepUpCashFlows(t *testing.T) {
	start := parseScheduleTestDate(t, "2025-01-02")
	change := parseScheduleTestDate(t, "2026-01-02")
	maturity := parseScheduleTestDate(t, "2027-01-02")
	periods, err := RegularSchedule(start, maturity, 12, ScheduleRoll{Convention: DayOfMonth, Day: 2})
	if err != nil {
		t.Fatal(err)
	}
	face := apd.New(1000, 0)
	rates := []CouponRateStep{{start, apd.New(5, -2)}, {change, apd.New(6, -2)}}
	result, err := StepUpCashFlows(periods, Act365F, start, face, rates, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []CashFlow{
		{Type: CouponPayment, PaymentDate: change, Amount: apd.New(50, 0), AnnualRate: rates[0].AnnualRate},
		{Type: CouponPayment, PaymentDate: maturity, Amount: apd.New(60, 0), AnnualRate: rates[1].AnnualRate},
		{Type: PrincipalPayment, PaymentDate: maturity, Amount: face},
	}
	if len(result.Events) != len(want) {
		t.Fatalf("got %d payments, want %d", len(result.Events), len(want))
	}
	for i, expected := range want {
		got := result.Events[i]
		if got.Type != expected.Type || got.PaymentDate != expected.PaymentDate || got.Amount.Cmp(expected.Amount) != 0 {
			t.Errorf("payment %d = %+v, want %+v", i, got, expected)
		}
		if expected.AnnualRate != nil && (got.AnnualRate == nil || got.AnnualRate.Cmp(expected.AnnualRate) != 0) {
			t.Errorf("payment %d rate = %v, want %s", i, got.AnnualRate, expected.AnnualRate)
		}
	}

	settlement := parseScheduleTestDate(t, "2026-05-28")
	result, err = StepUpCashFlows(periods, Act365F, settlement, face, rates, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Events) != 2 || result.AccruedAmount.Cmp(apd.New(24, 0)) != 0 {
		t.Errorf("settlement result = %+v, want two payments and 24 accrued at the 6%% rate", result)
	}
}

func TestStepUpCashFlowsKeepsRateUntilNextStep(t *testing.T) {
	start := parseScheduleTestDate(t, "2025-01-02")
	change := parseScheduleTestDate(t, "2027-01-02")
	maturity := parseScheduleTestDate(t, "2028-01-02")
	periods, err := RegularSchedule(start, maturity, 12, ScheduleRoll{Convention: DayOfMonth, Day: 2})
	if err != nil {
		t.Fatal(err)
	}
	rates := []CouponRateStep{{start, apd.New(5, -2)}, {change, apd.New(6, -2)}}
	result, err := StepUpCashFlows(periods, Act365F, start, apd.New(1000, 0), rates, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Events) != 4 || result.Events[1].Amount.Cmp(apd.New(50, 0)) != 0 || result.Events[2].Amount.Cmp(apd.New(60, 0)) != 0 {
		t.Errorf("events = %+v, want coupons of 50, 50, and 60 before redemption", result.Events)
	}
}

func TestStepUpCashFlowsRejectsInvalidRateLadder(t *testing.T) {
	start := parseScheduleTestDate(t, "2025-01-02")
	boundary := parseScheduleTestDate(t, "2026-01-02")
	intraperiod := parseScheduleTestDate(t, "2026-01-03")
	maturity := parseScheduleTestDate(t, "2027-01-02")
	periods, err := RegularSchedule(start, maturity, 12, ScheduleRoll{Convention: DayOfMonth, Day: 2})
	if err != nil {
		t.Fatal(err)
	}
	first := CouponRateStep{start, apd.New(5, -2)}
	second := CouponRateStep{boundary, apd.New(6, -2)}
	for _, tc := range []struct {
		name, want string
		rates      []CouponRateStep
	}{
		{"empty", "begin at accrual start", nil},
		{"missing initial rate", "begin at accrual start", []CouponRateStep{second}},
		{"duplicate date", "strictly increasing", []CouponRateStep{first, second, second}},
		{"descending dates", "strictly increasing", []CouponRateStep{first, second, first}},
		{"change inside a period", "unadjusted coupon period start", []CouponRateStep{first, {intraperiod, second.AnnualRate}}},
		{"change at maturity", "unadjusted coupon period start", []CouponRateStep{first, {maturity, second.AnnualRate}}},
		{"missing rate", "finite and between", []CouponRateStep{first, {boundary, nil}}},
		{"rate out of range", "finite and between", []CouponRateStep{first, {boundary, apd.New(31, -1)}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := StepUpCashFlows(periods, Act365F, start, apd.New(1000, 0), tc.rates, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
		})
	}
}
