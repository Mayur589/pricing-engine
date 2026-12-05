package bond

import (
	"fmt"

	"github.com/cockroachdb/apd/v3"
)

// PriceType identifies the quotation basis of a bond price.
type PriceType string

const (
	CleanPrice PriceType = "CLEAN"
	DirtyPrice PriceType = "DIRTY"
)

// SolveYieldOptions supplies a target quote per 100 of outstanding principal.
type SolveYieldOptions struct {
	TargetPrice      *apd.Decimal
	TargetPriceType  PriceType
	Convention       YieldConvention
	CompoundsPerYear int
}

// SolvedYield reports the repriced bond, number of bisection evaluations, and
// absolute dirty-price residual per 100 at working precision.
type SolvedYield struct {
	YieldPrice
	Iterations          int
	PriceResidualPer100 *apd.Decimal
}

// SolveYield finds the annual yield that reproduces the target price.
func (result CashFlowResult) SolveYield(options SolveYieldOptions) (SolvedYield, error) {
	if err := validateYieldConvention(options.Convention, options.CompoundsPerYear); err != nil {
		return SolvedYield{}, err
	}
	if options.TargetPriceType != CleanPrice && options.TargetPriceType != DirtyPrice {
		return SolvedYield{}, fmt.Errorf("INVALID_REQUEST: target price type must be CLEAN or DIRTY")
	}
	if options.TargetPrice == nil || options.TargetPrice.Form != apd.Finite {
		return SolvedYield{}, fmt.Errorf("INVALID_REQUEST: target price must be finite")
	}
	if err := validateYieldCashFlows(result.Events); err != nil {
		return SolvedYield{}, err
	}
	target, err := result.dirtyYieldTarget(options)
	if err != nil {
		return SolvedYield{}, err
	}
	priceAt := func(yield *apd.Decimal) (YieldPrice, error) {
		return result.PriceYield(YieldPriceOptions{
			AnnualYield: yield, Convention: options.Convention, CompoundsPerYear: options.CompoundsPerYear,
		})
	}
	lower, upper := annualYieldBounds()
	lowYieldPrice, err := priceAt(lower)
	if err != nil {
		return SolvedYield{}, err
	}
	highYieldPrice, err := priceAt(upper)
	if err != nil {
		return SolvedYield{}, err
	}
	if target.Cmp(lowYieldPrice.DirtyPer100) == 0 {
		return SolvedYield{YieldPrice: lowYieldPrice, PriceResidualPer100: apd.New(0, 0)}, nil
	}
	if target.Cmp(highYieldPrice.DirtyPer100) == 0 {
		return SolvedYield{YieldPrice: highYieldPrice, PriceResidualPer100: apd.New(0, 0)}, nil
	}
	if target.Cmp(lowYieldPrice.DirtyPer100) > 0 || target.Cmp(highYieldPrice.DirtyPer100) < 0 {
		return SolvedYield{}, fmt.Errorf("YIELD_OUT_OF_RANGE: target dirty quote %s is outside the supported yield bracket", target)
	}

	minimumPriceTolerance := apd.New(1, -14)
	var priceTolerance apd.Decimal
	_, err = workingContext.Mul(&priceTolerance, target, minimumPriceTolerance)
	if err := checkDecimalResult("calculate yield solver price tolerance", &priceTolerance, err); err != nil {
		return SolvedYield{}, err
	}
	if priceTolerance.Cmp(minimumPriceTolerance) < 0 {
		priceTolerance.Set(minimumPriceTolerance)
	}
	yieldTolerance := apd.New(1, -15)
	two := apd.New(2, 0)
	const iterationLimit = 128
	for iteration := 1; iteration <= iterationLimit; iteration++ {
		var midpoint apd.Decimal
		_, err := workingContext.Add(&midpoint, lower, upper)
		if err := checkDecimalResult("add yield bracket endpoints", &midpoint, err); err != nil {
			return SolvedYield{}, err
		}
		_, err = workingContext.Quo(&midpoint, &midpoint, two)
		if err := checkDecimalResult("calculate yield bracket midpoint", &midpoint, err); err != nil {
			return SolvedYield{}, err
		}
		price, err := priceAt(&midpoint)
		if err != nil {
			return SolvedYield{}, err
		}
		var residual apd.Decimal
		_, err = workingContext.Sub(&residual, price.DirtyPer100, target)
		if err := checkDecimalResult("calculate yield solver price residual", &residual, err); err != nil {
			return SolvedYield{}, err
		}
		if residual.Sign() == 0 {
			return SolvedYield{price, iteration, residual.Abs(&residual)}, nil
		}
		// A price above target needs a higher yield, so move the lower bound.
		if residual.Sign() > 0 {
			lower = &midpoint
		} else {
			upper = &midpoint
		}
		var width apd.Decimal
		_, err = workingContext.Sub(&width, upper, lower)
		if err := checkDecimalResult("calculate yield bracket width", &width, err); err != nil {
			return SolvedYield{}, err
		}
		residual.Abs(&residual)
		if width.Cmp(yieldTolerance) <= 0 && residual.Cmp(&priceTolerance) <= 0 {
			return SolvedYield{price, iteration, &residual}, nil
		}
	}
	return SolvedYield{}, fmt.Errorf("SOLVER_DID_NOT_CONVERGE: yield bisection exceeded %d evaluations", iterationLimit)
}

func (result CashFlowResult) dirtyYieldTarget(options SolveYieldOptions) (*apd.Decimal, error) {
	target := new(apd.Decimal).Set(options.TargetPrice)
	if options.TargetPriceType == CleanPrice {
		accrued, err := result.accruedPer100()
		if err != nil {
			return nil, err
		}
		_, err = workingContext.Add(target, target, accrued)
		if err := checkDecimalResult("convert clean yield target to dirty price", target, err); err != nil {
			return nil, err
		}
	}
	if target.Sign() <= 0 {
		return nil, fmt.Errorf("INVALID_REQUEST: target dirty price must be positive")
	}
	return target, nil
}

func validateYieldCashFlows(events []CashFlow) error {
	byDate := make(map[Date]*apd.Decimal)
	dates := make([]Date, 0)
	for _, event := range events {
		if !event.Entitled() {
			continue
		}
		if event.Amount == nil || event.Amount.Form != apd.Finite {
			return fmt.Errorf("INVALID_YIELD_CASH_FLOWS: payment on %s must be finite", event.PaymentDate)
		}
		group := byDate[event.PaymentDate]
		if group == nil {
			byDate[event.PaymentDate] = new(apd.Decimal).Set(event.Amount)
			dates = append(dates, event.PaymentDate)
			continue
		}
		_, err := apd.BaseContext.Add(group, group, event.Amount)
		if err := checkDecimalResult("combine same-day yield cash flows", group, err); err != nil {
			return err
		}
	}
	if len(dates) == 0 {
		return fmt.Errorf("NO_REMAINING_CASH_FLOWS: expected at least one payment")
	}
	positive := false
	for _, date := range dates {
		switch byDate[date].Sign() {
		case -1:
			return fmt.Errorf("INVALID_YIELD_CASH_FLOWS: net payment on %s is negative", date)
		case 1:
			positive = true
		}
	}
	if !positive {
		return fmt.Errorf("INVALID_YIELD_CASH_FLOWS: at least one date must have a positive net payment")
	}
	return nil
}
