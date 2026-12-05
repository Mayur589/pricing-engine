package bond

import "github.com/cockroachdb/apd/v3"

// DV01 reports the price change for one basis point in currency and per 100.
type DV01 struct {
	Amount *apd.Decimal
	Per100 *apd.Decimal
}

// CurveRisk measures sensitivity to the continuous spread. Duration is nil
// for a nonpositive dirty price, with DurationReason set to NON_POSITIVE_PRICE.
type CurveRisk struct {
	DV01
	Duration       *apd.Decimal
	DurationReason string
}

func bumpedDV01(center *apd.Decimal, priceAt func(*apd.Decimal) (CashFlowPrice, error)) (DV01, error) {
	if center == nil {
		center = apd.New(0, 0)
	}
	basisPoint := apd.New(1, -4)
	var downRate, upRate apd.Decimal
	_, err := workingContext.Sub(&downRate, center, basisPoint)
	if err := checkDecimalResult("calculate downward rate bump", &downRate, err); err != nil {
		return DV01{}, err
	}
	_, err = workingContext.Add(&upRate, center, basisPoint)
	if err := checkDecimalResult("calculate upward rate bump", &upRate, err); err != nil {
		return DV01{}, err
	}
	down, err := priceAt(&downRate)
	if err != nil {
		return DV01{}, err
	}
	up, err := priceAt(&upRate)
	if err != nil {
		return DV01{}, err
	}
	amount, err := halfPriceDifference(down.DiscountedAmount, up.DiscountedAmount)
	if err != nil {
		return DV01{}, err
	}
	per100, err := halfPriceDifference(down.Per100, up.Per100)
	if err != nil {
		return DV01{}, err
	}
	return DV01{Amount: amount, Per100: per100}, nil
}

func halfPriceDifference(down, up *apd.Decimal) (*apd.Decimal, error) {
	var change apd.Decimal
	_, err := workingContext.Sub(&change, down, up)
	if err := checkDecimalResult("subtract bumped prices", &change, err); err != nil {
		return nil, err
	}
	_, err = workingContext.Quo(&change, &change, apd.New(2, 0))
	if err := checkDecimalResult("calculate one-basis-point price change", &change, err); err != nil {
		return nil, err
	}
	return &change, nil
}

func curveRiskAtPrice(dirtyPer100 *apd.Decimal, dv01 DV01) (*CurveRisk, error) {
	risk := &CurveRisk{DV01: dv01}
	if dirtyPer100.Sign() <= 0 {
		risk.DurationReason = "NON_POSITIVE_PRICE"
		return risk, nil
	}
	var duration apd.Decimal
	_, err := workingContext.Mul(&duration, dirtyPer100, apd.New(1, -4))
	if err := checkDecimalResult("scale dirty price for curve duration", &duration, err); err != nil {
		return nil, err
	}
	_, err = workingContext.Quo(&duration, dv01.Per100, &duration)
	if err := checkDecimalResult("calculate curve duration", &duration, err); err != nil {
		return nil, err
	}
	risk.Duration = &duration
	return risk, nil
}
