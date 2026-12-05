package cli

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
	"unicode/utf8"
)

func FuzzDecodeRequest(f *testing.F) {
	for _, name := range []string{"schedule.json", "cashflows.json", "curve-price.json", "yield-price.json", "solve-yield.json", "demand-model.json", "demand-arc.json"} {
		f.Add(fixture(f, name))
	}
	for _, seed := range []string{"", `{"schemaVersion":`, `{"requestId":"first","requestId":"second"}`, "{\"requestId\":\"\xff\"}"} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, input []byte) {
		result, err := DecodeRequest(input)
		if err != nil {
			return
		}
		var compact bytes.Buffer
		if !utf8.Valid(input) || json.Compact(&compact, input) != nil {
			t.Fatalf("accepted invalid JSON %q", input)
		}
		compactResult, err := DecodeRequest(compact.Bytes())
		if err != nil || !reflect.DeepEqual(result, compactResult) {
			t.Fatalf("removing insignificant JSON whitespace changed the decoded request: %q, %v", input, err)
		}
	})
}
