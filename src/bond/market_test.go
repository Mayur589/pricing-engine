package bond

import (
	"strings"
	"testing"
	"time"

	"github.com/cockroachdb/apd/v3"
)

func TestMarketSnapshotOwnsInputAndLookupData(t *testing.T) {
	input := marketTestInput(t)
	valuationDate, asOf := input.ValuationDate, input.AsOf
	snapshot, err := NewMarketSnapshot(input)
	if err != nil {
		t.Fatal(err)
	}
	input.Curves[0].Nodes[1].DiscountFactor.SetInt64(7)
	input.Curves[0].Nodes[1].Date = valuationDate
	input.Curves[0].CurveID = "changed"
	input.Indices[0].DayCount = ActActISDA
	input.Fixings[0].Rate.SetInt64(8)
	input.Fixings[0].PublishedAt = time.Time{}

	curve, ok := snapshot.Curve("usd.projection")
	if !ok || len(curve.Nodes) != 3 {
		t.Fatalf("curve = %+v, want three saved nodes", curve)
	}
	fixing, ok := snapshot.Fixing("USD-INDEX", valuationDate)
	if !ok || fixing.Rate == nil {
		t.Fatalf("fixing = %+v, want a saved same-day rate", fixing)
	}
	curve.Nodes[1].DiscountFactor.SetInt64(9)
	curve.Nodes[1].Date = valuationDate
	fixing.Rate.SetInt64(10)

	curve, _ = snapshot.Curve("usd.projection")
	fixing, _ = snapshot.Fixing("USD-INDEX", valuationDate)
	index, _ := snapshot.Index("USD-INDEX")
	if snapshot.ID() != "snapshot-01" || snapshot.ValuationDate() != valuationDate || !snapshot.AsOf().Equal(asOf) {
		t.Fatal("snapshot metadata changed")
	}
	if curve.Nodes[1].DiscountFactor.Cmp(apd.New(95, -2)) != 0 || curve.Nodes[1].Date.String() != "2026-01-02" {
		t.Errorf("curve node = %+v, want 0.95 on 2026-01-02", curve.Nodes[1])
	}
	if fixing.Rate.Cmp(apd.New(-5, -3)) != 0 || !fixing.PublishedAt.Equal(asOf) || index.DayCount != Act360 {
		t.Errorf("fixing = %+v, index = %+v, want original fixing and index", fixing, index)
	}
	if _, ok := snapshot.Curve("USD.PROJECTION"); ok {
		t.Error("curve lookup should be case-sensitive")
	}
}

func TestInterpolatedFactorsStayWithTheirSnapshot(t *testing.T) {
	input := marketTestInput(t)
	second := input.Curves[0]
	second.CurveID = "different-curve"
	second.Nodes = []CurveNode{{input.ValuationDate, apd.New(1, 0)}, {input.Curves[0].Nodes[1].Date, apd.New(9, -1)}}
	input.Curves = append(input.Curves, second)
	firstSnapshot, err := NewMarketSnapshot(input)
	if err != nil {
		t.Fatal(err)
	}
	input.Curves[0].Nodes[1].DiscountFactor.SetInt64(2)
	secondSnapshot, err := NewMarketSnapshot(input)
	if err != nil {
		t.Fatal(err)
	}
	date := parseScheduleTestDate(t, "2025-06-30")
	const curveID = "usd.projection"
	lookUp := func(t *testing.T, snapshot *MarketSnapshot, curve string) *apd.Decimal {
		t.Helper()
		factor, err := snapshot.DiscountFactor(curve, date)
		if err != nil {
			t.Fatal(err)
		}
		return factor
	}
	first := lookUp(t, firstSnapshot, curveID)
	warm := lookUp(t, firstSnapshot, curveID)
	if first.String() != warm.String() {
		t.Fatalf("cold factor %s differs from warm factor %s", first, warm)
	}
	warm.SetInt64(99)
	otherCurve := lookUp(t, firstSnapshot, second.CurveID)
	otherSnapshot := lookUp(t, secondSnapshot, curveID)
	if otherCurve.Cmp(first) >= 0 || first.Cmp(apd.New(1, 0)) >= 0 || otherSnapshot.Cmp(apd.New(1, 0)) <= 0 {
		t.Fatalf("factors on %s = %s (curve two), %s (snapshot one), %s (snapshot two)", date, otherCurve, first, otherSnapshot)
	}
	if again := lookUp(t, firstSnapshot, curveID); again.String() != first.String() {
		t.Errorf("first factor changed from %s to %s", first, again)
	}
}

