package bond

import (
	"fmt"
	"time"

	"github.com/cockroachdb/apd/v3"
)

// DayCount identifies the convention used to measure an accrual period.
type DayCount string

const (
	Act365F        DayCount = "ACT_365F"
	Act360         DayCount = "ACT_360"
	ActActISDA     DayCount = "ACT_ACT_ISDA"
	ActActICMA     DayCount = "ACT_ACT_ICMA"
	ThirtyU360     DayCount = "THIRTY_U_360"
	ThirtyE360     DayCount = "THIRTY_E_360"
	ThirtyE360ISDA DayCount = "THIRTY_E_360_ISDA"
)

// YearFraction measures the interval from start (inclusive) to end (exclusive)
// using the supplied day-count convention. Use CouponPeriod.YearFraction for
// conventions that need schedule context.
func YearFraction(convention DayCount, start, end Date) (*apd.Decimal, error) {
	var denominator int
	switch convention {
	case Act365F:
		denominator = 365
	case Act360:
		denominator = 360
	case ActActISDA, ThirtyE360:
		// These conventions calculate their own numerators and denominators.
	case ActActICMA, ThirtyU360, ThirtyE360ISDA:
		return nil, fmt.Errorf("%s requires coupon period context", convention)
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
	switch convention {
	case ActActISDA:
		return actualActualISDA(start, end)
	case ThirtyE360:
		a, b := start.utcMidnight(), end.utcMidnight()
		return thirty360Fraction(a, b, min(a.Day(), 30), min(b.Day(), 30))
	default:
		return dayCountFraction(days, denominator)
	}
}

// YearFraction measures an accrual span using the coupon's schedule context
// when required by the convention.
func (p CouponPeriod) YearFraction(convention DayCount, start, end Date) (*apd.Decimal, error) {
	switch convention {
	case ActActICMA, ThirtyU360, ThirtyE360ISDA:
	default:
		return YearFraction(convention, start, end)
	}
	if start.Compare(end) > 0 {
		return nil, fmt.Errorf("day-count end %s is before start %s", end, start)
	}
	if start == end {
		return apd.New(0, 0), nil
	}
	if start.Compare(p.Start) < 0 || end.Compare(p.End) > 0 {
		return nil, fmt.Errorf("%s accrual span must be within the coupon period", convention)
	}
	switch convention {
	case ThirtyU360:
		if p.rollConvention != EndOfMonth && p.rollConvention != DayOfMonth {
			return nil, fmt.Errorf("THIRTY_U_360 requires a coupon roll convention")
		}
		return thirtyU360(start.utcMidnight(), end.utcMidnight(), p.rollConvention == EndOfMonth)
	case ThirtyE360ISDA:
		if p.contractualMaturity == nil || p.contractualMaturity.Compare(p.End) < 0 {
			return nil, fmt.Errorf("THIRTY_E_360_ISDA requires contractual maturity on or after the coupon end")
		}
		return thirtyE360ISDA(start.utcMidnight(), end.utcMidnight(), end == *p.contractualMaturity)
	default:
		return p.actualActualICMA(start, end)
	}
}

func (p CouponPeriod) actualActualICMA(start, end Date) (*apd.Decimal, error) {
	if !validCouponFrequency(p.FrequencyMonths) {
		return nil, fmt.Errorf("unsupported ICMA coupon frequency of %d months", p.FrequencyMonths)
	}
	references := p.ReferencePeriods
	if len(references) == 0 || references[0].Start.Compare(start) > 0 || references[len(references)-1].End.Compare(end) < 0 {
		return nil, fmt.Errorf("ICMA reference periods must cover the accrual span")
	}
	return actualActualICMA(start, end, references, 12/p.FrequencyMonths)
}

func thirtyU360(start, end time.Time, endOfMonthRoll bool) (*apd.Decimal, error) {
	startDay, endDay := start.Day(), end.Day()
	if endOfMonthRoll && start.Month() == time.February && isMonthEnd(start) {
		if end.Month() == time.February && isMonthEnd(end) {
			endDay = 30
		}
		startDay = 30
	}
	if endDay == 31 && startDay >= 30 {
		endDay = 30
	}
	return thirty360Fraction(start, end, min(startDay, 30), endDay)
}

func thirtyE360ISDA(start, end time.Time, endsAtMaturity bool) (*apd.Decimal, error) {
	startDay, endDay := start.Day(), end.Day()
	if isMonthEnd(start) {
		startDay = 30
	}
	if isMonthEnd(end) && !(endsAtMaturity && end.Month() == time.February) {
		endDay = 30
	}
	return thirty360Fraction(start, end, startDay, endDay)
}

func isMonthEnd(date time.Time) bool {
	return date.AddDate(0, 0, 1).Day() == 1
}

func thirty360Fraction(start, end time.Time, startDay, endDay int) (*apd.Decimal, error) {
	days := 360*(end.Year()-start.Year()) + 30*int(end.Month()-start.Month()) + endDay - startDay
	return dayCountFraction(days, 360)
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
