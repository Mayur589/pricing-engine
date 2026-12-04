package bond

import (
	"fmt"
	"slices"
	"time"
)

// RollConvention determines which day of a month belongs to the coupon grid.
type RollConvention string

const (
	EndOfMonth RollConvention = "EOM"
	DayOfMonth RollConvention = "DAY_OF_MONTH"
)

// ScheduleRoll selects a roll convention. Day is required for DayOfMonth and
// must be zero for EndOfMonth.
type ScheduleRoll struct {
	Convention RollConvention
	Day        int
}

// StubConvention determines how the schedule handles irregular coupon periods.
type StubConvention string

const (
	NoStub       StubConvention = "NONE"
	ShortFirst   StubConvention = "SHORT_FIRST"
	LongFirst    StubConvention = "LONG_FIRST"
	ShortLast    StubConvention = "SHORT_LAST"
	LongLast     StubConvention = "LONG_LAST"
	ExplicitStub StubConvention = "EXPLICIT"
)

// StubTerms selects the stub convention. ExplicitStub requires both regular boundaries.
type StubTerms struct {
	Convention        StubConvention
	FirstRegularStart *Date
	LastRegularEnd    *Date
}

// DateInterval is an unadjusted interval from Start (inclusive) to End (exclusive).
type DateInterval struct {
	Start Date
	End   Date
}

// CouponPeriod contains the unadjusted dates and the nominal grid intervals
// used to measure coupon accrual. Index is zero-based in chronological order.
type CouponPeriod struct {
	Index int
	DateInterval
	FrequencyMonths     int
	ReferencePeriods    []DateInterval
	rollConvention      RollConvention
	contractualMaturity *Date
	paymentDate         *Date
	detachmentDate      *Date
}

// PaymentDate returns the adjusted date when available, otherwise the period end.
func (p CouponPeriod) PaymentDate() Date {
	if p.paymentDate != nil {
		return *p.paymentDate
	}
	return p.End
}

// DetachmentDate is the first settlement date on which a buyer loses entitlement
// to the coupon. With a zero ex-coupon lag, it equals the payment date.
func (p CouponPeriod) DetachmentDate() Date {
	if p.detachmentDate != nil {
		return *p.detachmentDate
	}
	return p.PaymentDate()
}

// ExCouponTerms specifies the detachment lag and an optional separate calendar.
// A nil Calendar uses the payment calendar.
type ExCouponTerms struct {
	BusinessDays int
	Calendar     *BusinessCalendar
}

// AdjustPaymentDates returns periods with payment dates rolled on the payment
// calendar. Accrual and reference intervals retain their original dates.
func AdjustPaymentDates(periods []CouponPeriod, calendar *BusinessCalendar, convention BusinessDayConvention) ([]CouponPeriod, error) {
	return AdjustPaymentDatesWithExCoupon(periods, calendar, convention, ExCouponTerms{})
}

// AdjustPaymentDatesWithExCoupon rolls payment dates and counts the ex-coupon
// lag backward from each payment date.
func AdjustPaymentDatesWithExCoupon(periods []CouponPeriod, calendar *BusinessCalendar, convention BusinessDayConvention, exCoupon ExCouponTerms) ([]CouponPeriod, error) {
	if exCoupon.BusinessDays < 0 || exCoupon.BusinessDays > 31 {
		return nil, fmt.Errorf("INVALID_SCHEDULE: ex-coupon lag must be between 0 and 31 business days")
	}
	if exCoupon.Calendar == nil {
		exCoupon.Calendar = calendar
	}
	adjusted := make([]CouponPeriod, len(periods))
	for i, period := range periods {
		paymentDate, err := calendar.Adjust(period.End, convention)
		if err != nil {
			return nil, fmt.Errorf("coupon period %d: %w", period.Index, err)
		}
		if paymentDate.Compare(period.Start) <= 0 {
			return nil, fmt.Errorf("INVALID_SCHEDULE: payment date %s must be after accrual start %s", paymentDate, period.Start)
		}
		period.paymentDate = &paymentDate
		detachmentDate, err := exCoupon.Calendar.countBusinessDays(paymentDate, exCoupon.BusinessDays, -1)
		if err != nil {
			return nil, fmt.Errorf("coupon period %d detachment date: %w", period.Index, err)
		}
		period.detachmentDate = &detachmentDate
		period.ReferencePeriods = slices.Clone(period.ReferencePeriods)
		adjusted[i] = period
	}
	if len(adjusted) > 0 {
		finalPayment := adjusted[len(adjusted)-1].PaymentDate()
		for _, period := range adjusted[:len(adjusted)-1] {
			if period.PaymentDate().Compare(finalPayment) > 0 {
				return nil, fmt.Errorf("INVALID_SCHEDULE: final payment %s is earlier than coupon payment %s", finalPayment, period.PaymentDate())
			}
		}
	}
	return adjusted, nil
}

