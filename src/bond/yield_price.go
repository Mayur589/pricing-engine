package bond

import (
	"fmt"

	"github.com/cockroachdb/apd/v3"
)

// YieldConvention defines how an annual yield discounts a payment.
type YieldConvention string

const PeriodicAct365F YieldConvention = "PERIODIC_ACT_365F"

// YieldPriceOptions specifies an annual yield as a decimal fraction and its
// compounding frequency, which is independent of the coupon frequency.
type YieldPriceOptions struct {
	AnnualYield      *apd.Decimal
	Convention       YieldConvention
	CompoundsPerYear int
	IncludeRisk      bool
}

// YieldPrice includes the settlement price and the yield inputs used to obtain it.
type YieldPrice struct {
	PriceBreakdown
	AnnualYield      *apd.Decimal
	Convention       YieldConvention
	CompoundsPerYear int
	YieldDV01        *DV01 // Set when risk is requested.
}

// PriceYield prices the buyer's resolved cash flows using a supplied yield.
func (result CashFlowResult) PriceYield(options YieldPriceOptions) (YieldPrice, error) {
	if err := validateYieldConvention(options.Convention, options.CompoundsPerYear); err != nil {
		return YieldPrice{}, err
	}
	yield := options.AnnualYield
	if yield == nil || yield.Form != apd.Finite {
		return YieldPrice{}, fmt.Errorf("INVALID_REQUEST: annual yield must be finite")
	}
	minimum, maximum := annualYieldBounds()
	if yield.Cmp(minimum) < 0 || yield.Cmp(maximum) > 0 {
		return YieldPrice{}, fmt.Errorf("YIELD_OUT_OF_RANGE: annual yield must be between -0.95 and 3.00")
	}
	settlement := result.SettlementDate
	if result.accrualStart != nil && settlement.Compare(*result.accrualStart) < 0 {
		return YieldPrice{}, fmt.Errorf("INVALID_SETTLEMENT: settlement %s must be on or after accrual start", settlement)
	}

	compounding := apd.New(int64(options.CompoundsPerYear), 0)
	priceAt := func(annualYield *apd.Decimal) (CashFlowPrice, error) {
		return result.yieldDirtyPrice(annualYield, compounding)
	}
	dirty, err := priceAt(yield)
	if err != nil {
		return YieldPrice{}, err
	}
	price, err := result.priceBreakdown(dirty)
	if err != nil {
		return YieldPrice{}, err
	}
	priced := YieldPrice{
		PriceBreakdown:   price,
		AnnualYield:      new(apd.Decimal).Set(yield),
		Convention:       options.Convention,
		CompoundsPerYear: options.CompoundsPerYear,
	}
	if options.IncludeRisk {
		dv01, err := bumpedDV01(yield, priceAt)
		if err != nil {
			return YieldPrice{}, err
		}
		priced.YieldDV01 = &dv01
	}
	return priced, nil
}

func (result CashFlowResult) yieldDirtyPrice(annualYield, compounding *apd.Decimal) (CashFlowPrice, error) {
	logBase, err := yieldLogBase(annualYield, compounding)
	if err != nil {
		return CashFlowPrice{}, err
	}
	return pricePayments(result.Events, result.OutstandingPrincipal, func(date Date) (*apd.Decimal, error) {
		days := result.SettlementDate.DaysUntil(date)
		if days <= 0 {
			return nil, fmt.Errorf("INVALID_SETTLEMENT: payment %s must be after settlement %s", date, result.SettlementDate)
		}
		return yieldDiscountFactor(days, compounding, logBase)
	})
}

func validateYieldConvention(convention YieldConvention, compoundsPerYear int) error {
	if convention != PeriodicAct365F {
		return fmt.Errorf("INVALID_REQUEST: unsupported yield convention %q", convention)
	}
	switch compoundsPerYear {
	case 1, 2, 4, 12:
		return nil
	default:
		return fmt.Errorf("INVALID_REQUEST: yield compounding frequency must be 1, 2, 4, or 12")
	}
}

func annualYieldBounds() (minimum, maximum *apd.Decimal) {
	return apd.New(-95, -2), apd.New(3, 0)
}

func yieldLogBase(annualYield, compounding *apd.Decimal) (*apd.Decimal, error) {
	var base apd.Decimal
	_, err := workingContext.Quo(&base, annualYield, compounding)
	if err := checkDecimalResult("calculate yield per compounding period", &base, err); err != nil {
		return nil, err
	}
	_, err = workingContext.Add(&base, apd.New(1, 0), &base)
	if err := checkDecimalResult("calculate yield compounding base", &base, err); err != nil {
		return nil, err
	}
	return decimalLn(&base)
}

func yieldDiscountFactor(days int, compounding, logBase *apd.Decimal) (*apd.Decimal, error) {
	if logBase.Sign() == 0 {
		return apd.New(1, 0), nil
	}
	years, err := dayCountFraction(days, 365)
	if err != nil {
		return nil, err
	}
	var exponent apd.Decimal
	_, err = workingContext.Mul(&exponent, compounding, years)
	if err := checkDecimalResult("calculate number of compounding periods", &exponent, err); err != nil {
		return nil, err
	}
	_, err = workingContext.Mul(&exponent, &exponent, logBase)
	if err := checkDecimalResult("calculate yield discount exponent", &exponent, err); err != nil {
		return nil, err
	}
	return decimalExp(exponent.Neg(&exponent))
}
