package bond

import (
	"fmt"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/Mayur589/pricing-engine/src/internal/boundedcache"
	"github.com/cockroachdb/apd/v3"
)

// CurveNode associates a date with its discount factor from the valuation date.
type CurveNode struct {
	Date           Date
	DiscountFactor *apd.Decimal
}

// Curve is a currency-specific series of discount factors in date order.
type Curve struct {
	CurveID  string
	Currency string
	Nodes    []CurveNode
}

// IndexDefinition identifies a floating-rate index and its projection curve.
type IndexDefinition struct {
	IndexID           string
	Currency          string
	ProjectionCurveID string
	DayCount          DayCount
}

// Fixing records an observed index rate and its publication time.
type Fixing struct {
	IndexID     string
	FixingDate  Date
	Rate        *apd.Decimal
	PublishedAt time.Time
}

// MarketSnapshotInput supplies one version of the typed market data.
type MarketSnapshotInput struct {
	SnapshotID    string
	ValuationDate Date
	AsOf          time.Time
	Curves        []Curve
	Indices       []IndexDefinition
	Fixings       []Fixing
}

// MarketSnapshot owns its validated data. Lookups return copies of mutable values.
type MarketSnapshot struct {
	id            string
	valuationDate Date
	asOf          time.Time
	curves        map[string]*marketCurve
	indices       map[string]IndexDefinition
	fixings       map[fixingKey]Fixing
}

const interpolatedFactorLimit = 4096

type factorKey struct {
	curve *marketCurve
	date  Date
}

type marketCurve struct {
	Curve
	logs    []curveLog
	factors *boundedcache.Cache[factorKey, *apd.Decimal]
}

type curveLog struct {
	once  sync.Once
	value *apd.Decimal
	err   error
}

func (log *curveLog) get(factor *apd.Decimal) (*apd.Decimal, error) {
	log.once.Do(func() { log.value, log.err = decimalLn(factor) })
	return log.value, log.err
}

type fixingKey struct {
	indexID string
	date    Date
}

var marketIdentifier = regexp.MustCompile(`^[A-Za-z0-9._-]{1,80}$`)
var marketCurrency = regexp.MustCompile(`^[A-Z]{3}$`)

// NewMarketSnapshot validates market data and copies it into the snapshot.
func NewMarketSnapshot(input MarketSnapshotInput) (*MarketSnapshot, error) {
	if !marketIdentifier.MatchString(input.SnapshotID) {
		return nil, fmt.Errorf("INVALID_MARKET: invalid snapshot ID %q", input.SnapshotID)
	}
	asOf, valuation := input.AsOf.UTC(), input.ValuationDate.utcMidnight()
	if asOf.Year() != valuation.Year() || asOf.YearDay() != valuation.YearDay() {
		return nil, fmt.Errorf("INVALID_MARKET: as-of UTC date must equal valuation date %s", input.ValuationDate)
	}
	snapshot := &MarketSnapshot{
		id:            input.SnapshotID,
		valuationDate: input.ValuationDate,
		asOf:          asOf,
		curves:        make(map[string]*marketCurve, len(input.Curves)),
		indices:       make(map[string]IndexDefinition, len(input.Indices)),
		fixings:       make(map[fixingKey]Fixing, len(input.Fixings)),
	}
	factors := boundedcache.New[factorKey, *apd.Decimal](interpolatedFactorLimit)
	for _, curve := range input.Curves {
		if _, exists := snapshot.curves[curve.CurveID]; exists {
			return nil, fmt.Errorf("INVALID_MARKET: duplicate curve ID %q", curve.CurveID)
		}
		if err := validateCurve(curve, input.ValuationDate); err != nil {
			return nil, fmt.Errorf("INVALID_MARKET: curve %q: %w", curve.CurveID, err)
		}
		snapshot.curves[curve.CurveID] = &marketCurve{Curve: cloneCurve(curve), logs: make([]curveLog, len(curve.Nodes)), factors: factors}
	}
	for _, index := range input.Indices {
		if err := snapshot.addIndex(index); err != nil {
			return nil, err
		}
	}
	for _, fixing := range input.Fixings {
		if err := snapshot.addFixing(fixing); err != nil {
			return nil, err
		}
	}
	return snapshot, nil
}

