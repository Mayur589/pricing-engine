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
	ActActICMA DayCount = "ACT_ACT_ICMA"
)

// YearFraction measures the interval from start (inclusive) to end (exclusive)
// using the supplied day-count convention. Use CouponPeriod.YearFraction for
// ACT_ACT_ICMA, which needs schedule context.
func YearFraction(convention DayCount, start, end Date) (*apd.Decimal, error) {
	var denominator int
	switch convention {
	case Act365F:
		denominator = 365
	case Act360:
		denominator = 360
	case ActActISDA:
		// Each calendar year supplies its own denominator.
	case ActActICMA:
		return nil, fmt.Errorf("ACT_ACT_ICMA requires coupon period context")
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

// YearFraction measures an accrual span within the coupon period. For ICMA it
// uses the period's nominal reference intervals and coupon frequency.
func (p CouponPeriod) YearFraction(convention DayCount, start, end Date) (*apd.Decimal, error) {
	if convention != ActActICMA {
		return YearFraction(convention, start, end)
	}
	if start.Compare(end) > 0 {
		return nil, fmt.Errorf("day-count end %s is before start %s", end, start)
	}
	if start == end {
		return apd.New(0, 0), nil
	}
	if start.Compare(p.Start) < 0 || end.Compare(p.End) > 0 {
		return nil, fmt.Errorf("ICMA accrual span must be within the coupon period")
	}
	if !validCouponFrequency(p.FrequencyMonths) {
		return nil, fmt.Errorf("unsupported ICMA coupon frequency of %d months", p.FrequencyMonths)
	}
	references := p.ReferencePeriods
	if len(references) == 0 || references[0].Start.Compare(start) > 0 || references[len(references)-1].End.Compare(end) < 0 {
		return nil, fmt.Errorf("ICMA reference periods must cover the accrual span")
	}
	return actualActualICMA(start, end, references, 12/p.FrequencyMonths)
}

func actualActualICMA(start, end Date, references []DateInterval, periodsPerYear int) (*apd.Decimal, error) {
	var total apd.Decimal
	for i, reference := range references {
		referenceDays := reference.Start.DaysUntil(reference.End)
		if referenceDays <= 0 || (i > 0 && references[i-1].End != reference.Start) {
			return nil, fmt.Errorf("ICMA reference periods must be positive and contiguous in date order")
		}
		overlapStart, overlapEnd := start, end
		if reference.Start.Compare(start) > 0 {
			overlapStart = reference.Start
		}
		if reference.End.Compare(end) < 0 {
			overlapEnd = reference.End
		}
		if days := overlapStart.DaysUntil(overlapEnd); days > 0 {
			fraction, err := dayCountFraction(days, referenceDays*periodsPerYear)
			if err != nil {
				return nil, err
			}
			_, err = workingContext.Add(&total, &total, fraction)
			if err := checkDecimalResult("sum ICMA year fractions", &total, err); err != nil {
				return nil, err
			}
		}
	}
	return &total, nil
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
