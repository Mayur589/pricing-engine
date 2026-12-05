package bond

import (
	"fmt"

	"github.com/cockroachdb/apd/v3"
)

// QuantityUnit identifies what a demand quantity counts.
type QuantityUnit string

const (
	Bonds      QuantityUnit = "BONDS"
	FaceAmount QuantityUnit = "FACE_AMOUNT"
)

// DemandBasis specifies the shared units for prices per 100 and quantities.
type DemandBasis struct {
	PriceType    PriceType
	Currency     string
	QuantityUnit QuantityUnit
}

// DemandObservation pairs a price per 100 with its observed quantity.
type DemandObservation struct {
	Price    *apd.Decimal
	Quantity *apd.Decimal
}

// DemandArcResult reports signed midpoint elasticity in the supplied basis.
type DemandArcResult struct {
	DemandBasis
	ArcElasticity *apd.Decimal
}

// DemandModelOptions gives the reference observation and the scenario prices.
// Elasticity is an assumed constant in the range [-20, 0].
type DemandModelOptions struct {
	BasePrice      *apd.Decimal
	BaseQuantity   *apd.Decimal
	Elasticity     *apd.Decimal
	ScenarioPrices []*apd.Decimal
}

// DemandScenario reports the modeled quantity and its sensitivity to price.
type DemandScenario struct {
	Price           *apd.Decimal
	Quantity        *apd.Decimal
	PointElasticity *apd.Decimal
	QuantitySlope   *apd.Decimal
}

// DemandModelResult retains the shared basis and the supplied scenario order.
type DemandModelResult struct {
	DemandBasis
	Scenarios []DemandScenario
}

// DemandModel evaluates constant-elasticity demand at each supplied price.
func DemandModel(basis DemandBasis, options DemandModelOptions) (DemandModelResult, error) {
	if err := basis.validate(); err != nil {
		return DemandModelResult{}, err
	}
	if value := options.BasePrice; value == nil || value.Form != apd.Finite || value.Sign() <= 0 {
		return DemandModelResult{}, fmt.Errorf("INVALID_DEMAND_INPUT: base price must be finite and positive")
	}
	if value := options.BaseQuantity; value == nil || value.Form != apd.Finite || value.Sign() <= 0 {
		return DemandModelResult{}, fmt.Errorf("INVALID_DEMAND_INPUT: base quantity must be finite and positive")
	}
	elasticity := options.Elasticity
	if elasticity == nil || elasticity.Form != apd.Finite || elasticity.Cmp(apd.New(-20, 0)) < 0 || elasticity.Sign() > 0 {
		return DemandModelResult{}, fmt.Errorf("INVALID_DEMAND_INPUT: elasticity must be between -20 and 0")
	}
	if len(options.ScenarioPrices) == 0 || len(options.ScenarioPrices) > 1000 {
		return DemandModelResult{}, fmt.Errorf("INVALID_DEMAND_INPUT: expected 1 to 1000 scenario prices")
	}
	for i, price := range options.ScenarioPrices {
		if price == nil || price.Form != apd.Finite || price.Sign() <= 0 {
			return DemandModelResult{}, fmt.Errorf("INVALID_DEMAND_INPUT: scenario %d price must be finite and positive", i+1)
		}
	}

	scenarios := make([]DemandScenario, 0, len(options.ScenarioPrices))
	for _, price := range options.ScenarioPrices {
		quantity, err := demandQuantity(options, price)
		if err != nil {
			return DemandModelResult{}, err
		}
		var slope apd.Decimal
		if elasticity.Sign() != 0 {
			_, err := workingContext.Mul(&slope, elasticity, quantity)
			if err := checkDecimalResult("calculate elasticity times modeled quantity", &slope, err); err != nil {
				return DemandModelResult{}, err
			}
			_, err = workingContext.Quo(&slope, &slope, price)
			if err := checkDecimalResult("calculate demand quantity slope", &slope, err); err != nil {
				return DemandModelResult{}, err
			}
		}
		scenarios = append(scenarios, DemandScenario{
			Price:           new(apd.Decimal).Set(price),
			Quantity:        quantity,
			PointElasticity: new(apd.Decimal).Set(elasticity),
			QuantitySlope:   &slope,
		})
	}
	return DemandModelResult{DemandBasis: basis, Scenarios: scenarios}, nil
}

