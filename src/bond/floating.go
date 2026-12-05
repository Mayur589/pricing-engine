package bond

import (
	"fmt"

	"github.com/cockroachdb/apd/v3"
)

// FloatingCouponTerms describes how an index observation becomes a coupon rate.
// Nil gearing uses 1 and nil spread uses 0. Nil floor and cap are unbounded.
type FloatingCouponTerms struct {
	Currency              string
	IndexID               string
	FixingCalendar        *BusinessCalendar
	FixingLagBusinessDays int
	Gearing               *apd.Decimal
	Spread                *apd.Decimal
	Floor                 *apd.Decimal
	Cap                   *apd.Decimal
}

// FloatingCashFlows resolves outstanding coupons from a market snapshot and
// evaluates their accrued interest and entitlement at settlement.
func FloatingCashFlows(periods []CouponPeriod, dayCount DayCount, settlement Date, faceAmount *apd.Decimal, terms FloatingCouponTerms, repayments []PrincipalRepayment, redemptionFactor *apd.Decimal, snapshot *MarketSnapshot) (CashFlowResult, error) {
	if err := terms.validate(); err != nil {
		return CashFlowResult{}, err
	}
	var index IndexDefinition
	if snapshot != nil {
		var found bool
		index, found = snapshot.Index(terms.IndexID)
		if !found {
			return CashFlowResult{}, fmt.Errorf("INVALID_TERMS: unknown floating index %q", terms.IndexID)
		}
		if index.Currency != terms.Currency {
			return CashFlowResult{}, fmt.Errorf("CURRENCY_MISMATCH: index %q uses %s, bond uses %s", index.IndexID, index.Currency, terms.Currency)
		}
	}
	events, err := scheduledCashFlows(periods, dayCount, faceAmount, repayments, redemptionFactor, func(period CouponPeriod) (resolvedCouponRate, error) {
		if period.PaymentDate().Compare(settlement) <= 0 {
			return resolvedCouponRate{}, nil
		}
		if snapshot == nil {
			return resolvedCouponRate{}, fmt.Errorf("MISSING_MARKET: a market snapshot is required for outstanding floating coupons")
		}
		return terms.resolveCouponRate(period, index, snapshot)
	})
	if err != nil {
		return CashFlowResult{}, err
	}
	return cashFlowsAtSettlement(periods, dayCount, settlement, faceAmount, events)
}

func (terms FloatingCouponTerms) validate() error {
	if !marketCurrency.MatchString(terms.Currency) || !marketIdentifier.MatchString(terms.IndexID) {
		return fmt.Errorf("INVALID_TERMS: floating coupon requires a valid currency and index ID")
	}
	if terms.FixingCalendar == nil || terms.FixingLagBusinessDays < 0 || terms.FixingLagBusinessDays > 31 {
		return fmt.Errorf("INVALID_TERMS: floating coupon requires a fixing calendar and a lag between 0 and 31 business days")
	}
	if gearing := terms.Gearing; gearing != nil && (gearing.Form != apd.Finite || gearing.Sign() < 0 || gearing.Cmp(apd.New(10, 0)) > 0) {
		return fmt.Errorf("INVALID_TERMS: floating coupon gearing must be between 0 and 10")
	}
	minimum, maximum := apd.New(-1, 0), apd.New(3, 0)
	for _, field := range []struct {
		name  string
		value *apd.Decimal
	}{{"spread", terms.Spread}, {"floor", terms.Floor}, {"cap", terms.Cap}} {
		if v := field.value; v != nil && (v.Form != apd.Finite || v.Cmp(minimum) < 0 || v.Cmp(maximum) > 0) {
			return fmt.Errorf("INVALID_TERMS: floating coupon %s must be between -1 and 3", field.name)
		}
	}
	if terms.Floor != nil && terms.Cap != nil && terms.Floor.Cmp(terms.Cap) > 0 {
		return fmt.Errorf("INVALID_TERMS: floating coupon floor must be at or below the cap")
	}
	return nil
}