func TestMarketSnapshotRejectsInvalidData(t *testing.T) {
	beyondHorizon := parseScheduleTestDate(t, "2125-01-03")
	for _, tc := range []struct {
		name, want string
		change     func(*MarketSnapshotInput)
	}{
		{"bad snapshot ID", "invalid snapshot ID", func(s *MarketSnapshotInput) { s.SnapshotID = "bad id" }},
		{"wrong cutoff date", "as-of UTC date", func(s *MarketSnapshotInput) { s.AsOf = s.AsOf.Add(24 * time.Hour) }},
		{"duplicate curve", "duplicate curve ID", func(s *MarketSnapshotInput) { s.Curves = append(s.Curves, s.Curves[0]) }},
		{"invalid curve currency", "invalid currency", func(s *MarketSnapshotInput) { s.Curves[0].Currency = "usd" }},
		{"duplicate curve date", "strictly increasing", func(s *MarketSnapshotInput) { s.Curves[0].Nodes[1].Date = s.ValuationDate }},
		{"first node date", "first node date", func(s *MarketSnapshotInput) { s.Curves[0].Nodes = s.Curves[0].Nodes[1:] }},
		{"first factor", "first discount factor must equal 1", func(s *MarketSnapshotInput) { s.Curves[0].Nodes[0].DiscountFactor.SetInt64(2) }},
		{"factor out of range", "discount factor on", func(s *MarketSnapshotInput) { s.Curves[0].Nodes[1].DiscountFactor = apd.New(1, -13) }},
		{"too many curve nodes", "2 to 4096 nodes", func(s *MarketSnapshotInput) { s.Curves[0].Nodes = make([]CurveNode, 4097) }},
		{"curve horizon", "100 calendar years", func(s *MarketSnapshotInput) { s.Curves[0].Nodes[2].Date = beyondHorizon }},
		{"invalid index day count", "unsupported day count", func(s *MarketSnapshotInput) { s.Indices[0].DayCount = ActActICMA }},
		{"unknown projection curve", "requires a projection curve", func(s *MarketSnapshotInput) { s.Indices[0].ProjectionCurveID = "missing" }},
		{"currency mismatch", "requires a projection curve", func(s *MarketSnapshotInput) { s.Indices[0].Currency = "EUR" }},
		{"duplicate index", "duplicate index ID", func(s *MarketSnapshotInput) { s.Indices = append(s.Indices, s.Indices[0]) }},
		{"unknown fixing index", "unknown index", func(s *MarketSnapshotInput) { s.Fixings[0].IndexID = "missing" }},
		{"duplicate fixing", "duplicate fixing", func(s *MarketSnapshotInput) { s.Fixings = append(s.Fixings, s.Fixings[0]) }},
		{"late publication", "snapshot cutoff", func(s *MarketSnapshotInput) { s.Fixings[0].PublishedAt = s.AsOf.Add(time.Nanosecond) }},
		{"publication before fixing date", "on or after the fixing date", func(s *MarketSnapshotInput) {
			s.Fixings[0].PublishedAt = s.ValuationDate.utcMidnight().Add(-time.Nanosecond)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := marketTestInput(t)
			tc.change(&input)
			_, err := NewMarketSnapshot(input)
			if err == nil || !strings.HasPrefix(err.Error(), "INVALID_MARKET:") || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want INVALID_MARKET with %q", err, tc.want)
			}
		})
	}
}