func validateCurve(curve Curve, valuationDate Date) error {
	if !marketIdentifier.MatchString(curve.CurveID) {
		return fmt.Errorf("invalid curve ID")
	}
	if !marketCurrency.MatchString(curve.Currency) {
		return fmt.Errorf("invalid currency %q", curve.Currency)
	}
	if len(curve.Nodes) < 2 || len(curve.Nodes) > 4096 {
		return fmt.Errorf("expected 2 to 4096 nodes")
	}
	if curve.Nodes[0].Date != valuationDate {
		return fmt.Errorf("first node date must equal valuation date %s", valuationDate)
	}
	minimum, maximum, one := apd.New(1, -12), apd.New(1, 6), apd.New(1, 0)
	for i, node := range curve.Nodes {
		if i > 0 && node.Date.Compare(curve.Nodes[i-1].Date) <= 0 {
			return fmt.Errorf("node dates must be strictly increasing at %s", node.Date)
		}
		factor := node.DiscountFactor
		if factor == nil || factor.Form != apd.Finite || factor.Cmp(minimum) < 0 || factor.Cmp(maximum) > 0 {
			return fmt.Errorf("discount factor on %s must be finite and between 0.000000000001 and 1000000", node.Date)
		}
		if i == 0 && factor.Cmp(one) != 0 {
			return fmt.Errorf("first discount factor must equal 1")
		}
	}
	if curve.Nodes[len(curve.Nodes)-1].Date.exceedsYearsFrom(valuationDate, 100) {
		return fmt.Errorf("curve horizon exceeds 100 calendar years")
	}
	return nil
}

func (snapshot *MarketSnapshot) addIndex(index IndexDefinition) error {
	if !marketIdentifier.MatchString(index.IndexID) || !marketCurrency.MatchString(index.Currency) {
		return fmt.Errorf("INVALID_MARKET: invalid index ID %q or currency %q", index.IndexID, index.Currency)
	}
	if _, exists := snapshot.indices[index.IndexID]; exists {
		return fmt.Errorf("INVALID_MARKET: duplicate index ID %q", index.IndexID)
	}
	if index.DayCount != Act360 && index.DayCount != Act365F {
		return fmt.Errorf("INVALID_MARKET: unsupported day count %q for index %q", index.DayCount, index.IndexID)
	}
	curve, found := snapshot.curves[index.ProjectionCurveID]
	if !found || curve.Currency != index.Currency {
		return fmt.Errorf("INVALID_MARKET: index %q requires a projection curve %q in %s", index.IndexID, index.ProjectionCurveID, index.Currency)
	}
	snapshot.indices[index.IndexID] = index
	return nil
}

func (snapshot *MarketSnapshot) addFixing(fixing Fixing) error {
	if _, found := snapshot.indices[fixing.IndexID]; !found {
		return fmt.Errorf("INVALID_MARKET: fixing references unknown index %q", fixing.IndexID)
	}
	key := fixingKey{indexID: fixing.IndexID, date: fixing.FixingDate}
	if _, exists := snapshot.fixings[key]; exists {
		return fmt.Errorf("INVALID_MARKET: duplicate fixing for index %q on %s", fixing.IndexID, fixing.FixingDate)
	}
	if fixing.Rate == nil || fixing.Rate.Form != apd.Finite {
		return fmt.Errorf("INVALID_MARKET: fixing for index %q on %s must be finite", fixing.IndexID, fixing.FixingDate)
	}
	if fixing.PublishedAt.After(snapshot.asOf) || fixing.PublishedAt.Before(fixing.FixingDate.utcMidnight()) {
		return fmt.Errorf("INVALID_MARKET: publication for index %q on %s must be on or after the fixing date and at or before the snapshot cutoff", fixing.IndexID, fixing.FixingDate)
	}
	fixing.PublishedAt = fixing.PublishedAt.UTC()
	fixing.Rate = new(apd.Decimal).Set(fixing.Rate)
	snapshot.fixings[key] = fixing
	return nil
}

// ID returns the snapshot identifier.
func (snapshot *MarketSnapshot) ID() string { return snapshot.id }

// ValuationDate returns the common valuation date of the snapshot's curves.
func (snapshot *MarketSnapshot) ValuationDate() Date { return snapshot.valuationDate }

// AsOf returns the UTC publication cutoff.
func (snapshot *MarketSnapshot) AsOf() time.Time { return snapshot.asOf }

// Curve returns a copy of the named curve and its nodes.
func (snapshot *MarketSnapshot) Curve(id string) (Curve, bool) {
	curve, found := snapshot.curves[id]
	if !found {
		return Curve{}, false
	}
	return cloneCurve(curve.Curve), true
}