// FixingDate resolves the reset date from the unadjusted coupon start.
func (terms FloatingCouponTerms) FixingDate(period CouponPeriod) (Date, error) {
	if terms.FixingLagBusinessDays < 0 || terms.FixingLagBusinessDays > 31 {
		return Date{}, fmt.Errorf("INVALID_TERMS: fixing lag must be between 0 and 31 business days")
	}
	anchor, err := terms.FixingCalendar.Adjust(period.Start, Preceding)
	if err != nil {
		return Date{}, err
	}
	return terms.FixingCalendar.countBusinessDays(anchor, terms.FixingLagBusinessDays, -1)
}

func (terms FloatingCouponTerms) resolveCouponRate(period CouponPeriod, index IndexDefinition, snapshot *MarketSnapshot) (resolvedCouponRate, error) {
	date, err := terms.FixingDate(period)
	if err != nil {
		return resolvedCouponRate{}, err
	}
	var indexRate *apd.Decimal
	source := FixingRate
	if date.Compare(snapshot.ValuationDate()) <= 0 {
		fixing, found := snapshot.Fixing(index.IndexID, date)
		if !found {
			return resolvedCouponRate{}, fmt.Errorf("MISSING_FIXING: index %q on %s", index.IndexID, date)
		}
		indexRate = fixing.Rate
	} else {
		source = ProjectionRate
		indexRate, err = projectIndexRate(period.DateInterval, index, snapshot)
		if err != nil {
			return resolvedCouponRate{}, err
		}
	}
	rate, err := terms.applyRate(indexRate)
	if err != nil {
		return resolvedCouponRate{}, err
	}
	return resolvedCouponRate{annualRate: rate, source: source, fixingDate: &date}, nil
}

func projectIndexRate(period DateInterval, index IndexDefinition, snapshot *MarketSnapshot) (*apd.Decimal, error) {
	curve, err := snapshot.requireCurve(index.ProjectionCurveID)
	if err != nil {
		return nil, err
	}
	startFactor, err := curve.discountFactor(period.Start)
	if err != nil {
		return nil, err
	}
	endFactor, err := curve.discountFactor(period.End)
	if err != nil {
		return nil, err
	}
	fraction, err := YearFraction(index.DayCount, period.Start, period.End)
	if err != nil {
		return nil, err
	}

	var rate apd.Decimal
	_, err = workingContext.Quo(&rate, startFactor, endFactor)
	if err := checkDecimalResult("divide projection discount factors", &rate, err); err != nil {
		return nil, err
	}
	_, err = workingContext.Sub(&rate, &rate, apd.New(1, 0))
	if err := checkDecimalResult("calculate forward return", &rate, err); err != nil {
		return nil, err
	}
	_, err = workingContext.Quo(&rate, &rate, fraction)
	if err := checkDecimalResult("annualize forward index rate", &rate, err); err != nil {
		return nil, err
	}
	return &rate, nil
}

func (terms FloatingCouponTerms) applyRate(indexRate *apd.Decimal) (*apd.Decimal, error) {
	var rate apd.Decimal
	rate.Set(indexRate)
	if terms.Gearing != nil {
		_, err := workingContext.Mul(&rate, &rate, terms.Gearing)
		if err := checkDecimalResult("apply floating coupon gearing", &rate, err); err != nil {
			return nil, err
		}
	}
	if terms.Spread != nil {
		_, err := workingContext.Add(&rate, &rate, terms.Spread)
		if err := checkDecimalResult("apply floating coupon spread", &rate, err); err != nil {
			return nil, err
		}
	}
	if terms.Floor != nil && rate.Cmp(terms.Floor) < 0 {
		rate.Set(terms.Floor)
	}
	if terms.Cap != nil && rate.Cmp(terms.Cap) > 0 {
		rate.Set(terms.Cap)
	}
	if rate.Cmp(apd.New(-3, 0)) < 0 || rate.Cmp(apd.New(3, 0)) > 0 {
		return nil, fmt.Errorf("NUMERIC_RANGE: effective floating coupon rate must be between -3 and 3")
	}
	return &rate, nil
}