func TestMarketSnapshotDiscountFactorInterpolation(t *testing.T) {
	left := parseScheduleTestDate(t, "2024-02-28")
	right := parseScheduleTestDate(t, "2024-03-03")
	for _, tc := range []struct {
		name, date string
		end, want  *apd.Decimal
	}{
		{"midpoint", "2024-03-01", apd.New(81, -2), apd.New(90, -2)},
		{"quarter through leap-day bracket", "2024-02-29", apd.New(625, -4), apd.New(5, -1)},
		{"increasing factors", "2024-03-01", apd.New(4, 0), apd.New(2, 0)},
		{"flat factors", "2024-03-01", apd.New(1, 0), apd.New(1, 0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot, err := NewMarketSnapshot(MarketSnapshotInput{
				SnapshotID:    "curve-snapshot",
				ValuationDate: left,
				AsOf:          left.utcMidnight(),
				Curves: []Curve{{
					CurveID: "usd", Currency: "USD",
					Nodes: []CurveNode{{left, apd.New(1, 0)}, {right, tc.end}},
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			factor, err := snapshot.DiscountFactor("usd", parseScheduleTestDate(t, tc.date))
			if err != nil {
				t.Fatal(err)
			}
			var difference apd.Decimal
			if _, err := workingContext.Sub(&difference, factor, tc.want); err != nil {
				t.Fatal(err)
			}
			if difference.Abs(&difference).Cmp(apd.New(1, -39)) > 0 {
				t.Errorf("discount factor = %s, want %s", factor, tc.want)
			}
		})
	}
}

func TestMarketSnapshotDiscountFactorExactAndCoverage(t *testing.T) {
	input := marketTestInput(t)
	nodes := input.Curves[0].Nodes
	// Distinct trailing zeros make it possible to check the exact stored scale.
	nodes[1].DiscountFactor = apd.New(9500, -4)
	snapshot, err := NewMarketSnapshot(input)
	if err != nil {
		t.Fatal(err)
	}
	for _, node := range nodes {
		factor, err := snapshot.DiscountFactor("usd.projection", node.Date)
		if err != nil || factor.Text('f') != node.DiscountFactor.Text('f') {
			t.Fatalf("factor at %s = (%v, %v), want %s", node.Date, factor, err, node.DiscountFactor)
		}
		factor.SetInt64(9)
		again, err := snapshot.DiscountFactor("usd.projection", node.Date)
		if err != nil || again.Cmp(node.DiscountFactor) != 0 {
			t.Errorf("factor at %s after mutation = (%v, %v), want %s", node.Date, again, err, node.DiscountFactor)
		}
	}
	for _, input := range []string{"2025-01-01", "2027-01-03"} {
		_, err := snapshot.DiscountFactor("usd.projection", parseScheduleTestDate(t, input))
		if err == nil || !strings.HasPrefix(err.Error(), "CURVE_OUT_OF_RANGE:") {
			t.Errorf("lookup on %s returned %v, want CURVE_OUT_OF_RANGE", input, err)
		}
	}
	if _, err := snapshot.DiscountFactor("missing", input.ValuationDate); err == nil || !strings.HasPrefix(err.Error(), "MISSING_CURVE:") {
		t.Errorf("unknown curve returned %v, want MISSING_CURVE", err)
	}
}

func marketTestInput(t *testing.T) MarketSnapshotInput {
	t.Helper()
	valuation := parseScheduleTestDate(t, "2025-01-02")
	asOf := valuation.utcMidnight().Add(12 * time.Hour)
	return MarketSnapshotInput{
		SnapshotID:    "snapshot-01",
		ValuationDate: valuation,
		AsOf:          asOf,
		Curves: []Curve{{
			CurveID:  "usd.projection",
			Currency: "USD",
			Nodes: []CurveNode{
				{valuation, apd.New(100, -2)},
				{parseScheduleTestDate(t, "2026-01-02"), apd.New(95, -2)},
				{parseScheduleTestDate(t, "2027-01-02"), apd.New(101, -2)},
			},
		}},
		Indices: []IndexDefinition{{"USD-INDEX", "USD", "usd.projection", Act360}},
		Fixings: []Fixing{{"USD-INDEX", valuation, apd.New(-5, -3), asOf}},
	}
}
