package bond

import (
	"fmt"

	"github.com/cockroachdb/apd/v3"
)

// RedemptionPrice is the settlement value of a single future redemption.
type RedemptionPrice struct {
	DiscountedAmount *apd.Decimal
	Per100           *apd.Decimal
}

// PriceRedemption discounts a positive redemption cash amount using a
// settlement-relative discount factor and quotes it per 100 of outstanding principal.
func PriceRedemption(redemptionAmount, discountFactor, outstandingPrincipal *apd.Decimal) (RedemptionPrice, error) {
	if redemptionAmount == nil || redemptionAmount.Form != apd.Finite || redemptionAmount.Sign() <= 0 {
		return RedemptionPrice{}, fmt.Errorf("redemption amount must be finite and positive")
	}

	discounted, err := discountPayment(redemptionAmount, discountFactor)
	if err != nil {
		return RedemptionPrice{}, err
	}
	quote, err := amountPer100(discounted, outstandingPrincipal)
	if err != nil {
		return RedemptionPrice{}, err
	}
	return RedemptionPrice{DiscountedAmount: discounted, Per100: quote}, nil
}

func discountPayment(amount, factor *apd.Decimal) (*apd.Decimal, error) {
	if amount == nil || amount.Form != apd.Finite {
		return nil, fmt.Errorf("payment amount must be finite")
	}
	if factor == nil || factor.Form != apd.Finite || factor.Sign() <= 0 {
		return nil, fmt.Errorf("discount factor must be finite and positive")
	}

	var discounted apd.Decimal
	_, err := workingContext.Mul(&discounted, amount, factor)
	if err := checkPriceArithmetic("discount payment", &discounted, err); err != nil {
		return nil, err
	}
	return &discounted, nil
}

func amountPer100(amount, outstandingPrincipal *apd.Decimal) (*apd.Decimal, error) {
	if outstandingPrincipal == nil || outstandingPrincipal.Form != apd.Finite || outstandingPrincipal.Sign() <= 0 {
		return nil, fmt.Errorf("outstanding principal must be finite and positive")
	}

	var quote apd.Decimal
	_, err := workingContext.Mul(&quote, amount, apd.New(100, 0))
	if err := checkPriceArithmetic("scale amount per 100", &quote, err); err != nil {
		return nil, err
	}
	_, err = workingContext.Quo(&quote, &quote, outstandingPrincipal)
	if err := checkPriceArithmetic("divide by outstanding principal", &quote, err); err != nil {
		return nil, err
	}
	return &quote, nil
}

func checkPriceArithmetic(operation string, result *apd.Decimal, err error) error {
	if err != nil {
		return fmt.Errorf("NUMERIC_RANGE: %s: %w", operation, err)
	}
	if result.Form != apd.Finite {
		return fmt.Errorf("NUMERIC_RANGE: %s produced a non-finite result", operation)
	}
	return nil
}
