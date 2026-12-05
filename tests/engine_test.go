package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mayur589/pricing-engine/src/bond"
	"github.com/cockroachdb/apd/v3"
)

func TestDayCountConventionAndReversedDates(t *testing.T) {
	start, err := bond.ParseDate("2025-01-01")
	if err != nil {
		t.Fatal(err)
	}
	end, err := bond.ParseDate("2025-04-01")
	if err != nil {
		t.Fatal(err)
	}
	fraction, err := bond.YearFraction(bond.Act360, start, end)
	if err != nil || fraction.Cmp(apd.New(25, -2)) != 0 {
		t.Fatalf("ACT/360 over 90 days = %v, %v, want 0.25", fraction, err)
	}
	if _, err := bond.YearFraction(bond.Act360, end, start); err == nil {
		t.Error("accepted a reversed accrual interval")
	}
}

type curveResult struct {
	DirtyAmount string `json:"dirtyAmount"`
	DirtyPer100 string `json:"dirtyPer100"`
	CleanPer100 string `json:"cleanPer100"`
}

func TestGeneratedBondsPriceExactlyAcrossWorkerCounts(t *testing.T) {
	work := t.TempDir()
	engine := filepath.Join(work, "bond-engine")
	goCommand := exec.Command("go", "build", "-mod=vendor", "-trimpath", "-o", engine, "./src/cmd/bond-engine")
	goCommand.Dir = ".."
	if output, err := goCommand.CombinedOutput(); err != nil {
		t.Fatalf("build test executable: %v\n%s", err, output)
	}
	termsPath, batchPath, expected := generatedCurveBatch(t, work)
	var reference []byte
	for _, workers := range []string{"1", "4", "8"} {
		command := exec.Command(engine, "batch", "--terms", termsPath,
			"--calendars", "../fixtures/v1/calendars.json", "--market", "../fixtures/v1/market.json",
			"--input", batchPath, "--workers", workers)
		var diagnostics bytes.Buffer
		command.Stderr = &diagnostics
		output, err := command.Output()
		if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 || diagnostics.Len() != 0 {
			t.Fatalf("workers=%s, expected a row error and no stderr, got %v and %q", workers, err, &diagnostics)
		}
		if reference != nil && !bytes.Equal(output, reference) {
			t.Fatalf("stdout changed with %s workers", workers)
		}
		reference = output
	}
	rows := bytes.Split(bytes.TrimSuffix(reference, []byte("\n")), []byte("\n"))
	if len(rows) != len(expected) {
		t.Fatalf("got %d rows, want %d", len(rows), len(expected))
	}
	for i, raw := range rows {
		var response struct {
			LineNumber int         `json:"lineNumber"`
			Status     string      `json:"status"`
			Result     curveResult `json:"result"`
			Error      struct{ Code string }
		}
		if err := json.Unmarshal(raw, &response); err != nil || response.LineNumber != i+1 {
			t.Fatalf("row %d is invalid or out of order: %s (%v)", i+1, raw, err)
		}
		want := expected[i]
		if want == (curveResult{}) {
			if response.Status != "ERROR" || response.Error.Code != "INVALID_JSON" {
				t.Errorf("row %d did not isolate the malformed request: %s", i+1, raw)
			}
		} else if response.Status != "OK" || response.Result != want {
			t.Errorf("row %d got %+v, want %+v", i+1, response, want)
		}
	}
}

func generatedCurveBatch(t *testing.T, work string) (string, string, []curveResult) {
	t.Helper()
	const rowCount = 32
	type fields = map[string]any
	terms := struct {
		SchemaVersion int      `json:"schemaVersion"`
		TermSetID     string   `json:"termSetId"`
		Bonds         []fields `json:"bonds"`
	}{SchemaVersion: 1, TermSetID: "generated-terms"}
	var requests strings.Builder
	var expected []curveResult
	for row := range rowCount {
		if row == rowCount/2 {
			requests.WriteString("{\"schemaVersion\":\n")
			expected = append(expected, curveResult{})
		}
		face := int64(1000 + 37*row)
		rateBps := int64(125 + 19*row)
		id := fmt.Sprintf("BOND-%02d", row)
		terms.Bonds = append(terms.Bonds, fields{
			"bondId": id, "currency": "USD", "accrualStart": "2025-01-02", "maturityDate": "2027-01-02",
			"faceAmount": fmt.Sprint(face), "frequencyMonths": 12, "dayCount": "ACT_365F",
			"roll": fields{"type": "DAY_OF_MONTH", "day": 2}, "stub": fields{"type": "NONE"},
			"paymentConvention": "UNADJUSTED", "paymentCalendarId": "WEEKDAYS", "settlementCalendarId": "WEEKDAYS",
			"settlementLagBusinessDays": 0, "coupon": fields{"type": "FIXED", "rate": fmt.Sprintf("0.%04d", rateBps)},
		})
		request, err := json.Marshal(fields{
			"schemaVersion": 1, "requestId": id, "operation": "PRICE_CURVE", "bondId": id,
			"settlementDate": "2025-01-02", "discountCurveId": "USD-ISSUER",
		})
		if err != nil {
			t.Fatal(err)
		}
		requests.Write(request)
		requests.WriteByte('\n')
		// Two annual coupons at 0.95 and 0.90, plus principal at 0.90.
		// Derive exact expected values with rationals, independently of the engine.
		dirtyNumerator := face * (90*10_000 + (95+90)*rateBps)
		dirty := big.NewRat(dirtyNumerator, 1_000_000).FloatString(8)
		per100 := big.NewRat(100*dirtyNumerator, 1_000_000*face).FloatString(12)
		expected = append(expected, curveResult{dirty, per100, per100})
	}
	data, err := json.Marshal(terms)
	if err != nil {
		t.Fatal(err)
	}
	termsPath := filepath.Join(work, "terms.json")
	batchPath := filepath.Join(work, "requests.jsonl")
	if err := os.WriteFile(termsPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(batchPath, []byte(requests.String()), 0600); err != nil {
		t.Fatal(err)
	}
	return termsPath, batchPath, expected
}
