package cli

import (
	"encoding/json/v2"

	"github.com/Mayur589/pricing-engine/src/bond"
	"github.com/cockroachdb/apd/v3"
)

// Operation identifies a v1 request variant.
type Operation string

const (
	ScheduleOperation    Operation = "SCHEDULE"
	CashFlowsOperation   Operation = "CASHFLOWS"
	PriceCurveOperation  Operation = "PRICE_CURVE"
	PriceYieldOperation  Operation = "PRICE_YIELD"
	SolveYieldOperation  Operation = "SOLVE_YIELD"
	DemandModelOperation Operation = "DEMAND_MODEL"
	DemandArcOperation   Operation = "DEMAND_ARC"
)

// Request holds the typed inputs for the selected operation.
type Request struct {
	ID            string
	Operation     Operation
	BondID        string
	ValuationDate *bond.Date
	Settlement    bond.SettlementInput
	Curve         bond.CurvePriceOptions
	Yield         bond.YieldPriceOptions
	Solve         bond.SolveYieldOptions
	DemandBasis   bond.DemandBasis
	DemandModel   bond.DemandModelOptions
	Observations  [2]bond.DemandObservation
	idPresent     bool
}

type requestHeader struct {
	Version   int       `json:"schemaVersion"`
	ID        *string   `json:"requestId"`
	Operation Operation `json:"operation"`
}

type scheduleRequest struct {
	requestHeader
	BondID string `json:"bondId"`
}

type settlementRequest struct {
	scheduleRequest
	ValuationDate  *jsonDate `json:"valuationDate"`
	TradeDate      *jsonDate `json:"tradeDate"`
	SettlementDate *jsonDate `json:"settlementDate"`
}

type curveRequest struct {
	settlementRequest
	DiscountCurveID   string       `json:"discountCurveId"`
	SettlementCurveID *string      `json:"settlementCurveId"`
	Spread            *jsonDecimal `json:"spread"`
	IncludeRisk       bool         `json:"includeRisk"`
}

type yieldRequestFields struct {
	Convention       bond.YieldConvention `json:"yieldConvention"`
	CompoundsPerYear int                  `json:"compoundsPerYear"`
}

type yieldRequest struct {
	settlementRequest
	yieldRequestFields
	AnnualYield *jsonDecimal `json:"annualYield"`
	IncludeRisk bool         `json:"includeRisk"`
}

type solveRequest struct {
	settlementRequest
	yieldRequestFields
	TargetPrice     *jsonDecimal   `json:"targetPrice"`
	TargetPriceType bond.PriceType `json:"targetPriceType"`
}

type demandRequest struct {
	requestHeader
	PriceType    bond.PriceType    `json:"priceType"`
	Currency     string            `json:"currency"`
	QuantityUnit bond.QuantityUnit `json:"quantityUnit"`
}

type demandModelRequest struct {
	demandRequest
	BasePrice      *jsonDecimal  `json:"basePrice"`
	BaseQuantity   *jsonDecimal  `json:"baseQuantity"`
	Elasticity     *jsonDecimal  `json:"elasticity"`
	ScenarioPrices []jsonDecimal `json:"scenarioPrices"`
}

type observationWire struct {
	Price    *jsonDecimal `json:"price"`
	Quantity *jsonDecimal `json:"quantity"`
}

type demandArcRequest struct {
	demandRequest
	Observations []observationWire `json:"observations"`
}

