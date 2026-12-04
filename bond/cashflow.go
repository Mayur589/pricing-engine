package bond

import (
	"fmt"
	"slices"

	"github.com/cockroachdb/apd/v3"
)

// CashFlowType identifies a coupon or principal payment.
type CashFlowType string

const (
	CouponPayment    CashFlowType = "COUPON"
	PrincipalPayment CashFlowType = "PRINCIPAL"
)

// CashFlow is a scheduled payment in the bond's currency.
type CashFlow struct {
	PeriodIndex         int
	PaymentDate         Date
	Type                CashFlowType
	Amount              *apd.Decimal
	DetachmentDate      *Date        // Set for coupon events returned by CashFlows.
	AccruedContribution *apd.Decimal // Set for coupon events returned by CashFlows.
	detached            bool
}

// Entitled reports whether this event is included in the buyer's valuation.
// CashFlows evaluates coupon detachment at settlement.
func (event CashFlow) Entitled() bool {
	return !event.detached
}

// CashFlowResult reports the payments, accrued interest, and outstanding principal at settlement.
type CashFlowResult struct {
	SettlementDate       Date
	OutstandingPrincipal *apd.Decimal
	AccruedAmount        *apd.Decimal
	Events               []CashFlow
}

// CashFlows returns fixed-rate bullet bond payments due strictly after settlement,
// including detached coupons for audit, in payment order.
func CashFlows(periods []CouponPeriod, dayCount DayCount, settlement Date, faceAmount, annualRate, redemptionFactor *apd.Decimal) (CashFlowResult, error) {
	events, err := FixedCashFlows(periods, dayCount, faceAmount, annualRate, redemptionFactor)
	if err != nil {
		return CashFlowResult{}, err
	}
	events = slices.DeleteFunc(events, func(event CashFlow) bool {
		return event.PaymentDate.Compare(settlement) <= 0
	})
	result := CashFlowResult{
		SettlementDate:       settlement,
		OutstandingPrincipal: apd.New(0, 0),
		AccruedAmount:        apd.New(0, 0),
		Events:               events,
	}
	if len(events) > 0 {
		result.OutstandingPrincipal.Set(faceAmount)
	}
	for i := range events {
		event := &events[i]
		if event.Type != CouponPayment {
			continue
		}
		period := periods[event.PeriodIndex]
		detachmentDate := period.DetachmentDate()
		event.DetachmentDate = &detachmentDate
		event.detached = settlement.Compare(detachmentDate) >= 0
		earned, err := earnedCoupon(period, settlement, dayCount, faceAmount, annualRate)
		if err != nil {
			return CashFlowResult{}, fmt.Errorf("coupon period %d: %w", period.Index, err)
		}
		if event.detached {
			_, err = workingContext.Sub(earned, earned, event.Amount)
			if err := checkDecimalResult("subtract detached coupon from accrued interest", earned, err); err != nil {
				return CashFlowResult{}, fmt.Errorf("coupon period %d: %w", period.Index, err)
			}
		}
		event.AccruedContribution = earned
		_, err = workingContext.Add(result.AccruedAmount, result.AccruedAmount, earned)
		if err := checkDecimalResult("sum accrued coupons", result.AccruedAmount, err); err != nil {
			return CashFlowResult{}, err
		}
	}
	return result, nil
}

func earnedCoupon(period CouponPeriod, settlement Date, dayCount DayCount, openingPrincipal, annualRate *apd.Decimal) (*apd.Decimal, error) {
	if settlement.Compare(period.Start) <= 0 {
		return apd.New(0, 0), nil
	}
	accrualEnd := settlement
	if settlement.Compare(period.End) > 0 {
		accrualEnd = period.End
	}
	fraction, err := period.YearFraction(dayCount, period.Start, accrualEnd)
	if err != nil {
		return nil, err
	}
	return couponAmount(openingPrincipal, annualRate, fraction)
}

// FixedCashFlows calculates payments for a fixed-rate bullet bond in payment-date
// order. A nil redemption factor pays at par.
func FixedCashFlows(periods []CouponPeriod, dayCount DayCount, faceAmount, annualRate, redemptionFactor *apd.Decimal) ([]CashFlow, error) {
	if len(periods) == 0 || len(periods) > 1200 {
		return nil, fmt.Errorf("expected 1 to 1200 coupon periods")
	}
	if faceAmount == nil || faceAmount.Form != apd.Finite || faceAmount.Sign() <= 0 {
		return nil, fmt.Errorf("face amount must be finite and positive")
	}
	if annualRate == nil || annualRate.Form != apd.Finite || annualRate.Cmp(apd.New(-1, 0)) < 0 || annualRate.Cmp(apd.New(3, 0)) > 0 {
		return nil, fmt.Errorf("annual coupon rate must be finite and between -1 and 3")
	}
	if redemptionFactor == nil {
		redemptionFactor = apd.New(1, 0)
	}
	if redemptionFactor.Form != apd.Finite || redemptionFactor.Sign() <= 0 {
		return nil, fmt.Errorf("redemption factor must be finite and positive")
	}

	events := make([]CashFlow, 0, len(periods)+1)
	for i, period := range periods {
		if period.Index != i || period.Start.Compare(period.End) >= 0 || (i > 0 && period.Start != periods[i-1].End) {
			return nil, fmt.Errorf("coupon period %d must have a positive span and follow the schedule order", i)
		}
		fraction, err := period.YearFraction(dayCount, period.Start, period.End)
		if err != nil {
			return nil, fmt.Errorf("coupon period %d: %w", i, err)
		}
		amount, err := couponAmount(faceAmount, annualRate, fraction)
		if err != nil {
			return nil, fmt.Errorf("coupon period %d: %w", i, err)
		}
		events = append(events, CashFlow{PeriodIndex: i, PaymentDate: period.PaymentDate(), Type: CouponPayment, Amount: amount})
	}

	var redemption apd.Decimal
	_, err := workingContext.Mul(&redemption, faceAmount, redemptionFactor)
	if err := checkDecimalResult("calculate maturity redemption", &redemption, err); err != nil {
		return nil, err
	}
	last := periods[len(periods)-1]
	events = append(events, CashFlow{PeriodIndex: last.Index, PaymentDate: last.PaymentDate(), Type: PrincipalPayment, Amount: &redemption})
	slices.SortStableFunc(events, func(a, b CashFlow) int {
		return a.PaymentDate.Compare(b.PaymentDate)
	})
	return events, nil
}

func couponAmount(openingPrincipal, annualRate, fraction *apd.Decimal) (*apd.Decimal, error) {
	var amount apd.Decimal
	_, err := workingContext.Mul(&amount, openingPrincipal, annualRate)
	if err := checkDecimalResult("apply annual coupon rate", &amount, err); err != nil {
		return nil, err
	}
	_, err = workingContext.Mul(&amount, &amount, fraction)
	if err := checkDecimalResult("apply coupon year fraction", &amount, err); err != nil {
		return nil, err
	}
	return &amount, nil
}
