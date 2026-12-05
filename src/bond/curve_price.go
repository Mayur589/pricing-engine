package bond

import (
	"fmt"

	"github.com/cockroachdb/apd/v3"
)

// CurvePriceOptions selects the bond currency, issuer curve, and optional
// settlement curve and continuous spread. An empty settlement curve uses the
// issuer curve, and a nil spread means zero.
type CurvePriceOptions struct {
	Currency          string
	DiscountCurveID   string
	SettlementCurveID string
	Spread            *apd.Decimal
	IncludeRisk       bool
}

// PriceCurve prices resolved buyer cash flows using one market snapshot.
func (result CashFlowResult) PriceCurve(snapshot *MarketSnapshot, options CurvePriceOptions) (PriceBreakdown, error) {
	if options.DiscountCurveID == "" || !marketCurrency.MatchString(options.Currency) {
		return PriceBreakdown{}, fmt.Errorf("INVALID_REQUEST: discount curve ID and bond currency are required")
	}
	spread := options.Spread
	if spread != nil && (spread.Form != apd.Finite || spread.Cmp(apd.New(-5, -1)) < 0 || spread.Cmp(apd.New(5, -1)) > 0) {
		return PriceBreakdown{}, fmt.Errorf("INVALID_REQUEST: continuous spread must be between -0.50 and 0.50")
	}
	issuer, err := snapshot.requireCurve(options.DiscountCurveID)
	if err != nil {
		return PriceBreakdown{}, err
	}
	settlement := result.SettlementDate
	if settlement.Compare(snapshot.ValuationDate()) < 0 || (result.accrualStart != nil && settlement.Compare(*result.accrualStart) < 0) {
		return PriceBreakdown{}, fmt.Errorf("INVALID_SETTLEMENT: settlement %s must be on or after valuation and accrual start", settlement)
	}
	settlementCurve := issuer
	if options.SettlementCurveID != "" && options.SettlementCurveID != options.DiscountCurveID {
		settlementCurve, err = snapshot.requireCurve(options.SettlementCurveID)
		if err != nil {
			return PriceBreakdown{}, err
		}
	}
	for _, curve := range []*marketCurve{issuer, settlementCurve} {
		if curve.Currency != options.Currency {
			return PriceBreakdown{}, fmt.Errorf("CURRENCY_MISMATCH: curve %q uses %s, bond uses %s", curve.CurveID, curve.Currency, options.Currency)
		}
	}
	priceAt := func(spread *apd.Decimal) (CashFlowPrice, error) {
		return result.curveDirtyPrice(issuer, settlementCurve, spread)
	}
	dirty, err := priceAt(spread)
	if err != nil {
		return PriceBreakdown{}, err
	}
	price, err := result.priceBreakdown(dirty)
	if err != nil {
		return PriceBreakdown{}, err
	}
	if options.IncludeRisk {
		dv01, err := bumpedDV01(spread, priceAt)
		if err != nil {
			return PriceBreakdown{}, err
		}
		price.CurveRisk, err = curveRiskAtPrice(price.DirtyPer100, dv01)
		if err != nil {
			return PriceBreakdown{}, err
		}
	}
	return price, nil
}

func (result CashFlowResult) curveDirtyPrice(issuer, settlementCurve *marketCurve, spread *apd.Decimal) (CashFlowPrice, error) {
	settlement := result.SettlementDate
	var settlementFactor *apd.Decimal
	return pricePayments(result.Events, result.OutstandingPrincipal, func(paymentDate Date) (*apd.Decimal, error) {
		days := settlement.DaysUntil(paymentDate)
		if days <= 0 {
			return nil, fmt.Errorf("INVALID_SETTLEMENT: payment %s must be after settlement %s", paymentDate, settlement)
		}
		if settlementFactor == nil {
			// Resolve coverage only when there is an entitled payment to value.
			factor, err := settlementCurve.discountFactor(settlement)
			if err != nil {
				return nil, err
			}
			settlementFactor = factor
		}
		issuerFactor, err := issuer.discountFactor(paymentDate)
		if err != nil {
			return nil, err
		}
		return curveSettlementFactor(issuerFactor, settlementFactor, days, spread)
	})
}

func curveSettlementFactor(issuerFactor, settlementFactor *apd.Decimal, days int, spread *apd.Decimal) (*apd.Decimal, error) {
	var factor apd.Decimal
	_, err := workingContext.Quo(&factor, issuerFactor, settlementFactor)
	if err := checkDecimalResult("normalize discount factor to settlement", &factor, err); err != nil {
		return nil, err
	}
	if spread == nil || spread.Sign() == 0 {
		return &factor, nil
	}

	years, err := dayCountFraction(days, 365)
	if err != nil {
		return nil, err
	}
	var exponent apd.Decimal
	_, err = workingContext.Mul(&exponent, spread, years)
	if err := checkDecimalResult("scale continuous spread by settlement time", &exponent, err); err != nil {
		return nil, err
	}
	multiplier, err := decimalExp(exponent.Neg(&exponent))
	if err != nil {
		return nil, err
	}
	_, err = workingContext.Mul(&factor, &factor, multiplier)
	if err := checkDecimalResult("apply continuous spread to discount factor", &factor, err); err != nil {
		return nil, err
	}
	return &factor, nil
}
