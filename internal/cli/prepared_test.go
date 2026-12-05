package cli

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestPreparedBatchMatchesColdRequestsAcrossSnapshots(t *testing.T) {
	base := compactFixtureRequest(t, "curve-price.json")
	later := strings.Replace(base, `"settlementDate":"2025-01-02"`, `"settlementDate":"2025-05-09"`, 1)
	if later == base {
		t.Fatal("curve fixture no longer contains the tested settlement date")
	}
	withSpread := strings.TrimSuffix(later, "}") + `,"spread":"0.01","includeRisk":true}`
	requests := []string{base, later, withSpread, base, withSpread, later}
	batchPath := writeCLIFile(t, "prepared.jsonl", []byte(strings.Join(requests, "\n")))
	market := fixture(t, "market.json")
	changedMarket := bytes.Replace(market, []byte(`"discountFactor": "0.95"`), []byte(`"discountFactor": "0.84"`), 1)
	if bytes.Equal(changedMarket, market) {
		t.Fatal("market fixture no longer contains the tested curve node")
	}
	marketPaths := []string{fixtureDirectory + "market.json", writeCLIFile(t, "changed-market.json", changedMarket)}
	var firstQuote string
	for _, marketPath := range marketPaths {
		args := []string{"--calendars", fixtureDirectory + "calendars.json", "--terms", fixtureDirectory + "terms.json", "--market", marketPath}
		batchArgs := append([]string{"batch", "--workers", "1", "--input", batchPath}, args...)
		var stdout, stderr bytes.Buffer
		if code := Main(batchArgs, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
			t.Fatalf("batch returned %d, stdout %s, stderr %s", code, stdout.Bytes(), stderr.Bytes())
		}
		rows := bytes.Split(bytes.TrimSuffix(stdout.Bytes(), []byte("\n")), []byte("\n"))
		if len(rows) != len(requests) {
			t.Fatalf("got %d rows, want %d", len(rows), len(requests))
		}
		for i, request := range requests {
			path := writeCLIFile(t, "prepared-request.json", []byte(request))
			runArgs := append([]string{"run", "--request", path}, args...)
			var single bytes.Buffer
			if code := Main(runArgs, &single, &stderr); code != 0 || stderr.Len() != 0 {
				t.Fatalf("cold row %d returned %d, stdout %s, stderr %s", i+1, code, single.Bytes(), stderr.Bytes())
			}
			lineNumber := []byte(fmt.Sprintf(`"lineNumber":%d,`, i+1))
			if normalized := bytes.Replace(rows[i], lineNumber, nil, 1); !bytes.Equal(normalized, bytes.TrimSuffix(single.Bytes(), []byte("\n"))) {
				t.Errorf("row %d differs from the cold response\n%s\n%s", i+1, rows[i], single.Bytes())
			}
		}
		quote, _ := readBatchResponses(t, stdout.Bytes())[1].Result.(map[string]any)["dirtyPer100"].(string)
		if quote == "" || quote == firstQuote {
			t.Errorf("reloaded market returned unchanged or missing dirty quote %v", quote)
		}
		firstQuote = quote
	}
}
