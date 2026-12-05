package cli

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/Mayur589/pricing-engine/src/bond"
	"github.com/cockroachdb/apd/v3"
)

func TestDecodeFixedBondFixture(t *testing.T) {
	calendars, err := DecodeCalendars(fixture(t, "calendars.json"))
	if err != nil {
		t.Fatal(err)
	}
	terms, err := DecodeTerms(fixture(t, "terms.json"), calendars)
	if err != nil {
		t.Fatal(err)
	}
	market, err := DecodeMarket(fixture(t, "market.json"))
	if err != nil {
		t.Fatal(err)
	}
	request, err := DecodeRequest(fixture(t, "curve-price.json"))
	if err != nil {
		t.Fatal(err)
	}
	term, found := terms.Bonds[request.BondID]
	if request.Operation != PriceCurveOperation || !found || len(term.Periods) != 2 || term.CouponType != Fixed || term.Periods[1].PaymentDate() != term.MaturityDate {
		t.Fatalf("unexpected request or terms: %+v, %+v", request, term)
	}
	settlement, err := bond.ResolveSettlement(request.Settlement, term.SettlementCalendar, term.SettlementLagBusinessDays)
	if err != nil {
		t.Fatal(err)
	}
	flows, err := bond.AmortizingCashFlows(term.Periods, term.DayCount, settlement, term.FaceAmount, term.Rates, term.Repayments, term.RedemptionFactor)
	if err != nil {
		t.Fatal(err)
	}
	request.Curve.Currency = term.Currency
	price, err := flows.PriceCurve(market, request.Curve)
	if err != nil {
		t.Fatal(err)
	}
	if price.DirtyPer100.Cmp(apd.New(9925, -2)) != 0 || price.DirtyAmount.Cmp(apd.New(99250, -2)) != 0 {
		t.Errorf("decoded fixture price = %+v, want 99.25 per 100 and 992.50", price)
	}
}

func TestDecodeRequestVariants(t *testing.T) {
	for _, tc := range []struct {
		operation Operation
		payload   string
	}{
		{ScheduleOperation, `"bondId":"FIXED-2Y"`},
		{CashFlowsOperation, `"bondId":"FIXED-2Y","tradeDate":"2025-01-02","valuationDate":"2025-01-02"`},
		{PriceCurveOperation, `"bondId":"FIXED-2Y","settlementDate":"2025-01-02","discountCurveId":"USD-ISSUER","spread":"-0.005","includeRisk":true`},
		{PriceYieldOperation, `"bondId":"FIXED-2Y","settlementDate":"2025-01-02","annualYield":"0.05","yieldConvention":"PERIODIC_ACT_365F","compoundsPerYear":1`},
		{SolveYieldOperation, `"bondId":"FIXED-2Y","settlementDate":"2025-01-02","targetPrice":"99.25","targetPriceType":"DIRTY","yieldConvention":"PERIODIC_ACT_365F","compoundsPerYear":1`},
		{DemandModelOperation, `"currency":"USD","priceType":"CLEAN","quantityUnit":"BONDS","basePrice":"100","baseQuantity":"1000","elasticity":"-2","scenarioPrices":["110","100"]`},
		{DemandArcOperation, `"currency":"USD","priceType":"CLEAN","quantityUnit":"BONDS","observations":[{"price":"100","quantity":"1000"},{"price":"110","quantity":"800"}]`},
	} {
		t.Run(string(tc.operation), func(t *testing.T) {
			request, err := DecodeRequest([]byte(`{"schemaVersion":1,"requestId":"test","operation":"` + string(tc.operation) + `",` + tc.payload + `}`))
			if err != nil || request.Operation != tc.operation || request.ID != "test" {
				t.Fatalf("request = (%+v, %v), want %s", request, err, tc.operation)
			}
			switch tc.operation {
			case CashFlowsOperation:
				if request.Settlement.TradeDate == nil || request.ValuationDate == nil {
					t.Errorf("missing parsed dates: %+v", request)
				}
			case PriceCurveOperation:
				if !request.Curve.IncludeRisk || request.Curve.Spread.Cmp(apd.New(-5, -3)) != 0 {
					t.Errorf("unexpected curve options: %+v", request.Curve)
				}
			case PriceYieldOperation:
				if request.Yield.AnnualYield.Cmp(apd.New(5, -2)) != 0 || request.Yield.CompoundsPerYear != 1 {
					t.Errorf("unexpected yield options: %+v", request.Yield)
				}
			case SolveYieldOperation:
				if request.Solve.TargetPrice.Cmp(apd.New(9925, -2)) != 0 || request.Solve.TargetPriceType != bond.DirtyPrice {
					t.Errorf("unexpected solve options: %+v", request.Solve)
				}
			case DemandModelOperation:
				if len(request.DemandModel.ScenarioPrices) != 2 || request.DemandModel.ScenarioPrices[0].Cmp(apd.New(110, 0)) != 0 {
					t.Errorf("unexpected scenario options: %+v", request.DemandModel)
				}
			case DemandArcOperation:
				if request.Observations[1].Quantity.Cmp(apd.New(800, 0)) != 0 {
					t.Errorf("unexpected observations: %+v", request.Observations)
				}
			}
		})
	}
}

