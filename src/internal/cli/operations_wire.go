package cli

import "github.com/Mayur589/pricing-engine/src/bond"

type scheduleWire struct {
	BondID      string           `json:"bondId"`
	Currency    string           `json:"currency"`
	Periods     []periodWire     `json:"periods"`
	Redemptions []redemptionWire `json:"redemptions"`
}

type periodWire struct {
	PeriodIndex      int                   `json:"periodIndex"`
	Start            string                `json:"start"`
	End              string                `json:"end"`
	ReferencePeriods []referencePeriodWire `json:"referencePeriods"`
	PaymentDate      string                `json:"paymentDate"`
	DetachmentDate   string                `json:"detachmentDate"`
	FixingDate       string                `json:"fixingDate,omitzero"`
	YearFraction     fixedDecimal          `json:"yearFraction"`
	OpeningPrincipal fixedDecimal          `json:"openingPrincipal"`
}

type referencePeriodWire struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

type redemptionWire struct {
	PeriodEnd        string       `json:"periodEnd"`
	PaymentDate      string       `json:"paymentDate"`
	PrincipalRetired fixedDecimal `json:"principalRetired"`
	Amount           fixedDecimal `json:"amount"`
}

func scheduleResult(terms BondTerms) (scheduleWire, error) {
	output := scheduleWire{
		BondID: terms.ID, Currency: terms.Currency,
		Periods: make([]periodWire, 0, len(terms.Periods)), Redemptions: make([]redemptionWire, 0, len(terms.Repayments)+1),
	}
	if terms.CouponType == Zero {
		event, err := bond.ZeroCouponRedemption(terms.ZeroPaymentDate, terms.FaceAmount, terms.RedemptionFactor)
		if err != nil {
			return scheduleWire{}, err
		}
		output.Redemptions = append(output.Redemptions, redemptionResult(terms.MaturityDate, event))
		return output, nil
	}
	schedule, err := bond.BuildSchedule(terms.Periods, terms.DayCount, terms.FaceAmount, terms.Repayments, terms.RedemptionFactor)
	if err != nil {
		return scheduleWire{}, err
	}
	for _, coupon := range schedule.Coupons {
		period := periodWire{
			PeriodIndex: coupon.Index + 1, Start: coupon.Start.String(), End: coupon.End.String(),
			ReferencePeriods: make([]referencePeriodWire, 0, len(coupon.ReferencePeriods)),
			PaymentDate:      coupon.PaymentDate().String(), DetachmentDate: coupon.DetachmentDate().String(),
			YearFraction: quote(coupon.YearFraction), OpeningPrincipal: amount(coupon.OpeningPrincipal),
		}
		for _, reference := range coupon.ReferencePeriods {
			period.ReferencePeriods = append(period.ReferencePeriods, referencePeriodWire{reference.Start.String(), reference.End.String()})
		}
		if terms.FloatingTerms != nil {
			date, err := terms.FloatingTerms.FixingDate(coupon.CouponPeriod)
			if err != nil {
				return scheduleWire{}, err
			}
			period.FixingDate = date.String()
		}
		output.Periods = append(output.Periods, period)
	}
	for _, event := range schedule.Redemptions {
		output.Redemptions = append(output.Redemptions, redemptionResult(terms.Periods[event.PeriodIndex].End, event))
	}
	return output, nil
}

func redemptionResult(periodEnd bond.Date, event bond.CashFlow) redemptionWire {
	return redemptionWire{periodEnd.String(), event.PaymentDate.String(), amount(event.PrincipalRetired), amount(event.Amount)}
}

type cashFlowsWire struct {
	SettlementDate       string       `json:"settlementDate"`
	Currency             string       `json:"currency"`
	OutstandingPrincipal fixedDecimal `json:"outstandingPrincipal"`
	AccruedAmount        fixedDecimal `json:"accruedAmount"`
	Events               []eventWire  `json:"events"`
}

type eventWire struct {
	PeriodIndex int               `json:"periodIndex"`
	PaymentDate string            `json:"paymentDate"`
	Type        bond.CashFlowType `json:"type"`
	Amount      fixedDecimal      `json:"amount"`
	Entitled    bool              `json:"entitled"`
	Coupon      *couponEventWire  `json:",embed"`
}

type couponEventWire struct {
	YearFraction        fixedDecimal          `json:"yearFraction"`
	AnnualRate          fixedDecimal          `json:"annualRate"`
	RateSource          bond.CouponRateSource `json:"rateSource"`
	AccruedContribution fixedDecimal          `json:"accruedContribution"`
	FixingDate          string                `json:"fixingDate,omitzero"`
}

func cashFlowsResult(currency string, result bond.CashFlowResult) cashFlowsWire {
	output := cashFlowsWire{
		SettlementDate: result.SettlementDate.String(), Currency: currency,
		OutstandingPrincipal: amount(result.OutstandingPrincipal), AccruedAmount: amount(result.AccruedAmount),
		Events: make([]eventWire, 0, len(result.Events)),
	}
	for _, event := range result.Events {
		payment := eventWire{
			PeriodIndex: event.PeriodIndex + 1, PaymentDate: event.PaymentDate.String(),
			Type: event.Type, Amount: amount(event.Amount), Entitled: event.Entitled(),
		}
		if event.Type == bond.CouponPayment {
			payment.Coupon = &couponEventWire{YearFraction: quote(event.YearFraction), AnnualRate: quote(event.AnnualRate),
				RateSource: event.RateSource, AccruedContribution: amount(event.AccruedContribution)}
			if event.FixingDate != nil {
				payment.Coupon.FixingDate = event.FixingDate.String()
			}
		}
		output.Events = append(output.Events, payment)
	}
	return output
}

type demandBasisWire struct {
	PriceType    bond.PriceType    `json:"priceType"`
	Currency     string            `json:"currency"`
	QuantityUnit bond.QuantityUnit `json:"quantityUnit"`
}

func demandBasisResult(basis bond.DemandBasis) demandBasisWire {
	return demandBasisWire{basis.PriceType, basis.Currency, basis.QuantityUnit}
}

type demandArcWire struct {
	demandBasisWire
	ArcElasticity fixedDecimal `json:"arcElasticity"`
}

type demandModelWire struct {
	demandBasisWire
	Scenarios []demandScenarioWire `json:"scenarios"`
}

type demandScenarioWire struct {
	Price           fixedDecimal `json:"price"`
	Quantity        fixedDecimal `json:"quantity"`
	PointElasticity fixedDecimal `json:"pointElasticity"`
	QuantitySlope   fixedDecimal `json:"quantitySlope"`
}
