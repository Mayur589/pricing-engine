// Package benchdata builds the reproducible Step 35 pricing workload.
package benchdata

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"time"
)

const (
	BondCount = 10_000
	Valuation = "2025-01-02"
	Maturity  = "2037-01-02"
)

const calendars = `{"schemaVersion":1,"calendarSetId":"bench-calendars","calendars":[{"id":"WEEKDAYS","validFrom":"2024-12-01","validThrough":"2037-12-31","weekendDays":[6,7],"holidays":[]}]}`

type object = map[string]any

// Datasets supplies JSON inputs shared by the CLI run and Go benchmarks.
func Datasets() (calendarJSON, termJSON, marketJSON []byte) {
	rng := rand.New(rand.NewPCG(35, 2025))
	bonds := make([]object, BondCount)
	for i := range bonds {
		rate := fmt.Sprintf("0.%04d", 200+rng.IntN(401))
		term := object{
			"bondId": BondID(i), "currency": "USD", "accrualStart": Valuation, "maturityDate": Maturity,
			"faceAmount": fmt.Sprintf("%d", 100_000+i), "frequencyMonths": 6, "dayCount": "ACT_365F",
			"roll": object{"type": "DAY_OF_MONTH", "day": 2}, "stub": object{"type": "NONE"},
			"paymentConvention": "UNADJUSTED", "paymentCalendarId": "WEEKDAYS",
			"settlementCalendarId": "WEEKDAYS", "settlementLagBusinessDays": 0,
			"coupon": object{"type": "FIXED", "rate": rate},
		}
		switch i % 20 {
		case 16, 17:
			term["coupon"] = object{"type": "FLOATING", "indexId": "USD-INDEX", "fixingCalendarId": "WEEKDAYS", "fixingLagBusinessDays": 0, "spread": "0.005"}
		case 18:
			term["repayments"] = []object{{"periodEnd": "2031-01-02", "amount": "25000"}}
		case 19:
			term["accrualStart"] = "2025-01-04"
			term["stub"] = object{"type": "SHORT_FIRST"}
			term["dayCount"] = "ACT_ACT_ICMA"
		}
		bonds[i] = term
	}
	terms := object{"schemaVersion": 1, "termSetId": "bench-terms", "bonds": bonds}
	market := object{
		"schemaVersion": 1, "snapshotId": "bench-market", "valuationDate": Valuation, "asOf": Valuation + "T12:00:00Z",
		"curves":  []object{curve("USD-DENSE", 6, 130), curve("USD-SPARSE", 12, 140)},
		"indices": []object{{"indexId": "USD-INDEX", "currency": "USD", "projectionCurveId": "USD-DENSE", "dayCount": "ACT_360"}},
		"fixings": []object{{"indexId": "USD-INDEX", "fixingDate": Valuation, "rate": "0.025", "publishedAt": Valuation + "T09:00:00Z"}},
	}
	return []byte(calendars), encode(terms), encode(market)
}

func curve(id string, step, decline int) object {
	issue, _ := time.Parse(time.DateOnly, Valuation)
	var nodes []object
	for month := 0; month <= 144; month += step {
		factor := 10_000 - decline*(month/6)
		nodes = append(nodes, object{"date": issue.AddDate(0, month, 0).Format(time.DateOnly),
			"discountFactor": fmt.Sprintf("%d.%04d", factor/10_000, factor%10_000)})
	}
	return object{"curveId": id, "currency": "USD", "nodes": nodes}
}

func BondID(i int) string { return fmt.Sprintf("BOND-%05d", i) }

// Settlement covers five weekday dates while keeping all 24 coupons outstanding.
func Settlement(i int) string { return fmt.Sprintf("2025-01-%02d", 6+i%5) }

func CurveID(i int) string {
	if (i/20)%4 == 0 {
		return "USD-SPARSE"
	}
	return "USD-DENSE"
}

// BondIndex walks a full permutation before repeating so early batches include all bond types.
func BondIndex(row int) int { return ((row % BondCount) * 7297) % BondCount }

// NonzeroSpread contains the fixed positive and negative spreads for scenario runs.
func NonzeroSpread(row int) string {
	return [...]string{"-0.005", "-0.001", "0.001", "0.005"}[SpreadIndex(row)]
}

func SpreadIndex(row int) int { return (row + row/BondCount) % 4 }

func Request(row int, nonzero bool) []byte {
	index := BondIndex(row)
	spread := "0"
	if nonzero {
		spread = NonzeroSpread(row)
	}
	return encode(object{
		"schemaVersion": 1, "requestId": fmt.Sprintf("row-%06d", row+1), "operation": "PRICE_CURVE",
		"bondId": BondID(index), "settlementDate": Settlement(index), "discountCurveId": CurveID(index), "spread": spread,
	})
}

func encode(value any) []byte {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return data
}
