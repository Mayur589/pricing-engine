package cli

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cockroachdb/apd/v3"
)

const fixtureDirectory = "../../../fixtures/v1/"

func TestCLIExamples(t *testing.T) {
	termFlags := []string{"--calendars", fixtureDirectory + "calendars.json", "--terms", fixtureDirectory + "terms.json"}
	for _, tc := range []struct {
		file        string
		operation   Operation
		field, want string
		datasets    int
	}{
		{"curve-price.json", PriceCurveOperation, "dirtyPer100", "99.250000000000", 3},
		{"schedule.json", ScheduleOperation, "bondId", "FIXED-2Y", 2},
		{"cashflows.json", CashFlowsOperation, "outstandingPrincipal", "1000.00000000", 2},
		{"yield-price.json", PriceYieldOperation, "dirtyPer100", "100.000000000000", 2},
		{"solve-yield.json", SolveYieldOperation, "annualYield", "0.054056736545", 2},
		{"demand-model.json", DemandModelOperation, "quantityUnit", "BONDS", 0},
		{"demand-arc.json", DemandArcOperation, "arcElasticity", "-2.333333333333", 0},
	} {
		t.Run(string(tc.operation), func(t *testing.T) {
			args := []string{"run", "--request", fixtureDirectory + tc.file}
			if tc.datasets > 0 {
				args = append(args, termFlags...)
			}
			if tc.datasets == 3 {
				args = append(args, "--market", fixtureDirectory+"market.json")
			}
			output := runSuccessfulCLI(t, args)
			if output.Operation != tc.operation || output.Result[tc.field] != tc.want || len(output.Metadata.Datasets) != tc.datasets {
				t.Errorf("output = %+v, want %s with %s = %s and %d dataset digests", output, tc.operation, tc.field, tc.want, tc.datasets)
			}
			if tc.operation == PriceCurveOperation {
				if output.Result["dirtyAmount"] != "992.50000000" || output.Result["Risk"] != nil || len(output.Result) != 9 {
					t.Errorf("unexpected price fields: %+v", output.Result)
				}
				want := digest("fixture-market", fixture(t, "market.json"))
				if output.Metadata.Datasets["market"] != want {
					t.Errorf("market metadata = %+v, want %+v", output.Metadata.Datasets["market"], want)
				}
			}
			if tc.operation == CashFlowsOperation {
				events := output.Result["events"].([]any)
				coupon, principal := events[0].(map[string]any), events[2].(map[string]any)
				if coupon["periodIndex"] != float64(1) || coupon["rateSource"] != "CONTRACT" || principal["periodIndex"] != float64(2) || len(principal) != 5 {
					t.Errorf("unexpected events: %+v", events)
				}
			}
		})
	}
}