func TestDecodeRequestRejectsMalformedInput(t *testing.T) {
	const prefix = `{"schemaVersion":1,"requestId":"test","operation":"PRICE_CURVE","bondId":"FIXED-2Y",`
	const valid = `"settlementDate":"2025-01-02","discountCurveId":"USD-ISSUER"`
	for _, tc := range []struct{ name, body, code, path string }{
		{"duplicate member", valid + `,"discountCurveId":"USD-B"`, "INVALID_JSON", "/discountCurveId"},
		{"unknown member", valid + `,"ignored":true`, "INVALID_REQUEST", "/ignored"},
		{"wrong case", valid + `,"IncludeRisk":true`, "INVALID_REQUEST", "/IncludeRisk"},
		{"wrong operation member", valid + `,"annualYield":"0.05"`, "INVALID_REQUEST", "/annualYield"},
		{"optional null", valid + `,"spread":null`, "INVALID_REQUEST", "/spread"},
		{"JSON number for spread", valid + `,"spread":0.01`, "INVALID_REQUEST", "/spread"},
		{"exponent string", valid + `,"spread":"1e-2"`, "INVALID_REQUEST", "/spread"},
		{"boolean string", valid + `,"includeRisk":"true"`, "INVALID_REQUEST", "/includeRisk"},
		{"both dates", valid + `,"tradeDate":"2025-01-02"`, "INVALID_SETTLEMENT", "/settlementDate"},
		{"impossible date", `"settlementDate":"2025-02-29","discountCurveId":"USD-ISSUER"`, "INVALID_REQUEST", "/settlementDate"},
		{"missing curve", `"settlementDate":"2025-01-02"`, "INVALID_REQUEST", "/discountCurveId"},
		{"invalid UTF-8", valid + ",\"bad\":\"\xff\"", "INVALID_JSON", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeRequest([]byte(prefix + tc.body + `}`))
			assertInputError(t, err, tc.code, tc.path)
		})
	}
	_, err := DecodeRequest([]byte(`{"schemaVersion":2,"requestId":"test","operation":"SCHEDULE","bondId":"FIXED-2Y"}`))
	assertInputError(t, err, "INVALID_REQUEST", "/schemaVersion")
	_, err = DecodeRequest([]byte(`{"schemaVersion":1,"requestId":"test","operation":"PRICE_YIELD","bondId":"FIXED-2Y","tradeDate":"2025-01-02","annualYield":"0.05","yieldConvention":"PERIODIC_ACT_365F","compoundsPerYear":1.0}`))
	assertInputError(t, err, "INVALID_REQUEST", "/compoundsPerYear")
}

