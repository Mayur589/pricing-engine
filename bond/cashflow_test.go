package bond

import (
	"strings"
	"testing"

	"github.com/cockroachdb/apd/v3"
)

func TestCashFlowsOnCouponPaymentDate(t *testing.T) {
	start := parseScheduleTestDate(t, "2025-01-02")
	couponDate := parseScheduleTestDate(t, "2026-01-02")
	maturity := parseScheduleTestDate(t, "2027-01-02")
	periods, err := RegularSchedule(start, maturity, 12, ScheduleRoll{Convention: DayOfMonth, Day: 2})
	if err != nil {
		t.Fatal(err)
	}
	calendar := weekdayTestCalendar(t, "2025-01-01", "2027-12-31")
	settlement, err := ResolveSettlement(SettlementInput{SettlementDate: &couponDate}, calendar, 0)
	if err != nil {
		t.Fatal(err)
	}
	face := apd.New(1000, 0)
	result, err := CashFlows(periods, Act365F, settlement, face, apd.New(5, -2), nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.SettlementDate != settlement || result.OutstandingPrincipal.Cmp(face) != 0 {
		t.Fatalf("settlement result = %+v, want %s with %s outstanding", result, settlement, face)
	}
	events := result.Events
	if len(events) != 2 || events[0].Type != CouponPayment || events[1].Type != PrincipalPayment || events[0].PaymentDate != maturity || events[1].PaymentDate != maturity {
		t.Fatalf("events = %+v, want only the maturity coupon, then principal", events)
	}
	price, err := PriceCashFlows(events, map[Date]*apd.Decimal{maturity: apd.New(90, -2)}, result.OutstandingPrincipal)
	if err != nil {
		t.Fatal(err)
	}
	if price.DiscountedAmount.Cmp(apd.New(945, 0)) != 0 {
		t.Errorf("settlement price = %s, want 945", price.DiscountedAmount)
	}
}

func TestCashFlowsAtOrAfterFinalPayment(t *testing.T) {
	start := parseScheduleTestDate(t, "2025-01-02")
	maturity := parseScheduleTestDate(t, "2026-01-02")
	periods, err := RegularSchedule(start, maturity, 12, ScheduleRoll{Convention: DayOfMonth, Day: 2})
	if err != nil {
		t.Fatal(err)
	}
	calendar := weekdayTestCalendar(t, "2025-01-01", "2026-12-31")
	for _, input := range []string{"2026-01-02", "2026-01-05"} {
		t.Run(input, func(t *testing.T) {
			date := parseScheduleTestDate(t, input)
			settlement, err := ResolveSettlement(SettlementInput{SettlementDate: &date}, calendar, 0)
			if err != nil {
				t.Fatal(err)
			}
			result, err := CashFlows(periods, Act365F, settlement, apd.New(1000, 0), apd.New(5, -2), apd.New(102, -2))
			if err != nil {
				t.Fatal(err)
			}
			if result.Events == nil || len(result.Events) != 0 || result.OutstandingPrincipal.Sign() != 0 || result.AccruedAmount == nil || result.AccruedAmount.Sign() != 0 {
				t.Fatalf("cash flows = %+v, want an empty list and zero principal and accrued interest", result)
			}
			_, err = result.Price(nil)
			if err == nil || !strings.HasPrefix(err.Error(), "NO_REMAINING_CASH_FLOWS:") {
				t.Errorf("Price error = %v, want NO_REMAINING_CASH_FLOWS", err)
			}
		})
	}
}

func TestCashFlowsAccrualAcrossDelayedPayment(t *testing.T) {
	start := parseScheduleTestDate(t, "2025-01-02")
	end := parseScheduleTestDate(t, "2025-07-02")
	firstEnd := parseScheduleTestDate(t, "2025-04-02")
	dayAfter := parseScheduleTestDate(t, "2025-04-03")
	periods, err := RegularSchedule(start, end, 3, ScheduleRoll{Convention: DayOfMonth, Day: 2})
	if err != nil {
		t.Fatal(err)
	}
	calendar := weekdayTestCalendar(t, "2025-01-01", "2025-12-31", firstEnd, dayAfter)
	periods, err = AdjustPaymentDates(periods, calendar, Following)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		settlement string
		want       *apd.Decimal
	}{
		{"2025-01-02", apd.New(0, 0)},
		{"2025-04-03", apd.New(91, -1)}, // First coupon fully earned and one day into the second.
		{"2025-04-04", apd.New(2, -1)},  // The first payment is due and only the second contributes.
	} {
		t.Run(tc.settlement, func(t *testing.T) {
			settlement := parseScheduleTestDate(t, tc.settlement)
			result, err := CashFlows(periods, Act360, settlement, apd.New(900, 0), apd.New(4, -2), nil)
			if err != nil {
				t.Fatal(err)
			}
			if result.AccruedAmount.Cmp(tc.want) != 0 {
				t.Errorf("accrued amount = %s, want %s", result.AccruedAmount, tc.want)
			}
			if settlement == dayAfter && result.Events[0].AccruedContribution.Cmp(apd.New(9, 0)) != 0 {
				t.Errorf("first coupon accrual = %s, want 9", result.Events[0].AccruedContribution)
			}
		})
	}
}

func TestFixedCashFlows(t *testing.T) {
	start := parseScheduleTestDate(t, "2025-01-02")
	firstEnd := parseScheduleTestDate(t, "2026-01-02")
	maturity := parseScheduleTestDate(t, "2027-01-02")
	periods, err := RegularSchedule(start, maturity, 12, ScheduleRoll{Convention: DayOfMonth, Day: 2})
	if err != nil {
		t.Fatal(err)
	}
	events, err := FixedCashFlows(periods, Act365F, apd.New(1000, 0), apd.New(5, -2), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []CashFlow{
		{PeriodIndex: 0, PaymentDate: firstEnd, Type: CouponPayment, Amount: apd.New(50, 0)},
		{PeriodIndex: 1, PaymentDate: maturity, Type: CouponPayment, Amount: apd.New(50, 0)},
		{PeriodIndex: 1, PaymentDate: maturity, Type: PrincipalPayment, Amount: apd.New(1000, 0)},
	}
	if len(events) != len(want) {
		t.Fatalf("got %d events, want %d", len(events), len(want))
	}
	for i, expected := range want {
		got := events[i]
		if got.PeriodIndex != expected.PeriodIndex || got.PaymentDate != expected.PaymentDate || got.Type != expected.Type || got.Amount.Cmp(expected.Amount) != 0 {
			t.Errorf("event %d = %+v, want %+v", i, got, expected)
		}
	}
}

func TestFixedCashFlowsSignedCouponAndRedemptionPremium(t *testing.T) {
	start := parseScheduleTestDate(t, "2025-01-02")
	end := parseScheduleTestDate(t, "2025-04-02")
	periods, err := RegularSchedule(start, end, 3, ScheduleRoll{Convention: DayOfMonth, Day: 2})
	if err != nil {
		t.Fatal(err)
	}
	events, err := FixedCashFlows(periods, Act360, apd.New(1000, 0), apd.New(-4, -2), apd.New(102, -2))
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Fatalf("got %d events, want 2", len(events))
	}
	if events[0].Amount.Cmp(apd.New(-10, 0)) != 0 || events[1].Amount.Cmp(apd.New(1020, 0)) != 0 {
		t.Errorf("got coupon %s and redemption %s, want -10 and 1020", events[0].Amount, events[1].Amount)
	}
}