// DecodeRequest validates one v1 request and selects its typed payload.
func DecodeRequest(data []byte) (Request, error) {
	const code = "INVALID_REQUEST"
	var header requestHeader
	if err := checkJSONObject(data, code); err != nil {
		// Preserve any correlation fields decoded before the failure.
		_ = json.Unmarshal(data, &header)
		return header.request(), err
	}
	if err := json.Unmarshal(data, &header); err != nil {
		return header.request(), decodeError(code, err)
	}
	request := header.request()
	if err := checkVersion(header.Version, code); err != nil {
		return request, err
	}
	if err := checkID(request.ID, code, "/requestId"); err != nil {
		return request, err
	}

	var wire interface{ populate(*Request) error }
	switch header.Operation {
	case ScheduleOperation:
		wire = new(scheduleRequest)
	case CashFlowsOperation:
		wire = new(settlementRequest)
	case PriceCurveOperation:
		wire = new(curveRequest)
	case PriceYieldOperation:
		wire = new(yieldRequest)
	case SolveYieldOperation:
		wire = new(solveRequest)
	case DemandModelOperation:
		wire = new(demandModelRequest)
	case DemandArcOperation:
		wire = new(demandArcRequest)
	default:
		return request, inputError(code, "/operation", "unsupported operation %q", header.Operation)
	}
	if err := decodeStrict(data, wire, code); err != nil {
		return request, err
	}
	err := wire.populate(&request)
	return request, err
}

func (header requestHeader) request() Request {
	request := Request{Operation: header.Operation}
	if header.ID != nil {
		request.ID, request.idPresent = *header.ID, true
	}
	return request
}

func (wire *scheduleRequest) populate(request *Request) error {
	request.BondID = wire.BondID
	return checkID(wire.BondID, "INVALID_REQUEST", "/bondId")
}

func (wire *settlementRequest) populate(request *Request) error {
	if err := wire.scheduleRequest.populate(request); err != nil {
		return err
	}
	if (wire.TradeDate == nil) == (wire.SettlementDate == nil) {
		return inputError("INVALID_SETTLEMENT", "/settlementDate", "supply exactly one of tradeDate and settlementDate")
	}
	request.ValuationDate = wire.ValuationDate.optional()
	request.Settlement = bond.SettlementInput{TradeDate: wire.TradeDate.optional(), SettlementDate: wire.SettlementDate.optional()}
	return nil
}

func (wire *curveRequest) populate(request *Request) error {
	if err := wire.settlementRequest.populate(request); err != nil {
		return err
	}
	if err := checkID(wire.DiscountCurveID, "INVALID_REQUEST", "/discountCurveId"); err != nil {
		return err
	}
	var settlementCurve string
	if wire.SettlementCurveID != nil {
		settlementCurve = *wire.SettlementCurveID
		if err := checkID(settlementCurve, "INVALID_REQUEST", "/settlementCurveId"); err != nil {
			return err
		}
	}
	spread := wire.Spread.optional()
	if spread != nil && (spread.Cmp(apd.New(-5, -1)) < 0 || spread.Cmp(apd.New(5, -1)) > 0) {
		return inputError("INVALID_REQUEST", "/spread", "expected a spread between -0.50 and 0.50")
	}
	request.Curve = bond.CurvePriceOptions{DiscountCurveID: wire.DiscountCurveID, SettlementCurveID: settlementCurve, Spread: spread, IncludeRisk: wire.IncludeRisk}
	return nil
}

func (wire yieldRequestFields) validate() error {
	if wire.Convention != bond.PeriodicAct365F {
		return inputError("INVALID_REQUEST", "/yieldConvention", "expected PERIODIC_ACT_365F")
	}
	switch wire.CompoundsPerYear {
	case 1, 2, 4, 12:
		return nil
	default:
		return inputError("INVALID_REQUEST", "/compoundsPerYear", "expected 1, 2, 4, or 12")
	}
}

func (wire *yieldRequest) populate(request *Request) error {
	if err := wire.settlementRequest.populate(request); err != nil {
		return err
	}
	if wire.AnnualYield == nil {
		return inputError("INVALID_REQUEST", "/annualYield", "annual yield is required")
	}
	if err := wire.yieldRequestFields.validate(); err != nil {
		return err
	}
	if wire.AnnualYield.Decimal.Cmp(apd.New(-95, -2)) < 0 || wire.AnnualYield.Decimal.Cmp(apd.New(3, 0)) > 0 {
		return inputError("YIELD_OUT_OF_RANGE", "/annualYield", "expected a yield between -0.95 and 3.00")
	}
	request.Yield = bond.YieldPriceOptions{AnnualYield: wire.AnnualYield.Decimal, Convention: wire.Convention, CompoundsPerYear: wire.CompoundsPerYear, IncludeRisk: wire.IncludeRisk}
	return nil
}

