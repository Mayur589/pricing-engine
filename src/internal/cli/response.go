package cli

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"strings"

	"github.com/Mayur589/pricing-engine/src/bond"
	"github.com/cockroachdb/apd/v3"
)

const engineVersion = "0.1.0"
const numericProfile = "DECIMAL42_HALF_EVEN"

type datasetDigest struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
}

type responseMetadata struct {
	EngineVersion  string                   `json:"engineVersion"`
	NumericProfile string                   `json:"numericProfile"`
	Datasets       map[string]datasetDigest `json:"datasets"`
}

type errorDetails struct {
	Code    string `json:"code"`
	Path    string `json:"path,omitzero"`
	Message string `json:"message"`
}

type responseEnvelope struct {
	Version    int               `json:"schemaVersion"`
	RequestID  *string           `json:"requestId"`
	Status     string            `json:"status"`
	Operation  Operation         `json:"operation,omitzero"`
	LineNumber int               `json:"lineNumber,omitzero"`
	Metadata   *responseMetadata `json:"metadata,omitzero"`
	Result     any               `json:"result,omitzero"`
	Error      *errorDetails     `json:"error,omitzero"`
}

func successEnvelope(request Request, used map[string]datasetDigest, result any) responseEnvelope {
	return responseEnvelope{
		Version: schemaVersion, RequestID: &request.ID, Status: "OK", Operation: request.Operation, Result: result,
		Metadata: &responseMetadata{EngineVersion: engineVersion, NumericProfile: numericProfile, Datasets: used},
	}
}

func errorEnvelope(request Request, err error) (responseEnvelope, error) {
	var id *string
	if request.idPresent || request.ID != "" {
		id = &request.ID
	}
	response := responseEnvelope{Version: schemaVersion, RequestID: id, Status: "ERROR", Operation: request.Operation}
	var input *InputError
	if errors.As(err, &input) {
		response.Error = &errorDetails{Code: input.Code, Path: input.Path, Message: input.Message}
		return response, nil
	}

	// Core operations currently carry their stable codes as error prefixes.
	// Inspect each wrapping layer so contextual errors keep their core code.
	for current := err; current != nil; current = errors.Unwrap(current) {
		code, message, _ := strings.Cut(current.Error(), ": ")
		switch code {
		case "INVALID_JSON", "INVALID_REQUEST", "ROW_TOO_LARGE", "INVALID_TERMS", "INVALID_CALENDAR", "INVALID_MARKET",
			"INVALID_SCHEDULE", "CALENDAR_OUT_OF_RANGE", "UNKNOWN_BOND", "MISSING_MARKET", "MISSING_CURVE",
			"CURVE_OUT_OF_RANGE", "MISSING_FIXING", "CURRENCY_MISMATCH", "INVALID_SETTLEMENT", "NO_REMAINING_CASH_FLOWS",
			"INVALID_YIELD_CASH_FLOWS", "YIELD_OUT_OF_RANGE", "SOLVER_DID_NOT_CONVERGE", "INVALID_DEMAND_INPUT", "NUMERIC_RANGE":
			if current != err {
				message = err.Error()
			}
			response.Error = &errorDetails{Code: code, Message: message}
			return response, nil
		}
	}
	response.Error = &errorDetails{Code: "INTERNAL_ERROR", Message: "unexpected internal error"}
	return response, err
}

type fixedDecimal struct {
	value *apd.Decimal
	scale int32
}

func amount(value *apd.Decimal) fixedDecimal   { return fixedDecimal{value, 8} }
func quote(value *apd.Decimal) fixedDecimal    { return fixedDecimal{value, 12} }
func residual(value *apd.Decimal) fixedDecimal { return fixedDecimal{value, 24} }