func demandQuantity(options DemandModelOptions, price *apd.Decimal) (*apd.Decimal, error) {
	if price.Cmp(options.BasePrice) == 0 || options.Elasticity.Sign() == 0 {
		return new(apd.Decimal).Set(options.BaseQuantity), nil
	}
	var ratio apd.Decimal
	_, err := workingContext.Quo(&ratio, price, options.BasePrice)
	if err := checkDecimalResult("calculate scenario to base price ratio", &ratio, err); err != nil {
		return nil, err
	}
	logRatio, err := decimalLn(&ratio)
	if err != nil {
		return nil, err
	}
	var exponent apd.Decimal
	_, err = workingContext.Mul(&exponent, options.Elasticity, logRatio)
	if err := checkDecimalResult("scale demand log price ratio by elasticity", &exponent, err); err != nil {
		return nil, err
	}
	multiplier, err := decimalExp(&exponent)
	if err != nil {
		return nil, err
	}
	var quantity apd.Decimal
	_, err = workingContext.Mul(&quantity, options.BaseQuantity, multiplier)
	if err := checkDecimalResult("calculate modeled demand quantity", &quantity, err); err != nil {
		return nil, err
	}
	return &quantity, nil
}

// DemandArc divides the midpoint-relative quantity change by the corresponding
// price change. Both observations use the same basis.
func DemandArc(basis DemandBasis, first, second DemandObservation) (DemandArcResult, error) {
	if err := basis.validate(); err != nil {
		return DemandArcResult{}, err
	}
	for i, observation := range []DemandObservation{first, second} {
		if price := observation.Price; price == nil || price.Form != apd.Finite || price.Sign() <= 0 {
			return DemandArcResult{}, fmt.Errorf("INVALID_DEMAND_INPUT: observation %d price must be finite and positive", i+1)
		}
		if quantity := observation.Quantity; quantity == nil || quantity.Form != apd.Finite || quantity.Sign() < 0 {
			return DemandArcResult{}, fmt.Errorf("INVALID_DEMAND_INPUT: observation %d quantity must be finite and nonnegative", i+1)
		}
	}
	if first.Price.Cmp(second.Price) == 0 {
		return DemandArcResult{}, fmt.Errorf("INVALID_DEMAND_INPUT: observation prices must be distinct")
	}
	if first.Quantity.Sign() == 0 && second.Quantity.Sign() == 0 {
		return DemandArcResult{}, fmt.Errorf("INVALID_DEMAND_INPUT: at least one observation must have positive quantity")
	}
	if first.Quantity.Cmp(second.Quantity) == 0 {
		return DemandArcResult{DemandBasis: basis, ArcElasticity: apd.New(0, 0)}, nil
	}

	// The factor of two in each midpoint-relative change cancels in the ratio.
	quantityChange, err := changeOverSum(first.Quantity, second.Quantity)
	if err != nil {
		return DemandArcResult{}, err
	}
	priceChange, err := changeOverSum(first.Price, second.Price)
	if err != nil {
		return DemandArcResult{}, err
	}
	var elasticity apd.Decimal
	_, err = workingContext.Quo(&elasticity, quantityChange, priceChange)
	if err := checkDecimalResult("calculate arc elasticity", &elasticity, err); err != nil {
		return DemandArcResult{}, err
	}
	return DemandArcResult{DemandBasis: basis, ArcElasticity: &elasticity}, nil
}

func (basis DemandBasis) validate() error {
	if basis.PriceType != CleanPrice && basis.PriceType != DirtyPrice {
		return fmt.Errorf("INVALID_DEMAND_INPUT: price type must be CLEAN or DIRTY")
	}
	if !marketCurrency.MatchString(basis.Currency) {
		return fmt.Errorf("INVALID_DEMAND_INPUT: currency must be three uppercase ASCII letters")
	}
	if basis.QuantityUnit != Bonds && basis.QuantityUnit != FaceAmount {
		return fmt.Errorf("INVALID_DEMAND_INPUT: quantity unit must be BONDS or FACE_AMOUNT")
	}
	return nil
}

func changeOverSum(first, second *apd.Decimal) (*apd.Decimal, error) {
	var sum, change apd.Decimal
	_, err := workingContext.Add(&sum, first, second)
	if err := checkDecimalResult("sum demand observations", &sum, err); err != nil {
		return nil, err
	}
	_, err = workingContext.Sub(&change, second, first)
	if err := checkDecimalResult("calculate change between demand observations", &change, err); err != nil {
		return nil, err
	}
	_, err = workingContext.Quo(&change, &change, &sum)
	if err := checkDecimalResult("scale demand observation change", &change, err); err != nil {
		return nil, err
	}
	return &change, nil
}