// DiscountFactor returns a factor from the valuation date to date. It uses
// log-linear interpolation between consecutive nodes and requires curve coverage.
func (snapshot *MarketSnapshot) DiscountFactor(curveID string, date Date) (*apd.Decimal, error) {
	curve, err := snapshot.requireCurve(curveID)
	if err != nil {
		return nil, err
	}
	factor, err := curve.discountFactor(date)
	if err != nil {
		return nil, err
	}
	return new(apd.Decimal).Set(factor), nil
}

func (snapshot *MarketSnapshot) requireCurve(curveID string) (*marketCurve, error) {
	if snapshot == nil {
		return nil, fmt.Errorf("MISSING_MARKET: a market snapshot is required")
	}
	curve, found := snapshot.curves[curveID]
	if !found {
		return nil, fmt.Errorf("MISSING_CURVE: curve %q is absent from snapshot %q", curveID, snapshot.id)
	}
	return curve, nil
}

// discountFactor returns a read-only operand owned by the snapshot.
func (curve *marketCurve) discountFactor(date Date) (*apd.Decimal, error) {
	nodes := curve.Nodes
	i, exact := slices.BinarySearchFunc(nodes, date, func(node CurveNode, target Date) int {
		return node.Date.Compare(target)
	})
	if exact {
		return nodes[i].DiscountFactor, nil
	}
	if i == 0 || i == len(nodes) {
		return nil, fmt.Errorf("CURVE_OUT_OF_RANGE: %s is outside curve %q coverage (%s through %s)", date, curve.CurveID, nodes[0].Date, nodes[len(nodes)-1].Date)
	}
	left, right := nodes[i-1], nodes[i]
	if left.DiscountFactor.Cmp(right.DiscountFactor) == 0 {
		return left.DiscountFactor, nil
	}
	key := factorKey{curve: curve, date: date}
	if factor, found := curve.factors.Get(key); found {
		return factor, nil
	}
	weight, err := dayCountFraction(left.Date.DaysUntil(date), left.Date.DaysUntil(right.Date))
	if err != nil {
		return nil, err
	}
	logLeft, err := curve.logs[i-1].get(left.DiscountFactor)
	if err != nil {
		return nil, err
	}
	logRight, err := curve.logs[i].get(right.DiscountFactor)
	if err != nil {
		return nil, err
	}
	factor, err := interpolateDiscountFactor(logLeft, logRight, weight)
	if err != nil {
		return nil, err
	}
	return curve.factors.Store(key, factor), nil
}

func interpolateDiscountFactor(logLeft, logRight, weight *apd.Decimal) (*apd.Decimal, error) {
	// Interpolate the logarithm as logLeft + weight × (logRight - logLeft).
	var logFactor apd.Decimal
	_, err := workingContext.Sub(&logFactor, logRight, logLeft)
	if err := checkDecimalResult("calculate curve log-factor difference", &logFactor, err); err != nil {
		return nil, err
	}
	_, err = workingContext.Mul(&logFactor, &logFactor, weight)
	if err := checkDecimalResult("weight curve log-factor difference", &logFactor, err); err != nil {
		return nil, err
	}
	_, err = workingContext.Add(&logFactor, logLeft, &logFactor)
	if err := checkDecimalResult("interpolate curve log factor", &logFactor, err); err != nil {
		return nil, err
	}
	return decimalExp(&logFactor)
}

// Index returns the named index definition.
func (snapshot *MarketSnapshot) Index(id string) (IndexDefinition, bool) {
	index, found := snapshot.indices[id]
	return index, found
}

// Fixing returns the published observation for the given index and date.
func (snapshot *MarketSnapshot) Fixing(indexID string, date Date) (Fixing, bool) {
	fixing, found := snapshot.fixings[fixingKey{indexID: indexID, date: date}]
	if found {
		fixing.Rate = new(apd.Decimal).Set(fixing.Rate)
	}
	return fixing, found
}

func cloneCurve(curve Curve) Curve {
	nodes := make([]CurveNode, len(curve.Nodes))
	for i, node := range curve.Nodes {
		nodes[i] = CurveNode{Date: node.Date, DiscountFactor: new(apd.Decimal).Set(node.DiscountFactor)}
	}
	curve.Nodes = nodes
	return curve
}
