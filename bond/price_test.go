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
