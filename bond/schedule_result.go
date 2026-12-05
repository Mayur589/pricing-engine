package bond

import (
	"fmt"
	"slices"

	"github.com/cockroachdb/apd/v3"
)

// ScheduledCoupon contains the schedule and nominal opening balance of a coupon.
type ScheduledCoupon struct {
	CouponPeriod
	YearFraction     *apd.Decimal
	OpeningPrincipal *apd.Decimal
}

// ScheduleResult contains contractual coupon periods and principal payments.
type ScheduleResult struct {
	Coupons     []ScheduledCoupon
	Redemptions []CashFlow
}

// BuildSchedule reports the full coupon grid and principal payments without
// resolving rates or using market data.
func BuildSchedule(periods []CouponPeriod, dayCount DayCount, faceAmount *apd.Decimal, repayments []PrincipalRepayment, redemptionFactor *apd.Decimal) (ScheduleResult, error) {
	zero := apd.New(0, 0)
	events, err := scheduledCashFlows(periods, dayCount, faceAmount, repayments, redemptionFactor, func(CouponPeriod) (resolvedCouponRate, error) {
		return resolvedCouponRate{annualRate: zero}, nil
	})
	if err != nil {
		return ScheduleResult{}, err
	}
	result := ScheduleResult{Coupons: make([]ScheduledCoupon, len(periods)), Redemptions: make([]CashFlow, 0, len(repayments)+1)}
	for _, event := range events {
		if event.Type == PrincipalPayment {
			result.Redemptions = append(result.Redemptions, event)
			continue
		}
		period := periods[event.PeriodIndex]
		period.ReferencePeriods = slices.Clone(period.ReferencePeriods)
		result.Coupons[event.PeriodIndex] = ScheduledCoupon{period, event.YearFraction, event.OpeningPrincipal}
	}
	return result, nil
}

// ZeroCouponRedemption returns the sole payment of a zero-coupon bond.
func ZeroCouponRedemption(payment Date, faceAmount, redemptionFactor *apd.Decimal) (CashFlow, error) {
	if faceAmount == nil || faceAmount.Form != apd.Finite || faceAmount.Sign() <= 0 {
		return CashFlow{}, fmt.Errorf("INVALID_TERMS: face amount must be finite and positive")
	}
	if redemptionFactor == nil {
		redemptionFactor = apd.New(1, 0)
	}
	if redemptionFactor.Form != apd.Finite || redemptionFactor.Sign() <= 0 {
		return CashFlow{}, fmt.Errorf("INVALID_TERMS: redemption factor must be finite and positive")
	}
	return maturityRedemption(0, payment, faceAmount, redemptionFactor)
}

// ZeroCouponCashFlows evaluates the zero-coupon redemption at settlement.
func ZeroCouponCashFlows(accrualStart, payment, settlement Date, faceAmount, redemptionFactor *apd.Decimal) (CashFlowResult, error) {
	if payment.Compare(accrualStart) <= 0 {
		return CashFlowResult{}, fmt.Errorf("INVALID_SCHEDULE: payment date must be after accrual start")
	}
	event, err := ZeroCouponRedemption(payment, faceAmount, redemptionFactor)
	if err != nil {
		return CashFlowResult{}, err
	}
	result, err := cashFlowsAtSettlement(nil, "", settlement, faceAmount, []CashFlow{event})
	if err != nil {
		return CashFlowResult{}, err
	}
	result.accrualStart = &accrualStart
	return result, nil
}
