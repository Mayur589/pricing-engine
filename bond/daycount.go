package bond

import (
	"fmt"

	"github.com/cockroachdb/apd/v3"
)

// DayCount identifies the convention used to measure an accrual period.
type DayCount string

const (
	Act365F DayCount = "ACT_365F"
	Act360  DayCount = "ACT_360"
)

// YearFraction measures the interval from start (inclusive) to end (exclusive)
// using the supplied day-count convention.
func YearFraction(convention DayCount, start, end Date) (*apd.Decimal, error) {
	var denominator int64
	switch convention {
	case Act365F:
		denominator = 365
	case Act360:
		denominator = 360
	default:
		return nil, fmt.Errorf("unsupported day-count convention %q", convention)
	}

	days := start.DaysUntil(end)
	if days < 0 {
		return nil, fmt.Errorf("day-count end %s is before start %s", end, start)
	}
	if days == 0 {
		return apd.New(0, 0), nil
	}

	var fraction apd.Decimal
	_, err := workingContext.Quo(&fraction, apd.New(int64(days), 0), apd.New(denominator, 0))
	if err != nil {
		return nil, fmt.Errorf("NUMERIC_RANGE: calculate year fraction: %w", err)
	}
	if fraction.Form != apd.Finite {
		return nil, fmt.Errorf("NUMERIC_RANGE: year fraction is not finite")
	}
	return &fraction, nil
}
