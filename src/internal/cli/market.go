package cli

import (
	"strings"

	"github.com/Mayur589/pricing-engine/src/bond"
)

type marketFile struct {
	Version       int            `json:"schemaVersion"`
	SnapshotID    string         `json:"snapshotId"`
	ValuationDate *jsonDate      `json:"valuationDate"`
	AsOf          *jsonTimestamp `json:"asOf"`
	Curves        []curveWire    `json:"curves"`
	Indices       []indexWire    `json:"indices"`
	Fixings       []fixingWire   `json:"fixings"`
}

type curveWire struct {
	ID       string          `json:"curveId"`
	Currency string          `json:"currency"`
	Nodes    []curveNodeWire `json:"nodes"`
}

type curveNodeWire struct {
	Date           *jsonDate    `json:"date"`
	DiscountFactor *jsonDecimal `json:"discountFactor"`
}

type indexWire struct {
	ID                string        `json:"indexId"`
	Currency          string        `json:"currency"`
	ProjectionCurveID string        `json:"projectionCurveId"`
	DayCount          bond.DayCount `json:"dayCount"`
}

type fixingWire struct {
	IndexID     string         `json:"indexId"`
	FixingDate  *jsonDate      `json:"fixingDate"`
	Rate        *jsonDecimal   `json:"rate"`
	PublishedAt *jsonTimestamp `json:"publishedAt"`
}

// DecodeMarket decodes a v1 market file into a validated immutable snapshot.
func DecodeMarket(data []byte) (*bond.MarketSnapshot, error) {
	const code = "INVALID_MARKET"
	var wire marketFile
	if err := decodeDataset(data, &wire, code); err != nil {
		return nil, err
	}
	if err := checkVersion(wire.Version, code); err != nil {
		return nil, err
	}
	for _, field := range []struct {
		path    string
		missing bool
	}{
		{"/valuationDate", wire.ValuationDate == nil}, {"/asOf", wire.AsOf == nil},
		{"/curves", wire.Curves == nil}, {"/indices", wire.Indices == nil}, {"/fixings", wire.Fixings == nil},
	} {
		if field.missing {
			return nil, inputError(code, field.path, "required field is missing")
		}
	}
	input := bond.MarketSnapshotInput{SnapshotID: wire.SnapshotID, ValuationDate: wire.ValuationDate.Date, AsOf: wire.AsOf.Time}
	for i, curve := range wire.Curves {
		path := indexPath("/curves", i)
		if len(curve.Nodes) < 2 || len(curve.Nodes) > 4096 {
			return nil, inputError(code, path+"/nodes", "expected 2 to 4096 curve nodes")
		}
		nodes := make([]bond.CurveNode, len(curve.Nodes))
		for j, node := range curve.Nodes {
			nodePath := indexPath(path+"/nodes", j)
			if node.Date == nil {
				return nil, inputError(code, nodePath+"/date", "curve node date is required")
			}
			if node.DiscountFactor == nil {
				return nil, inputError(code, nodePath+"/discountFactor", "discount factor is required")
			}
			nodes[j] = bond.CurveNode{Date: node.Date.Date, DiscountFactor: node.DiscountFactor.Decimal}
		}
		input.Curves = append(input.Curves, bond.Curve{CurveID: curve.ID, Currency: curve.Currency, Nodes: nodes})
	}
	for _, index := range wire.Indices {
		input.Indices = append(input.Indices, bond.IndexDefinition{IndexID: index.ID, Currency: index.Currency, ProjectionCurveID: index.ProjectionCurveID, DayCount: index.DayCount})
	}
	for i, fixing := range wire.Fixings {
		path := indexPath("/fixings", i)
		if fixing.FixingDate == nil || fixing.Rate == nil || fixing.PublishedAt == nil {
			return nil, inputError(code, path, "fixingDate, rate, and publishedAt are required")
		}
		input.Fixings = append(input.Fixings, bond.Fixing{IndexID: fixing.IndexID, FixingDate: fixing.FixingDate.Date, Rate: fixing.Rate.Decimal, PublishedAt: fixing.PublishedAt.Time})
	}
	snapshot, err := bond.NewMarketSnapshot(input)
	if err != nil {
		return nil, inputError(code, "", "%s", strings.TrimPrefix(err.Error(), code+": "))
	}
	return snapshot, nil
}
