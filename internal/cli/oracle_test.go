package cli

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
)

func TestOracleWireResponses(t *testing.T) {
	var expected map[string]json.RawMessage
	if err := json.Unmarshal(fixture(t, "oracle-wire.json"), &expected); err != nil {
		t.Fatal(err)
	}
	for _, request := range []string{"schedule", "cashflows", "curve-price", "yield-price", "solve-yield", "demand-model", "demand-arc"} {
		t.Run(request, func(t *testing.T) {
			args := []string{"run", "--request", fixtureDirectory + request + ".json"}
			if request != "demand-model" && request != "demand-arc" {
				args = append(args, "--calendars", fixtureDirectory+"calendars.json", "--terms", fixtureDirectory+"terms.json")
			}
			if request == "curve-price" {
				args = append(args, "--market", fixtureDirectory+"market.json")
			}
			var stdout, stderr bytes.Buffer
			if code := Main(args, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
				t.Fatalf("exit %d, stdout %s, stderr %s", code, stdout.Bytes(), stderr.Bytes())
			}
			got, want := decodeOracleWire(t, stdout.Bytes()), decodeOracleWire(t, expected[request])
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %s\nwant %s", stdout.Bytes(), expected[request])
			}
		})
	}
}

func decodeOracleWire(t *testing.T, input []byte) any {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(input))
	decoder.UseNumber()
	var data any
	if err := decoder.Decode(&data); err != nil {
		t.Fatal(err)
	}
	return data
}
