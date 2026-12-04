package bond

import (
	"fmt"
	"time"

	"github.com/cockroachdb/apd/v3"
)

// DayCount identifies the convention used to measure an accrual period.
type DayCount string

const (
	Act365F    DayCount = "ACT_365F"
	Act360     DayCount = "ACT_360"
	ActActISDA DayCount = "ACT_ACT_ISDA"
)

// YearFraction measures the interval from start (inclusive) to end (exclusive)
// using the supplied day-count convention.
func YearFraction(convention DayCount, start, end Date) (*apd.Decimal, error) {
	var denominator int
	switch convention {
	case Act365F:
		denominator = 365
	case Act360:
		denominator = 360
	case ActActISDA:
		// Each calendar year supplies its own denominator.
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
	if convention == ActActISDA {
		return actualActualISDA(start, end)
	}
	return dayCountFraction(days, denominator)
}

func dayCountFraction(days, denominator int) (*apd.Decimal, error) {
	var fraction apd.Decimal
	_, err := workingContext.Quo(&fraction, apd.New(int64(days), 0), apd.New(int64(denominator), 0))
	if err := checkDecimalResult("calculate year fraction", &fraction, err); err != nil {
		return nil, err
	}
	return &fraction, nil
}

func actualActualISDA(start, end Date) (*apd.Decimal, error) {
	var total apd.Decimal
	lastYear := end.utcMidnight().Year()
	for year := start.utcMidnight().Year(); start.Compare(end) < 0; year++ {
		segmentEnd := end
		if year < lastYear {
			nextJanuary := time.Date(year+1, time.January, 1, 0, 0, 0, 0, time.UTC)
			segmentEnd = Date{dayIndex: int32(nextJanuary.Unix() / secondsPerDay)}
		}
		denominator := 365
		if year%4 == 0 && (year%100 != 0 || year%400 == 0) {
			denominator = 366
		}
		fraction, err := dayCountFraction(start.DaysUntil(segmentEnd), denominator)
		if err != nil {
			return nil, err
		}
		_, err = workingContext.Add(&total, &total, fraction)
		if err := checkDecimalResult("sum ISDA year fractions", &total, err); err != nil {
			return nil, err
		}
		start = segmentEnd
	}
	return &total, nil
}