// RegularSchedule builds a NONE schedule from a maturity-anchored month grid.
// Both accrual start and maturity must lie on that grid.
func RegularSchedule(accrualStart, maturity Date, frequencyMonths int, roll ScheduleRoll) ([]CouponPeriod, error) {
	return GenerateSchedule(accrualStart, maturity, frequencyMonths, roll, StubTerms{Convention: NoStub})
}

// GenerateSchedule builds unadjusted coupon periods and preserves the nominal
// grid intervals that intersect each period.
func GenerateSchedule(accrualStart, maturity Date, frequencyMonths int, roll ScheduleRoll, stub StubTerms) ([]CouponPeriod, error) {
	if accrualStart.Compare(maturity) >= 0 {
		return nil, fmt.Errorf("accrual start %s must be before maturity %s", accrualStart, maturity)
	}
	if !validCouponFrequency(frequencyMonths) {
		return nil, fmt.Errorf("unsupported coupon frequency of %d months", frequencyMonths)
	}
	switch roll.Convention {
	case EndOfMonth:
		if roll.Day != 0 {
			return nil, fmt.Errorf("EOM roll does not take a day")
		}
	case DayOfMonth:
		if roll.Day < 1 || roll.Day > 31 {
			return nil, fmt.Errorf("day-of-month roll must be between 1 and 31")
		}
	default:
		return nil, fmt.Errorf("unsupported schedule roll %q", roll.Convention)
	}
	start := accrualStart.utcMidnight()
	anniversaryRoll := ScheduleRoll{Convention: DayOfMonth, Day: start.Day()}
	if maturity.Compare(rolledMonth(start, 100*12, anniversaryRoll)) > 0 {
		return nil, fmt.Errorf("coupon schedule exceeds 100 calendar years")
	}

	anchor, err := scheduleAnchor(accrualStart, maturity, stub)
	if err != nil {
		return nil, err
	}
	grid := couponGrid{anchor: anchor.utcMidnight(), frequencyMonths: frequencyMonths, roll: roll}
	if grid.at(0) != anchor {
		return nil, fmt.Errorf("schedule anchor %s is off the coupon grid", anchor)
	}
	if stub.Convention == ExplicitStub && !grid.contains(*stub.LastRegularEnd) {
		return nil, fmt.Errorf("last regular end %s is off the coupon grid", *stub.LastRegularEnd)
	}
	references, err := grid.intervals(accrualStart, maturity)
	if err != nil {
		return nil, err
	}
	firstBoundary, lastBoundary, err := internalCouponBounds(accrualStart, maturity, references, stub)
	if err != nil {
		return nil, err
	}

	periods := make([]CouponPeriod, 0, len(references))
	periodStart, firstReference := accrualStart, 0
	for i, reference := range references {
		end := reference.End
		if i == len(references)-1 {
			end = maturity
		} else if end.Compare(firstBoundary) < 0 || end.Compare(lastBoundary) > 0 {
			continue
		}
		periods = append(periods, CouponPeriod{
			Index:               len(periods),
			DateInterval:        DateInterval{Start: periodStart, End: end},
			FrequencyMonths:     frequencyMonths,
			ReferencePeriods:    references[firstReference : i+1 : i+1],
			rollConvention:      roll.Convention,
			contractualMaturity: &maturity,
		})
		periodStart, firstReference = end, i+1
	}
	return periods, nil
}

func validCouponFrequency(months int) bool {
	return months > 0 && 12%months == 0
}

func scheduleAnchor(start, maturity Date, stub StubTerms) (Date, error) {
	if stub.Convention != ExplicitStub && (stub.FirstRegularStart != nil || stub.LastRegularEnd != nil) {
		return Date{}, fmt.Errorf("regular boundaries require an EXPLICIT stub schedule")
	}
	switch stub.Convention {
	case NoStub, ShortFirst, LongFirst:
		return maturity, nil
	case ShortLast, LongLast:
		return start, nil
	case ExplicitStub:
		if stub.FirstRegularStart == nil || stub.LastRegularEnd == nil {
			return Date{}, fmt.Errorf("EXPLICIT stub schedule requires both regular boundaries")
		}
		first, last := *stub.FirstRegularStart, *stub.LastRegularEnd
		if start.Compare(first) > 0 || first.Compare(last) >= 0 || last.Compare(maturity) > 0 {
			return Date{}, fmt.Errorf("regular boundaries must form a positive interval inside the bond term")
		}
		return first, nil
	default:
		return Date{}, fmt.Errorf("unsupported stub convention %q", stub.Convention)
	}
}