func (field fixedDecimal) MarshalJSONTo(encoder *jsontext.Encoder) error {
	if field.value == nil || field.value.Form != apd.Finite {
		return inputError("NUMERIC_RANGE", "", "result contains a missing or non-finite decimal")
	}
	digits := max(1, field.value.NumDigits()+int64(field.value.Exponent))
	if field.value.Sign() == 0 {
		digits = 1
	}
	context := apd.BaseContext
	context.Precision = uint32(digits + int64(field.scale) + 1)
	context.Rounding = apd.RoundHalfEven
	var rounded apd.Decimal
	if _, err := context.Quantize(&rounded, field.value, -field.scale); err != nil {
		return inputError("NUMERIC_RANGE", "", "cannot format decimal result: %v", err)
	}
	if rounded.Sign() == 0 {
		rounded.Negative = false
	}
	return encoder.WriteToken(jsontext.String(rounded.Text('f')))
}

func encodeResponse(response responseEnvelope) ([]byte, error) {
	data, err := json.Marshal(response, json.Deterministic(true))
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

type priceWire struct {
	SettlementDate       string       `json:"settlementDate"`
	Currency             string       `json:"currency"`
	OutstandingPrincipal fixedDecimal `json:"outstandingPrincipal"`
	DirtyPer100          fixedDecimal `json:"dirtyPer100"`
	CleanPer100          fixedDecimal `json:"cleanPer100"`
	AccruedPer100        fixedDecimal `json:"accruedPer100"`
	DirtyAmount          fixedDecimal `json:"dirtyAmount"`
	CleanAmount          fixedDecimal `json:"cleanAmount"`
	AccruedAmount        fixedDecimal `json:"accruedAmount"`
}

func priceResult(currency string, price bond.PriceBreakdown) priceWire {
	return priceWire{
		SettlementDate: price.SettlementDate.String(), Currency: currency, OutstandingPrincipal: amount(price.OutstandingPrincipal),
		DirtyPer100: quote(price.DirtyPer100), CleanPer100: quote(price.CleanPer100), AccruedPer100: quote(price.AccruedPer100),
		DirtyAmount: amount(price.DirtyAmount), CleanAmount: amount(price.CleanAmount), AccruedAmount: amount(price.AccruedAmount),
	}
}

type curveRiskWire struct {
	DV01Per100     fixedDecimal  `json:"curveDv01Per100"`
	DV01Amount     fixedDecimal  `json:"curveDv01Amount"`
	Duration       *fixedDecimal `json:"curveDuration"`
	DurationReason string        `json:"curveDurationReason,omitzero"`
}

type curvePriceWire struct {
	priceWire
	Risk *curveRiskWire `json:",embed"`
}

func curvePriceResult(currency string, price bond.PriceBreakdown) curvePriceWire {
	result := curvePriceWire{priceWire: priceResult(currency, price)}
	if price.CurveRisk != nil {
		risk := price.CurveRisk
		result.Risk = &curveRiskWire{DV01Per100: quote(risk.Per100), DV01Amount: amount(risk.Amount), DurationReason: risk.DurationReason}
		if risk.Duration != nil {
			duration := quote(risk.Duration)
			result.Risk.Duration = &duration
		}
	}
	return result
}

type yieldRiskWire struct {
	DV01Per100 fixedDecimal `json:"yieldDv01Per100"`
	DV01Amount fixedDecimal `json:"yieldDv01Amount"`
}

type yieldPriceWire struct {
	priceWire
	AnnualYield      fixedDecimal         `json:"annualYield"`
	Convention       bond.YieldConvention `json:"yieldConvention"`
	CompoundsPerYear int                  `json:"compoundsPerYear"`
	Risk             *yieldRiskWire       `json:",embed"`
}

func yieldPriceResult(currency string, price bond.YieldPrice) yieldPriceWire {
	result := yieldPriceWire{
		priceWire:   priceResult(currency, price.PriceBreakdown),
		AnnualYield: quote(price.AnnualYield), Convention: price.Convention, CompoundsPerYear: price.CompoundsPerYear,
	}
	if price.YieldDV01 != nil {
		result.Risk = &yieldRiskWire{DV01Per100: quote(price.YieldDV01.Per100), DV01Amount: amount(price.YieldDV01.Amount)}
	}
	return result
}

type solvedYieldWire struct {
	yieldPriceWire
	Iterations          int          `json:"iterations"`
	PriceResidualPer100 fixedDecimal `json:"priceResidualPer100"`
}
