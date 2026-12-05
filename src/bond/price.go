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

// CashFlowPrice is the settlement value of a list of payments and its quote per 100.
type CashFlowPrice struct {
	DiscountedAmount *apd.Decimal
	Per100           *apd.Decimal
}

// PriceBreakdown shows the dirty price, clean price, and accrued interest in
// currency and per 100 of outstanding principal.
type PriceBreakdown struct {
	SettlementDate       Date
	OutstandingPrincipal *apd.Decimal
	DirtyAmount          *apd.Decimal
	CleanAmount          *apd.Decimal
	AccruedAmount        *apd.Decimal
	DirtyPer100          *apd.Decimal
	CleanPer100          *apd.Decimal
	AccruedPer100        *apd.Decimal
	CurveRisk            *CurveRisk // Set by PriceCurve when risk is requested.
}

// Price discounts the settlement cash flows using factors keyed by payment date
// and reports the clean and dirty values at working precision.
func (result CashFlowResult) Price(factors map[Date]*apd.Decimal) (PriceBreakdown, error) {
	dirty, err := PriceCashFlows(result.Events, factors, result.OutstandingPrincipal)
	if err != nil {
		return PriceBreakdown{}, err
	}
	return result.priceBreakdown(dirty)
}

func (result CashFlowResult) priceBreakdown(dirty CashFlowPrice) (PriceBreakdown, error) {
	accruedAmount, outstandingPrincipal := result.AccruedAmount, result.OutstandingPrincipal
	accruedPer100, err := result.accruedPer100()
	if err != nil {
		return PriceBreakdown{}, err
	}

	var cleanAmount, cleanPer100 apd.Decimal
	_, err = workingContext.Sub(&cleanAmount, dirty.DiscountedAmount, accruedAmount)
	if err := checkDecimalResult("calculate clean amount", &cleanAmount, err); err != nil {
		return PriceBreakdown{}, err
	}
	_, err = workingContext.Sub(&cleanPer100, dirty.Per100, accruedPer100)
	if err := checkDecimalResult("calculate clean quote per 100", &cleanPer100, err); err != nil {
		return PriceBreakdown{}, err
	}
	return PriceBreakdown{
		SettlementDate:       result.SettlementDate,
		OutstandingPrincipal: new(apd.Decimal).Set(outstandingPrincipal),
		DirtyAmount:          dirty.DiscountedAmount,
		CleanAmount:          &cleanAmount,
		AccruedAmount:        new(apd.Decimal).Set(accruedAmount),
		DirtyPer100:          dirty.Per100,
		CleanPer100:          &cleanPer100,
		AccruedPer100:        accruedPer100,
	}, nil
}

func (result CashFlowResult) accruedPer100() (*apd.Decimal, error) {
	if result.AccruedAmount == nil || result.AccruedAmount.Form != apd.Finite {
		return nil, fmt.Errorf("accrued amount must be finite")
	}
	return amountPer100(result.AccruedAmount, result.OutstandingPrincipal)
}

// PriceRedemption discounts a positive redemption cash amount using a
// settlement-relative discount factor and quotes it per 100 of outstanding principal.
func PriceRedemption(redemptionAmount, discountFactor, outstandingPrincipal *apd.Decimal) (RedemptionPrice, error) {
	if redemptionAmount == nil || redemptionAmount.Form != apd.Finite || redemptionAmount.Sign() <= 0 {
		return RedemptionPrice{}, fmt.Errorf("redemption amount must be finite and positive")
	}

	price, err := pricePayments([]CashFlow{{Amount: redemptionAmount}}, outstandingPrincipal, func(Date) (*apd.Decimal, error) {
		return discountFactor, nil
	})
	return RedemptionPrice(price), err
}

// PriceCashFlows values entitled payments in the supplied order using settlement-
// relative factors keyed by payment date. Payments on the same date share a factor.
func PriceCashFlows(payments []CashFlow, factors map[Date]*apd.Decimal, outstandingPrincipal *apd.Decimal) (CashFlowPrice, error) {
	return pricePayments(payments, outstandingPrincipal, func(date Date) (*apd.Decimal, error) {
		factor, ok := factors[date]
		if !ok {
			return nil, fmt.Errorf("missing discount factor for payment date %s", date)
		}
		return factor, nil
	})
}

func pricePayments(payments []CashFlow, outstandingPrincipal *apd.Decimal, factorFor func(Date) (*apd.Decimal, error)) (CashFlowPrice, error) {
	var total *apd.Decimal
	for _, payment := range payments {
		if !payment.Entitled() {
			continue
		}
		factor, err := factorFor(payment.PaymentDate)
		if err != nil {
			return CashFlowPrice{}, err
		}
		discounted, err := discountPayment(payment.Amount, factor)
		if err != nil {
			return CashFlowPrice{}, err
		}
		if total == nil {
			total = discounted
			continue
		}
		_, err = workingContext.Add(total, total, discounted)
		if err := checkDecimalResult("sum discounted payments", total, err); err != nil {
			return CashFlowPrice{}, err
		}
	}
	if total == nil {
		return CashFlowPrice{}, fmt.Errorf("NO_REMAINING_CASH_FLOWS: expected at least one payment")
	}

	quote, err := amountPer100(total, outstandingPrincipal)
	if err != nil {
		return CashFlowPrice{}, err
	}
	return CashFlowPrice{DiscountedAmount: total, Per100: quote}, nil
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
	if err := checkDecimalResult("discount payment", &discounted, err); err != nil {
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
	if err := checkDecimalResult("scale amount per 100", &quote, err); err != nil {
		return nil, err
	}
	_, err = workingContext.Quo(&quote, &quote, outstandingPrincipal)
	if err := checkDecimalResult("divide by outstanding principal", &quote, err); err != nil {
		return nil, err
	}
	return &quote, nil
}