func TestDecodeCouponVariants(t *testing.T) {
	calendars, err := DecodeCalendars(fixture(t, "calendars.json"))
	if err != nil {
		t.Fatal(err)
	}
	common := `{"schemaVersion":1,"termSetId":"terms","bonds":[{"bondId":"B1","currency":"USD","accrualStart":"2025-01-02",` +
		`"maturityDate":"2027-01-02","faceAmount":"1000","paymentConvention":"UNADJUSTED","paymentCalendarId":"WEEKDAYS",` +
		`"settlementCalendarId":"WEEKDAYS","settlementLagBusinessDays":0,`
	schedule := `"frequencyMonths":12,"roll":{"type":"DAY_OF_MONTH","day":2},"stub":{"type":"NONE"},"dayCount":"ACT_365F",`
	for _, tc := range []struct {
		kind    CouponType
		payload string
	}{
		{Zero, `"coupon":{"type":"ZERO"}`},
		{StepUp, schedule + `"coupon":{"type":"STEP_UP","rates":[{"effectiveDate":"2025-01-02","rate":"0.05"},{"effectiveDate":"2026-01-02","rate":"0.06"}]},"repayments":[{"periodEnd":"2026-01-02","amount":"400"}]`},
		{Floating, schedule + `"coupon":{"type":"FLOATING","indexId":"USD-INDEX","fixingCalendarId":"WEEKDAYS","fixingLagBusinessDays":0,"cap":"0.08"}`},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			set, err := DecodeTerms([]byte(common+tc.payload+`}]}`), calendars)
			if err != nil {
				t.Fatal(err)
			}
			term := set.Bonds["B1"]
			if term.CouponType != tc.kind {
				t.Fatalf("coupon type = %s, want %s", term.CouponType, tc.kind)
			}
			switch tc.kind {
			case Zero:
				if len(term.Periods) != 0 || term.ZeroPaymentDate != term.MaturityDate {
					t.Errorf("unexpected zero-coupon schedule: %+v", term)
				}
			case StepUp:
				if len(term.Rates) != 2 || len(term.Repayments) != 1 || term.Repayments[0].Amount.Cmp(apd.New(400, 0)) != 0 {
					t.Errorf("unexpected step-up terms: %+v", term)
				}
			case Floating:
				if term.FloatingTerms == nil || term.FloatingTerms.Cap.Cmp(apd.New(8, -2)) != 0 || term.FloatingTerms.FixingCalendar == nil {
					t.Errorf("unexpected floating terms: %+v", term)
				}
			}
		})
	}
}

func TestDecodeDatasetsRejectInvalidFields(t *testing.T) {
	calendars, err := DecodeCalendars(fixture(t, "calendars.json"))
	if err != nil {
		t.Fatal(err)
	}
	terms := string(fixture(t, "terms.json"))
	_, err = DecodeTerms([]byte(strings.Replace(terms, `"paymentCalendarId": "WEEKDAYS"`, `"paymentCalendarId": "missing"`, 1)), calendars)
	assertInputError(t, err, "INVALID_TERMS", "/bonds/0/paymentCalendarId")
	_, err = DecodeTerms([]byte(strings.Replace(terms, `"rate": "0.05"`, `"rate": 0.05`, 1)), calendars)
	assertInputError(t, err, "INVALID_TERMS", "/bonds/0/coupon/rate")
	_, err = DecodeTerms([]byte(strings.Replace(terms, `"rate": "0.05"`, `"rate": "0.05", "floor":"0.01"`, 1)), calendars)
	assertInputError(t, err, "INVALID_TERMS", "/bonds/0/coupon/floor")
	market := string(fixture(t, "market.json"))
	_, err = DecodeMarket([]byte(strings.Replace(market, `12:00:00Z`, `12:00:00+00:00`, 1)))
	assertInputError(t, err, "INVALID_MARKET", "/asOf")
	_, err = DecodeMarket([]byte(strings.Replace(market, `"fixings": []`, `"fixings": null`, 1)))
	assertInputError(t, err, "INVALID_MARKET", "/fixings")
	_, err = DecodeMarket([]byte(strings.Replace(market, `"indices": [],`, ``, 1)))
	assertInputError(t, err, "INVALID_MARKET", "/indices")
}

func fixture(t testing.TB, filename string) []byte {
	t.Helper()
	data, err := os.ReadFile("../../../fixtures/v1/" + filename)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func assertInputError(t *testing.T, err error, code, path string) {
	t.Helper()
	var input *InputError
	if !errors.As(err, &input) || input.Code != code || (path != "" && input.Path != path) {
		t.Errorf("error = %v, want %s at %s", err, code, path)
	}
}
