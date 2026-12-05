package bond

import (
	"strings"
	"testing"

	"github.com/cockroachdb/apd/v3"
)

func TestDemandModelScenariosInInputOrder(t *testing.T) {
	basis := DemandBasis{PriceType: CleanPrice, Currency: "USD", QuantityUnit: Bonds}
	options := DemandModelOptions{
		BasePrice:      apd.New(100, 0),
		BaseQuantity:   apd.New(100000, -2),
		Elasticity:     apd.New(-2, 0),
		ScenarioPrices: []*apd.Decimal{apd.New(110, 0), apd.New(10000, -2), apd.New(90, 0), apd.New(110, 0)},
	}
	result, err := DemandModel(basis, options)
	if err != nil {
		t.Fatal(err)
	}
	if result.DemandBasis != basis || len(result.Scenarios) != len(options.ScenarioPrices) {
		t.Fatalf("result = %+v, want original demand basis and four scenarios", result)
	}
	if got := result.Scenarios[1].Quantity.Text('f'); got != options.BaseQuantity.Text('f') {
		t.Errorf("base price quantity = %s, want exact base quantity %s", got, options.BaseQuantity)
	}
	for i, want := range []struct{ quantity, slope string }{
		{"826.44628099", "-15.026296018032"},
		{"1000.00000000", "-20.000000000000"},
		{"1234.56790123", "-27.434842249657"},
		{"826.44628099", "-15.026296018032"},
	} {
		got := result.Scenarios[i]
		if got.Price.Cmp(options.ScenarioPrices[i]) != 0 || got.PointElasticity.Cmp(options.Elasticity) != 0 {
			t.Errorf("scenario %d = %+v, want input price %s and elasticity -2", i, got, options.ScenarioPrices[i])
		}
		var display apd.Decimal
		if _, err := workingContext.Quantize(&display, got.Quantity, -8); err != nil || display.Text('f') != want.quantity {
			t.Errorf("scenario %d quantity = (%s, %v), want %s at output precision", i, &display, err, want.quantity)
		}
		if _, err := workingContext.Quantize(&display, got.QuantitySlope, -12); err != nil || display.Text('f') != want.slope {
			t.Errorf("scenario %d slope = (%s, %v), want %s at output precision", i, &display, err, want.slope)
		}
	}
	options.BaseQuantity.SetInt64(7)
	options.ScenarioPrices[0].SetInt64(8)
	options.Elasticity.SetInt64(9)
	if result.Scenarios[1].Quantity.Cmp(apd.New(1000, 0)) != 0 || result.Scenarios[0].Price.Cmp(apd.New(110, 0)) != 0 || result.Scenarios[0].PointElasticity.Cmp(apd.New(-2, 0)) != 0 {
		t.Fatal("mutating model inputs changed an existing scenario result")
	}
}

func TestDemandModelZeroElasticity(t *testing.T) {
	basis := DemandBasis{PriceType: DirtyPrice, Currency: "EUR", QuantityUnit: FaceAmount}
	options := DemandModelOptions{
		BasePrice: apd.New(100, 0), BaseQuantity: apd.New(155, -1), Elasticity: apd.New(0, 0),
		ScenarioPrices: []*apd.Decimal{apd.New(110, 0), apd.New(100, 0)},
	}
	result, err := DemandModel(basis, options)
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range result.Scenarios {
		if scenario.Quantity.Cmp(options.BaseQuantity) != 0 || scenario.QuantitySlope.Sign() != 0 {
			t.Errorf("scenario at %s = %+v, want constant quantity %s and zero slope", scenario.Price, scenario, options.BaseQuantity)
		}
	}
}

