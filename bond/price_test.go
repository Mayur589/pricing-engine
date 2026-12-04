package bond

import (
	"strings"
	"testing"

	"github.com/cockroachdb/apd/v3"
)

func TestPriceRedemption(t *testing.T) {
	// A 1.02 redemption factor on 1000 of face produces 1020 of cash.
	price, err := PriceRedemption(apd.New(1020, 0), apd.New(95, -2), apd.New(1000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if want := apd.New(969, 0); price.DiscountedAmount.Cmp(want) != 0 {
		t.Errorf("discounted amount = %s, want %s", price.DiscountedAmount, want)
	}
	if want := apd.New(9690, -2); price.Per100.Cmp(want) != 0 {
		t.Errorf("price per 100 = %s, want %s", price.Per100, want)
	}
}

func TestPriceRedemptionInvalidInputs(t *testing.T) {
	one := apd.New(1, 0)
	zero := apd.New(0, 0)
	for _, tc := range []struct {
		name                      string
		amount, factor, principal *apd.Decimal
		wantError                 string
	}{
		{"nonpositive redemption", zero, one, one, "redemption amount"},
		{"missing factor", one, nil, one, "discount factor"},
		{"non-finite factor", one, &apd.Decimal{Form: apd.Infinite}, one, "discount factor"},
		{"nonpositive factor", one, zero, one, "discount factor"},
		{"nonpositive principal", one, one, zero, "outstanding principal"},
		{"overflow", apd.New(1, apd.MaxExponent), apd.New(10, 0), one, "NUMERIC_RANGE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := PriceRedemption(tc.amount, tc.factor, tc.principal)
			if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Errorf("PriceRedemption error = %v, want %q", err, tc.wantError)
			}
		})
	}
}

func TestDiscountPaymentSupportsSignedCashFlows(t *testing.T) {
	amount, err := discountPayment(apd.New(-50, 0), apd.New(11, -1))
	if err != nil {
		t.Fatal(err)
	}
	if want := apd.New(-55, 0); amount.Cmp(want) != 0 {
		t.Errorf("discounted amount = %s, want %s", amount, want)
	}
}

func TestPriceCashFlows(t *testing.T) {
	issue := parseScheduleTestDate(t, "2025-01-02")
	firstPayment := parseScheduleTestDate(t, "2026-01-02")
	maturity := parseScheduleTestDate(t, "2027-01-02")
	face := apd.New(1000, 0)
	periods, err := RegularSchedule(issue, maturity, 12, ScheduleRoll{Convention: DayOfMonth, Day: 2})
	if err != nil {
		t.Fatal(err)
	}
	payments, err := FixedCashFlows(periods, Act365F, face, apd.New(5, -2), nil)
	if err != nil {
		t.Fatal(err)
	}
	factors := map[Date]*apd.Decimal{firstPayment: apd.New(95, -2), maturity: apd.New(90, -2)}
	price, err := PriceCashFlows(payments, factors, face)
	if err != nil {
		t.Fatal(err)
	}
	if want := apd.New(99250, -2); price.DiscountedAmount.Cmp(want) != 0 {
		t.Errorf("discounted amount = %s, want %s", price.DiscountedAmount, want)
	}
	if want := apd.New(9925, -2); price.Per100.Cmp(want) != 0 {
		t.Errorf("price per 100 = %s, want %s", price.Per100, want)
	}

	delete(factors, maturity)
	if _, err := PriceCashFlows(payments, factors, face); err == nil || !strings.Contains(err.Error(), maturity.String()) {
		t.Errorf("missing-factor error = %v, want the payment date %s", err, maturity)
	}
}

func TestPriceCashFlowsSumsInPaymentOrder(t *testing.T) {
	date := parseScheduleTestDate(t, "2027-01-02")
	payments := []CashFlow{
		{PaymentDate: date, Amount: apd.New(1, 42)},
		{PaymentDate: date, Amount: apd.New(-1, 42)},
		{PaymentDate: date, Amount: apd.New(1, 0)},
	}
	// The first two payments cancel before the last payment is added. Adding
	// the last payment to either large amount first would round it away.
	price, err := PriceCashFlows(payments, map[Date]*apd.Decimal{date: apd.New(1, 0)}, apd.New(100, 0))
	if err != nil {
		t.Fatal(err)
	}
	if want := apd.New(1, 0); price.DiscountedAmount.Cmp(want) != 0 {
		t.Errorf("discounted amount = %s, want %s", price.DiscountedAmount, want)
	}
}

func TestPriceAtSettlementWithAccruedInterest(t *testing.T) {
	issue := parseScheduleTestDate(t, "2025-01-02")
	settlement := parseScheduleTestDate(t, "2025-05-28")
	firstPayment := parseScheduleTestDate(t, "2026-01-02")
	maturity := parseScheduleTestDate(t, "2027-01-02")
	periods, err := RegularSchedule(issue, maturity, 12, ScheduleRoll{Convention: DayOfMonth, Day: 2})
	if err != nil {
		t.Fatal(err)
	}
	result, err := CashFlows(periods, Act365F, settlement, apd.New(1000, 0), apd.New(5, -2), nil)
	if err != nil {
		t.Fatal(err)
	}
	if issue.DaysUntil(settlement) != 146 || result.AccruedAmount.Cmp(apd.New(20, 0)) != 0 {
		t.Fatalf("got %d accrued days and %s interest, want 146 days and 20 interest", issue.DaysUntil(settlement), result.AccruedAmount)
	}
	price, err := result.Price(map[Date]*apd.Decimal{firstPayment: apd.New(95, -2), maturity: apd.New(90, -2)})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		field     string
		got, want *apd.Decimal
	}{
		{"dirty amount", price.DirtyAmount, apd.New(99250, -2)},
		{"clean amount", price.CleanAmount, apd.New(97250, -2)},
		{"accrued amount", price.AccruedAmount, apd.New(20, 0)},
		{"dirty per 100", price.DirtyPer100, apd.New(9925, -2)},
		{"clean per 100", price.CleanPer100, apd.New(9725, -2)},
		{"accrued per 100", price.AccruedPer100, apd.New(2, 0)},
	} {
		if tc.got.Cmp(tc.want) != 0 {
			t.Errorf("%s = %s, want %s", tc.field, tc.got, tc.want)
		}
	}
}