func TestCLIStructuredFailuresAndValidate(t *testing.T) {
	calendars := fixtureDirectory + "calendars.json"
	terms := fixtureDirectory + "terms.json"
	market := fixtureDirectory + "market.json"
	var stdout, stderr bytes.Buffer
	if code := Main([]string{"validate", "--calendars", calendars, "--terms", terms, "--market", market}, &stdout, &stderr); code != 0 || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("validate returned %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
	malformed := writeCLIFile(t, "invalid.json", []byte(`{"schemaVersion":1,"requestId":"bad-price","operation":"PRICE_CURVE","bondId":"FIXED-2Y","settlementDate":"2025-01-02","discountCurveId":"USD-ISSUER","spread":0.01}`))
	code := Main([]string{"run", "--calendars", calendars, "--terms", terms, "--market", market, "--request", malformed}, &stdout, &stderr)
	if code != 1 || stderr.Len() != 0 {
		t.Fatalf("invalid request returned %d, stderr %q", code, stderr.String())
	}
	var output responseEnvelope
	if err := json.Unmarshal(stdout.Bytes(), &output); err != nil || output.Status != "ERROR" || output.RequestID == nil || *output.RequestID != "bad-price" || output.Operation != PriceCurveOperation || output.Error == nil || output.Error.Code != "INVALID_REQUEST" || output.Error.Path != "/spread" {
		t.Errorf("invalid request envelope = %s (%v)", stdout.String(), err)
	}

	stdout.Reset()
	invalidMarket := writeCLIFile(t, "invalid-market.json", []byte(`{"schemaVersion":2}`))
	code = Main([]string{"run", "--market", invalidMarket, "--request", malformed}, &stdout, &stderr)
	output = responseEnvelope{}
	if err := json.Unmarshal(stderr.Bytes(), &output); code != 2 || stdout.Len() != 0 || err != nil || output.RequestID != nil || output.Error == nil || output.Error.Code != "INVALID_MARKET" {
		t.Errorf("invalid startup data returned %d, stdout %q, stderr %q (%v)", code, stdout.String(), stderr.String(), err)
	}
}

func TestCLIOptionalRiskFields(t *testing.T) {
	request := strings.Replace(string(fixture(t, "curve-price.json")), `"discountCurveId": "USD-ISSUER"`, `"discountCurveId": "USD-ISSUER", "includeRisk": true`, 1)
	file := writeCLIFile(t, "curve-risk.json", []byte(request))
	output := runSuccessfulCLI(t, []string{"run", "--calendars", fixtureDirectory + "calendars.json", "--terms", fixtureDirectory + "terms.json", "--market", fixtureDirectory + "market.json", "--request", file})
	if output.Result["curveDv01Amount"] != "0.19375000" || output.Result["curveDuration"] != "1.952141070709" {
		t.Errorf("unexpected curve risk fields: %+v", output.Result)
	}
}

func TestCLIZeroCouponScheduleAndPrice(t *testing.T) {
	terms := writeCLIFile(t, "zero-terms.json", []byte(`{
		"schemaVersion":1,"termSetId":"zero-terms","bonds":[{
			"bondId":"ZERO-1Y","currency":"USD","accrualStart":"2025-01-02","maturityDate":"2026-01-02",
			"faceAmount":"1000","redemptionFactor":"1.02","paymentConvention":"UNADJUSTED",
			"paymentCalendarId":"WEEKDAYS","settlementCalendarId":"WEEKDAYS","settlementLagBusinessDays":0,
			"coupon":{"type":"ZERO"}
		}]
	}`))
	data := []string{"run", "--calendars", fixtureDirectory + "calendars.json", "--terms", terms}
	schedule := writeCLIFile(t, "zero-schedule.json", []byte(`{"schemaVersion":1,"requestId":"zero","operation":"SCHEDULE","bondId":"ZERO-1Y"}`))
	output := runSuccessfulCLI(t, append(append([]string{}, data...), "--request", schedule))
	redemptions := output.Result["redemptions"].([]any)
	if len(output.Result["periods"].([]any)) != 0 || len(redemptions) != 1 || redemptions[0].(map[string]any)["amount"] != "1020.00000000" {
		t.Errorf("unexpected zero-coupon schedule: %+v", output.Result)
	}
	request := strings.Replace(string(fixture(t, "curve-price.json")), "FIXED-2Y", "ZERO-1Y", 1)
	file := writeCLIFile(t, "zero-curve.json", []byte(request))
	output = runSuccessfulCLI(t, append(data, "--market", fixtureDirectory+"market.json", "--request", file))
	if output.Result["dirtyAmount"] != "969.00000000" || output.Result["dirtyPer100"] != "96.900000000000" || output.Result["accruedAmount"] != "0.00000000" {
		t.Errorf("unexpected zero-coupon price: %+v", output.Result)
	}
}

func TestFixedDecimalFormatting(t *testing.T) {
	for _, tc := range []struct {
		input, want string
		scale       int32
	}{
		{"-0.000000001", `"0.00000000"`, 8},
		{"1.000000005", `"1.00000000"`, 8},
		{"1.000000015", `"1.00000002"`, 8},
		{"999999999999999999.999999995", `"1000000000000000000.00000000"`, 8},
		{"0", `"0.000000000000000000000000"`, 24},
	} {
		value, _, err := apd.NewFromString(tc.input)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(fixedDecimal{value, tc.scale})
		if err != nil || string(encoded) != tc.want {
			t.Errorf("format %s to %d places = (%s, %v), want %s", tc.input, tc.scale, encoded, err, tc.want)
		}
	}
}

type readCLIResponse struct {
	Status    string           `json:"status"`
	Operation Operation        `json:"operation"`
	Metadata  responseMetadata `json:"metadata"`
	Result    map[string]any   `json:"result"`
}

func runSuccessfulCLI(t *testing.T, args []string) readCLIResponse {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := Main(args, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("run returned %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
	if bytes.Count(stdout.Bytes(), []byte{'\n'}) != 1 || !bytes.HasSuffix(stdout.Bytes(), []byte{'\n'}) {
		t.Fatalf("expected one newline-terminated response, got %q", stdout.String())
	}
	var output readCLIResponse
	if err := json.Unmarshal(stdout.Bytes(), &output); err != nil || output.Status != "OK" || output.Metadata.NumericProfile != numericProfile {
		t.Fatalf("unexpected response: %s (%v)", stdout.String(), err)
	}
	return output
}

func writeCLIFile(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
