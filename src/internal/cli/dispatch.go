package cli

import (
	"github.com/Mayur589/pricing-engine/src/bond"
	"github.com/Mayur589/pricing-engine/src/internal/boundedcache"
)

const (
	preparedFlowLimit  = 1024
	preparedFlowEvents = 64
)

type settlementFlowKey struct {
	bondID     string
	settlement bond.Date
}

type dispatcher struct {
	terms   TermSet
	market  *bond.MarketSnapshot
	digests map[string]datasetDigest
	flows   *boundedcache.Cache[settlementFlowKey, bond.CashFlowResult]
}

// dispatch serves one raw request against loaded, read-only startup data.
func (engine dispatcher) dispatch(data []byte) (responseEnvelope, error) {
	request, err := DecodeRequest(data)
	if err != nil {
		return errorEnvelope(request, err)
	}
	result, used, err := engine.execute(request)
	if err != nil {
		return errorEnvelope(request, err)
	}
	return successEnvelope(request, used, result), nil
}

func (engine dispatcher) execute(request Request) (any, map[string]datasetDigest, error) {
	used := make(map[string]datasetDigest)
	switch request.Operation {
	case DemandArcOperation:
		result, err := bond.DemandArc(request.DemandBasis, request.Observations[0], request.Observations[1])
		if err != nil {
			return nil, nil, err
		}
		return demandArcWire{demandBasisResult(result.DemandBasis), quote(result.ArcElasticity)}, used, nil
	case DemandModelOperation:
		result, err := bond.DemandModel(request.DemandBasis, request.DemandModel)
		if err != nil {
			return nil, nil, err
		}
		output := demandModelWire{demandBasisWire: demandBasisResult(result.DemandBasis), Scenarios: make([]demandScenarioWire, 0, len(result.Scenarios))}
		for _, scenario := range result.Scenarios {
			output.Scenarios = append(output.Scenarios, demandScenarioWire{
				quote(scenario.Price), amount(scenario.Quantity), quote(scenario.PointElasticity), quote(scenario.QuantitySlope),
			})
		}
		return output, used, nil
	}

	terms, found := engine.terms.Bonds[request.BondID]
	if !found {
		return nil, nil, inputError("UNKNOWN_BOND", "/bondId", "unknown bond %q", request.BondID)
	}
	used["terms"], used["calendars"] = engine.digests["terms"], engine.digests["calendars"]
	if request.Operation == ScheduleOperation {
		result, err := scheduleResult(terms)
		return result, used, err
	}

	valuation, err := engine.valuationDate(request)
	if err != nil {
		return nil, nil, err
	}
	if engine.market != nil {
		used["market"] = engine.digests["market"]
	}
	settlement, err := bond.ResolveSettlement(request.Settlement, terms.SettlementCalendar, terms.SettlementLagBusinessDays)
	if err != nil {
		return nil, nil, err
	}
	if settlement.Compare(valuation) < 0 || settlement.Compare(terms.AccrualStart) < 0 {
		return nil, nil, inputError("INVALID_SETTLEMENT", "", "settlement %s must be on or after valuation and accrual start", settlement)
	}
	flows, err := engine.settledCashFlows(terms, settlement)
	if err != nil {
		return nil, nil, err
	}
	switch request.Operation {
	case CashFlowsOperation:
		return cashFlowsResult(terms.Currency, flows), used, nil
	case PriceCurveOperation:
		options := request.Curve
		options.Currency = terms.Currency
		price, err := flows.PriceCurve(engine.market, options)
		if err != nil {
			return nil, nil, err
		}
		return curvePriceResult(terms.Currency, price), used, nil
	case PriceYieldOperation:
		price, err := flows.PriceYield(request.Yield)
		if err != nil {
			return nil, nil, err
		}
		return yieldPriceResult(terms.Currency, price), used, nil
	case SolveYieldOperation:
		price, err := flows.SolveYield(request.Solve)
		if err != nil {
			return nil, nil, err
		}
		return solvedYieldWire{yieldPriceResult(terms.Currency, price.YieldPrice), price.Iterations, residual(price.PriceResidualPer100)}, used, nil
	default:
		return nil, nil, inputError("INVALID_REQUEST", "/operation", "unsupported operation %q", request.Operation)
	}
}

func (engine dispatcher) valuationDate(request Request) (bond.Date, error) {
	if engine.market != nil {
		date := engine.market.ValuationDate()
		if request.ValuationDate != nil && *request.ValuationDate != date {
			return bond.Date{}, inputError("INVALID_REQUEST", "/valuationDate", "valuation date must match the market snapshot date %s", date)
		}
		return date, nil
	}
	if request.Operation == PriceCurveOperation || request.ValuationDate == nil {
		return bond.Date{}, inputError("MISSING_MARKET", "", "supply a market snapshot, or an explicit valuation date for a request without market data")
	}
	return *request.ValuationDate, nil
}

func (engine dispatcher) settledCashFlows(terms BondTerms, settlement bond.Date) (bond.CashFlowResult, error) {
	if engine.flows == nil {
		return terms.cashFlows(settlement, engine.market)
	}
	// This cache belongs to one loaded term, calendar and market combination.
	// Curve, spread and yield options do not change the settlement cash flows.
	key := settlementFlowKey{bondID: terms.ID, settlement: settlement}
	if flows, found := engine.flows.Get(key); found {
		return flows, nil
	}
	flows, err := terms.cashFlows(settlement, engine.market)
	if err != nil {
		return bond.CashFlowResult{}, err
	}
	if cap(flows.Events) <= preparedFlowEvents {
		flows = engine.flows.Store(key, flows)
	}
	return flows, nil
}

func (terms BondTerms) cashFlows(settlement bond.Date, market *bond.MarketSnapshot) (bond.CashFlowResult, error) {
	switch terms.CouponType {
	case Zero:
		return bond.ZeroCouponCashFlows(terms.AccrualStart, terms.ZeroPaymentDate, settlement, terms.FaceAmount, terms.RedemptionFactor)
	case Floating:
		return bond.FloatingCashFlows(terms.Periods, terms.DayCount, settlement, terms.FaceAmount, *terms.FloatingTerms, terms.Repayments, terms.RedemptionFactor, market)
	default:
		return bond.AmortizingCashFlows(terms.Periods, terms.DayCount, settlement, terms.FaceAmount, terms.Rates, terms.Repayments, terms.RedemptionFactor)
	}
}