// internalCouponBounds gives the inclusive range of grid dates that become
// coupon boundaries. Grid dates outside that range remain reference dates.
func internalCouponBounds(start, maturity Date, references []DateInterval, stub StubTerms) (Date, Date, error) {
	startOnGrid := references[0].Start == start
	maturityOnGrid := references[len(references)-1].End == maturity
	firstBoundary, lastBoundary := start, maturity
	switch stub.Convention {
	case NoStub:
		if !startOnGrid {
			return Date{}, Date{}, fmt.Errorf("accrual start %s is off the coupon grid", start)
		}
	case ShortFirst, LongFirst:
		if startOnGrid {
			return Date{}, Date{}, fmt.Errorf("stub %s requires a partial first coupon period", stub.Convention)
		}
		if stub.Convention == LongFirst {
			if len(references) < 2 {
				return Date{}, Date{}, fmt.Errorf("LONG_FIRST requires a full coupon period after the stub")
			}
			firstBoundary = references[1].End
		}
	case ShortLast, LongLast:
		if maturityOnGrid {
			return Date{}, Date{}, fmt.Errorf("stub %s requires a partial last coupon period", stub.Convention)
		}
		if stub.Convention == LongLast {
			if len(references) < 2 {
				return Date{}, Date{}, fmt.Errorf("LONG_LAST requires a full coupon period before the stub")
			}
			lastBoundary = references[len(references)-2].Start
		}
	case ExplicitStub:
		firstBoundary, lastBoundary = *stub.FirstRegularStart, *stub.LastRegularEnd
	}
	return firstBoundary, lastBoundary, nil
}

type couponGrid struct {
	anchor          time.Time
	frequencyMonths int
	roll            ScheduleRoll
}

func (g couponGrid) at(index int) Date {
	return rolledMonth(g.anchor, index*g.frequencyMonths, g.roll)
}

func (g couponGrid) monthOffset(date Date) int {
	target := date.utcMidnight()
	return (target.Year()-g.anchor.Year())*12 + int(target.Month()-g.anchor.Month())
}

func (g couponGrid) contains(date Date) bool {
	months := g.monthOffset(date)
	return months%g.frequencyMonths == 0 && g.at(months/g.frequencyMonths) == date
}

func (g couponGrid) intervals(start, end Date) ([]DateInterval, error) {
	// Month division locates a candidate grid point. Its roll day can put it
	// after start, including when division truncated a negative offset.
	index := g.monthOffset(start) / g.frequencyMonths
	left := g.at(index)
	if left.Compare(start) > 0 {
		index--
		left = g.at(index)
	}
	if left.utcMidnight().Year() < 1900 {
		return nil, fmt.Errorf("reference period start %s is outside the supported date range", left)
	}

	const maxReferencePeriods = 1200
	references := make([]DateInterval, 0, min(maxReferencePeriods, 1+g.monthOffset(end)/g.frequencyMonths-index))
	for left.Compare(end) < 0 {
		if len(references) == maxReferencePeriods {
			return nil, fmt.Errorf("coupon schedule exceeds %d reference periods", maxReferencePeriods)
		}
		index++
		right := g.at(index)
		references = append(references, DateInterval{Start: left, End: right})
		left = right
	}
	if left.utcMidnight().Year() > 2199 {
		return nil, fmt.Errorf("reference period end %s is outside the supported date range", left)
	}
	return references, nil
}

func rolledMonth(anchor time.Time, monthOffset int, roll ScheduleRoll) Date {
	// Day zero of the next month identifies the last day of the target month.
	last := time.Date(anchor.Year(), anchor.Month()+time.Month(monthOffset)+1, 0, 0, 0, 0, 0, time.UTC)
	day := last.Day()
	if roll.Convention == DayOfMonth {
		day = min(roll.Day, day)
	}
	date := time.Date(last.Year(), last.Month(), day, 0, 0, 0, 0, time.UTC)
	return Date{dayIndex: int32(date.Unix() / secondsPerDay)}
}
