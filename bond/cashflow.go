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

// CouponRateSource identifies where the annual rate for a coupon came from.
type CouponRateSource string

const (
	ContractRate   CouponRateSource = "CONTRACT"
	FixingRate     CouponRateSource = "FIXING"
	ProjectionRate CouponRateSource = "PROJECTION"
)

// CashFlow is a scheduled payment in the bond's currency.
type CashFlow struct {
	PeriodIndex         int
	PaymentDate         Date
	Type                CashFlowType
	Amount              *apd.Decimal
	OpeningPrincipal    *apd.Decimal // Set for coupon events.
	PrincipalRetired    *apd.Decimal // Set for principal events, in nominal units.
	AnnualRate          *apd.Decimal // Set for coupon events.
	YearFraction        *apd.Decimal // Set for coupon events.
	RateSource          CouponRateSource
	FixingDate          *Date        // Set for floating coupon events.
	DetachmentDate      *Date        // Set when coupon entitlement is evaluated at settlement.
	AccruedContribution *apd.Decimal // Set when coupon accrual is evaluated at settlement.
	detached            bool
}

// Entitled reports whether this event is included in the buyer's valuation.
// Cash-flow audits evaluate coupon detachment at settlement.
func (event CashFlow) Entitled() bool {
	return !event.detached
}

// CashFlowResult reports the payments, accrued interest, and outstanding principal at settlement.
type CashFlowResult struct {
	SettlementDate       Date
	OutstandingPrincipal *apd.Decimal
	AccruedAmount        *apd.Decimal
	Events               []CashFlow
	accrualStart         *Date
}

// CouponRateStep sets the annual rate from an unadjusted coupon period start.
type CouponRateStep struct {
	EffectiveDate Date
	AnnualRate    *apd.Decimal
}

// PrincipalRepayment retires a nominal amount at par on a coupon's payment date.
// PeriodEnd identifies that coupon by its unadjusted end date.
type PrincipalRepayment struct {
	PeriodEnd Date
	Amount    *apd.Decimal
}

// CashFlows returns fixed-rate bullet bond payments due strictly after settlement,
// including detached coupons for audit, in payment order.
func CashFlows(periods []CouponPeriod, dayCount DayCount, settlement Date, faceAmount, annualRate, redemptionFactor *apd.Decimal) (CashFlowResult, error) {
	events, err := FixedCashFlows(periods, dayCount, faceAmount, annualRate, redemptionFactor)
	if err != nil {
		return CashFlowResult{}, err
	}
	return cashFlowsAtSettlement(periods, dayCount, settlement, faceAmount, events)
}

// StepUpCashFlows reports the buyer's scheduled cash flows and accrued interest
// using a rate ladder that begins at the bond's accrual start.
func StepUpCashFlows(periods []CouponPeriod, dayCount DayCount, settlement Date, faceAmount *apd.Decimal, rates []CouponRateStep, redemptionFactor *apd.Decimal) (CashFlowResult, error) {
	return AmortizingCashFlows(periods, dayCount, settlement, faceAmount, rates, nil, redemptionFactor)
}

// AmortizingCashFlows reports payments and accrued interest for a coupon bond
// with optional intermediate repayments. A single rate step sets a fixed rate.
func AmortizingCashFlows(periods []CouponPeriod, dayCount DayCount, settlement Date, faceAmount *apd.Decimal, rates []CouponRateStep, repayments []PrincipalRepayment, redemptionFactor *apd.Decimal) (CashFlowResult, error) {
	events, err := contractualCashFlows(periods, dayCount, faceAmount, rates, repayments, redemptionFactor)
	if err != nil {
		return CashFlowResult{}, err
	}
	return cashFlowsAtSettlement(periods, dayCount, settlement, faceAmount, events)
}