func (wire *solveRequest) populate(request *Request) error {
	if err := wire.settlementRequest.populate(request); err != nil {
		return err
	}
	if wire.TargetPrice == nil {
		return inputError("INVALID_REQUEST", "/targetPrice", "target price is required")
	}
	if wire.TargetPriceType != bond.CleanPrice && wire.TargetPriceType != bond.DirtyPrice {
		return inputError("INVALID_REQUEST", "/targetPriceType", "expected CLEAN or DIRTY")
	}
	if err := wire.yieldRequestFields.validate(); err != nil {
		return err
	}
	request.Solve = bond.SolveYieldOptions{TargetPrice: wire.TargetPrice.Decimal, TargetPriceType: wire.TargetPriceType, Convention: wire.Convention, CompoundsPerYear: wire.CompoundsPerYear}
	return nil
}

func (wire demandRequest) populateBasis(request *Request) error {
	const code = "INVALID_DEMAND_INPUT"
	if wire.PriceType != bond.CleanPrice && wire.PriceType != bond.DirtyPrice {
		return inputError(code, "/priceType", "expected CLEAN or DIRTY")
	}
	if !currencies.MatchString(wire.Currency) {
		return inputError(code, "/currency", "expected three uppercase ASCII letters")
	}
	if wire.QuantityUnit != bond.Bonds && wire.QuantityUnit != bond.FaceAmount {
		return inputError(code, "/quantityUnit", "expected BONDS or FACE_AMOUNT")
	}
	request.DemandBasis = bond.DemandBasis{PriceType: wire.PriceType, Currency: wire.Currency, QuantityUnit: wire.QuantityUnit}
	return nil
}

func (wire *demandModelRequest) populate(request *Request) error {
	const code = "INVALID_DEMAND_INPUT"
	if err := wire.populateBasis(request); err != nil {
		return err
	}
	if wire.BasePrice == nil || wire.BasePrice.Decimal.Sign() <= 0 {
		return inputError(code, "/basePrice", "base price must be positive")
	}
	if wire.BaseQuantity == nil || wire.BaseQuantity.Decimal.Sign() <= 0 {
		return inputError(code, "/baseQuantity", "base quantity must be positive")
	}
	if wire.Elasticity == nil || wire.Elasticity.Decimal.Sign() > 0 || wire.Elasticity.Decimal.Cmp(apd.New(-20, 0)) < 0 {
		return inputError(code, "/elasticity", "elasticity must be between -20 and 0")
	}
	if len(wire.ScenarioPrices) == 0 || len(wire.ScenarioPrices) > 1000 {
		return inputError(code, "/scenarioPrices", "expected 1 to 1000 scenario prices")
	}
	prices := make([]*apd.Decimal, len(wire.ScenarioPrices))
	for i, price := range wire.ScenarioPrices {
		if price.Decimal.Sign() <= 0 {
			return inputError(code, indexPath("/scenarioPrices", i), "scenario price must be positive")
		}
		prices[i] = price.Decimal
	}
	request.DemandModel = bond.DemandModelOptions{BasePrice: wire.BasePrice.Decimal, BaseQuantity: wire.BaseQuantity.Decimal, Elasticity: wire.Elasticity.Decimal, ScenarioPrices: prices}
	return nil
}

func (wire *demandArcRequest) populate(request *Request) error {
	const code = "INVALID_DEMAND_INPUT"
	if err := wire.populateBasis(request); err != nil {
		return err
	}
	if len(wire.Observations) != 2 {
		return inputError(code, "/observations", "expected two observations")
	}
	for i, observation := range wire.Observations {
		path := indexPath("/observations", i)
		if observation.Price == nil || observation.Price.Decimal.Sign() <= 0 {
			return inputError(code, path+"/price", "price must be positive")
		}
		if observation.Quantity == nil || observation.Quantity.Decimal.Sign() < 0 {
			return inputError(code, path+"/quantity", "quantity must be nonnegative")
		}
		request.Observations[i] = bond.DemandObservation{Price: observation.Price.Decimal, Quantity: observation.Quantity.Decimal}
	}
	return nil
}