func TestDemandModelRejectsInvalidInputs(t *testing.T) {
	basis := DemandBasis{PriceType: CleanPrice, Currency: "USD", QuantityUnit: Bonds}
	for _, tc := range []struct {
		name, want string
		change     func(*DemandModelOptions)
	}{
		{"zero base price", "INVALID_DEMAND_INPUT: base price", func(o *DemandModelOptions) { o.BasePrice = apd.New(0, 0) }},
		{"zero base quantity", "INVALID_DEMAND_INPUT: base quantity", func(o *DemandModelOptions) { o.BaseQuantity = apd.New(0, 0) }},
		{"positive elasticity", "INVALID_DEMAND_INPUT: elasticity", func(o *DemandModelOptions) { o.Elasticity = apd.New(1, 0) }},
		{"elasticity below limit", "INVALID_DEMAND_INPUT: elasticity", func(o *DemandModelOptions) { o.Elasticity = apd.New(-21, 0) }},
		{"no scenarios", "INVALID_DEMAND_INPUT: expected 1 to 1000", func(o *DemandModelOptions) { o.ScenarioPrices = nil }},
		{"too many scenarios", "INVALID_DEMAND_INPUT: expected 1 to 1000", func(o *DemandModelOptions) { o.ScenarioPrices = make([]*apd.Decimal, 1001) }},
		{"invalid second price", "INVALID_DEMAND_INPUT: scenario 2 price", func(o *DemandModelOptions) { o.ScenarioPrices = append(o.ScenarioPrices, apd.New(-1, 0)) }},
		{"exponent outside supported range", "NUMERIC_RANGE: exponential argument", func(o *DemandModelOptions) {
			o.BasePrice, o.Elasticity = apd.New(999999999999999999, 0), apd.New(-20, 0)
			o.ScenarioPrices[0] = apd.New(1, -18)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := DemandModelOptions{
				BasePrice: apd.New(100, 0), BaseQuantity: apd.New(1000, 0), Elasticity: apd.New(-2, 0),
				ScenarioPrices: []*apd.Decimal{apd.New(110, 0)},
			}
			tc.change(&options)
			if result, err := DemandModel(basis, options); err == nil || !strings.HasPrefix(err.Error(), tc.want) || len(result.Scenarios) != 0 {
				t.Errorf("result = (%+v, %v), want no scenarios and error %q", result, err, tc.want)
			}
		})
	}
}

func TestDemandArc(t *testing.T) {
	basis := DemandBasis{PriceType: CleanPrice, Currency: "USD", QuantityUnit: Bonds}
	for _, tc := range []struct {
		name          string
		first, second DemandObservation
		want          string
	}{
		{"learning fixture", demandObservation(100, 1000), demandObservation(110, 800), "-2.33333333333333333333333333333333333333333"},
		{"unchanged quantity", demandObservation(100, 101), demandObservation(110, 101), "0"},
		{"one zero quantity", demandObservation(100, 100), demandObservation(300, 0), "-2"},
		{"positive elasticity", demandObservation(100, 10), demandObservation(300, 30), "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want, _, err := apd.NewFromString(tc.want)
			if err != nil {
				t.Fatal(err)
			}
			for _, pair := range [][2]DemandObservation{{tc.first, tc.second}, {tc.second, tc.first}} {
				result, err := DemandArc(basis, pair[0], pair[1])
				if err != nil {
					t.Fatal(err)
				}
				if result.DemandBasis != basis || result.ArcElasticity.Cmp(want) != 0 {
					t.Errorf("DemandArc = %+v, want elasticity %s with basis %+v", result, want, basis)
				}
			}
		})
	}
}

func TestDemandArcRejectsInvalidInput(t *testing.T) {
	basis := DemandBasis{PriceType: DirtyPrice, Currency: "USD", QuantityUnit: FaceAmount}
	for _, tc := range []struct {
		name, want    string
		first, second DemandObservation
	}{
		{"equal prices by numeric value", "prices must be distinct", demandObservation(100, 50), DemandObservation{Price: apd.New(10000, -2), Quantity: apd.New(5, 0)}},
		{"nonpositive price", "price must be finite and positive", demandObservation(0, 50), demandObservation(110, 25)},
		{"negative quantity", "quantity must be finite and nonnegative", demandObservation(100, 50), demandObservation(110, -1)},
		{"both quantities zero", "positive quantity", demandObservation(100, 0), demandObservation(110, 0)},
		{"non-finite price", "price must be finite", DemandObservation{Price: &apd.Decimal{Form: apd.NaN}, Quantity: apd.New(5, 0)}, demandObservation(110, 25)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DemandArc(basis, tc.first, tc.second)
			if err == nil || !strings.HasPrefix(err.Error(), "INVALID_DEMAND_INPUT:") || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want INVALID_DEMAND_INPUT with %q", err, tc.want)
			}
		})
	}
	for _, invalid := range []DemandBasis{
		{PriceType: "UNKNOWN", Currency: "USD", QuantityUnit: FaceAmount},
		{PriceType: DirtyPrice, Currency: "usd", QuantityUnit: FaceAmount},
		{PriceType: DirtyPrice, Currency: "USD", QuantityUnit: "UNKNOWN"},
	} {
		if _, err := DemandArc(invalid, demandObservation(100, 50), demandObservation(110, 25)); err == nil || !strings.HasPrefix(err.Error(), "INVALID_DEMAND_INPUT:") {
			t.Errorf("basis %+v returned %v, want INVALID_DEMAND_INPUT", invalid, err)
		}
	}
}

func demandObservation(price, quantity int64) DemandObservation {
	return DemandObservation{Price: apd.New(price, 0), Quantity: apd.New(quantity, 0)}
}