func cashFlowsAtSettlement(periods []CouponPeriod, dayCount DayCount, settlement Date, faceAmount *apd.Decimal, events []CashFlow) (CashFlowResult, error) {
	outstanding := new(apd.Decimal).Set(faceAmount)
	firstFuture := 0
	for firstFuture < len(events) && events[firstFuture].PaymentDate.Compare(settlement) <= 0 {
		event := events[firstFuture]
		if event.Type == PrincipalPayment {
			if err := retirePrincipal(outstanding, event.PrincipalRetired); err != nil {
				return CashFlowResult{}, err
			}
		}
		firstFuture++
	}
	events = slices.Delete(events, 0, firstFuture)
	result := CashFlowResult{
		SettlementDate:       settlement,
		OutstandingPrincipal: outstanding,
		AccruedAmount:        apd.New(0, 0),
		Events:               events,
	}
	if len(periods) > 0 {
		accrualStart := periods[0].Start
		result.accrualStart = &accrualStart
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
		earned, err := earnedCoupon(period, settlement, dayCount, event.OpeningPrincipal, event.AnnualRate)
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
	if len(periods) == 0 {
		return nil, fmt.Errorf("expected 1 to 1200 coupon periods")
	}
	rates := []CouponRateStep{{EffectiveDate: periods[0].Start, AnnualRate: annualRate}}
	return contractualCashFlows(periods, dayCount, faceAmount, rates, nil, redemptionFactor)
}

type resolvedCouponRate struct {
	annualRate *apd.Decimal
	source     CouponRateSource
	fixingDate *Date
}

func contractualCashFlows(periods []CouponPeriod, dayCount DayCount, faceAmount *apd.Decimal, rates []CouponRateStep, repayments []PrincipalRepayment, redemptionFactor *apd.Decimal) ([]CashFlow, error) {
	if len(periods) == 0 {
		return nil, fmt.Errorf("expected 1 to 1200 coupon periods")
	}
	if err := validateCouponRates(periods, rates); err != nil {
		return nil, err
	}
	rateIndex := 0
	return scheduledCashFlows(periods, dayCount, faceAmount, repayments, redemptionFactor, func(period CouponPeriod) (resolvedCouponRate, error) {
		if next := rateIndex + 1; next < len(rates) && rates[next].EffectiveDate == period.Start {
			rateIndex = next
		}
		return resolvedCouponRate{annualRate: rates[rateIndex].AnnualRate, source: ContractRate}, nil
	})
}

// resolveRate may return an empty rate for a coupon whose payment is already due.
func scheduledCashFlows(periods []CouponPeriod, dayCount DayCount, faceAmount *apd.Decimal, repayments []PrincipalRepayment, redemptionFactor *apd.Decimal, resolveRate func(CouponPeriod) (resolvedCouponRate, error)) ([]CashFlow, error) {
	if len(periods) == 0 || len(periods) > 1200 {
		return nil, fmt.Errorf("expected 1 to 1200 coupon periods")
	}
	if faceAmount == nil || faceAmount.Form != apd.Finite || faceAmount.Sign() <= 0 {
		return nil, fmt.Errorf("face amount must be finite and positive")
	}
	if err := validateRepayments(periods, repayments); err != nil {
		return nil, err
	}
	if redemptionFactor == nil {
		redemptionFactor = apd.New(1, 0)
	}
	if redemptionFactor.Form != apd.Finite || redemptionFactor.Sign() <= 0 {
		return nil, fmt.Errorf("redemption factor must be finite and positive")
	}

	balance := new(apd.Decimal).Set(faceAmount)
	events := make([]CashFlow, 0, len(periods)+len(repayments)+1)
	for i, period := range periods {
		if period.Index != i || period.Start.Compare(period.End) >= 0 || (i > 0 && period.Start != periods[i-1].End) {
			return nil, fmt.Errorf("coupon period %d must have a positive span and follow the schedule order", i)
		}
		rate, err := resolveRate(period)
		if err != nil {
			return nil, err
		}
		if rate.annualRate != nil {
			coupon, err := couponPayment(period, dayCount, balance, rate)
			if err != nil {
				return nil, fmt.Errorf("coupon period %d: %w", i, err)
			}
			events = append(events, coupon)
		}
		if len(repayments) > 0 && repayments[0].PeriodEnd == period.End {
			nominal := repayments[0].Amount
			if err := retirePrincipal(balance, nominal); err != nil {
				return nil, err
			}
			if balance.Sign() <= 0 {
				return nil, fmt.Errorf("principal repayments must leave positive principal at maturity")
			}
			events = append(events, CashFlow{
				PeriodIndex:      i,
				PaymentDate:      period.PaymentDate(),
				Type:             PrincipalPayment,
				Amount:           new(apd.Decimal).Set(nominal),
				PrincipalRetired: new(apd.Decimal).Set(nominal),
			})
			repayments = repayments[1:]
		}
	}

	last := periods[len(periods)-1]
	redemption, err := maturityRedemption(last.Index, last.PaymentDate(), balance, redemptionFactor)
	if err != nil {
		return nil, err
	}
	events = append(events, redemption)
	slices.SortStableFunc(events, func(a, b CashFlow) int {
		return a.PaymentDate.Compare(b.PaymentDate)
	})
	return events, nil
}

func maturityRedemption(periodIndex int, payment Date, balance, factor *apd.Decimal) (CashFlow, error) {
	var amount apd.Decimal
	_, err := workingContext.Mul(&amount, balance, factor)
	if err := checkDecimalResult("calculate maturity redemption", &amount, err); err != nil {
		return CashFlow{}, err
	}
	return CashFlow{
		PeriodIndex: periodIndex, PaymentDate: payment, Type: PrincipalPayment,
		Amount: &amount, PrincipalRetired: new(apd.Decimal).Set(balance),
	}, nil
}

func couponPayment(period CouponPeriod, dayCount DayCount, balance *apd.Decimal, rate resolvedCouponRate) (CashFlow, error) {
	fraction, err := period.YearFraction(dayCount, period.Start, period.End)
	if err != nil {
		return CashFlow{}, err
	}
	amount, err := couponAmount(balance, rate.annualRate, fraction)
	if err != nil {
		return CashFlow{}, err
	}
	return CashFlow{
		PeriodIndex:      period.Index,
		PaymentDate:      period.PaymentDate(),
		Type:             CouponPayment,
		Amount:           amount,
		OpeningPrincipal: new(apd.Decimal).Set(balance),
		AnnualRate:       new(apd.Decimal).Set(rate.annualRate),
		YearFraction:     fraction,
		RateSource:       rate.source,
		FixingDate:       rate.fixingDate,
	}, nil
}

func validateRepayments(periods []CouponPeriod, repayments []PrincipalRepayment) error {
	periodIndex := 0
	for i, repayment := range repayments {
		if i > 0 && repayment.PeriodEnd.Compare(repayments[i-1].PeriodEnd) <= 0 {
			return fmt.Errorf("principal repayment dates must be strictly increasing at %s", repayment.PeriodEnd)
		}
		if repayment.Amount == nil || repayment.Amount.Form != apd.Finite || repayment.Amount.Sign() <= 0 {
			return fmt.Errorf("principal repayment amount on %s must be finite and positive", repayment.PeriodEnd)
		}
		for periodIndex < len(periods)-1 && periods[periodIndex].End.Compare(repayment.PeriodEnd) < 0 {
			periodIndex++
		}
		if periodIndex == len(periods)-1 || periods[periodIndex].End != repayment.PeriodEnd {
			return fmt.Errorf("principal repayment date %s must be an unadjusted coupon end before maturity", repayment.PeriodEnd)
		}
	}
	return nil
}

func retirePrincipal(balance, nominal *apd.Decimal) error {
	_, err := apd.BaseContext.Sub(balance, balance, nominal)
	return checkDecimalResult("subtract nominal principal retired", balance, err)
}

func validateCouponRates(periods []CouponPeriod, rates []CouponRateStep) error {
	if len(rates) == 0 || rates[0].EffectiveDate != periods[0].Start {
		return fmt.Errorf("coupon rate ladder must begin at accrual start %s", periods[0].Start)
	}

	minimum, maximum := apd.New(-1, 0), apd.New(3, 0)
	periodIndex := 0
	for i, entry := range rates {
		if i > 0 && entry.EffectiveDate.Compare(rates[i-1].EffectiveDate) <= 0 {
			return fmt.Errorf("coupon rate dates must be strictly increasing at %s", entry.EffectiveDate)
		}
		rate := entry.AnnualRate
		if rate == nil || rate.Form != apd.Finite || rate.Cmp(minimum) < 0 || rate.Cmp(maximum) > 0 {
			return fmt.Errorf("annual coupon rate on %s must be finite and between -1 and 3", entry.EffectiveDate)
		}
		for periodIndex < len(periods) && periods[periodIndex].Start.Compare(entry.EffectiveDate) < 0 {
			periodIndex++
		}
		if periodIndex == len(periods) || periods[periodIndex].Start != entry.EffectiveDate {
			return fmt.Errorf("coupon rate date %s must be an unadjusted coupon period start", entry.EffectiveDate)
		}
	}
	return nil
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
