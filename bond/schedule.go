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
	ReferencePeriods []DateInterval
	paymentDate      *Date
	detachmentDate   *Date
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
	if accrualStart.Compare(maturity) >= 0 {
		return nil, fmt.Errorf("accrual start %s must be before maturity %s", accrualStart, maturity)
	}
	switch frequencyMonths {
	case 1, 2, 3, 4, 6, 12:
	default:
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

	start, anchor := accrualStart.utcMidnight(), maturity.utcMidnight()
	if rolledMonth(anchor, 0, roll) != maturity {
		return nil, fmt.Errorf("maturity %s is off the coupon grid", maturity)
	}
	anniversaryRoll := ScheduleRoll{Convention: DayOfMonth, Day: start.Day()}
	if maturity.Compare(rolledMonth(start, 100*12, anniversaryRoll)) > 0 {
		return nil, fmt.Errorf("coupon schedule exceeds 100 calendar years")
	}
	months := (anchor.Year()-start.Year())*12 + int(anchor.Month()-start.Month())
	if months%frequencyMonths != 0 || rolledMonth(anchor, -months, roll) != accrualStart {
		return nil, fmt.Errorf("accrual start %s is off the coupon grid", accrualStart)
	}

	periods := make([]CouponPeriod, months/frequencyMonths)
	end := maturity
	for i := len(periods) - 1; i >= 0; i-- {
		boundary := rolledMonth(anchor, (i-len(periods))*frequencyMonths, roll)
		interval := DateInterval{Start: boundary, End: end}
		periods[i] = CouponPeriod{Index: i, DateInterval: interval, ReferencePeriods: []DateInterval{interval}}
		end = boundary
	}
	return periods, nil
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
