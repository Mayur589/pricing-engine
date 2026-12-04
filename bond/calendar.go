package bond

import "fmt"

// BusinessDayConvention specifies how to roll a date that is not a business day.
type BusinessDayConvention string

const (
	Unadjusted        BusinessDayConvention = "UNADJUSTED"
	Following         BusinessDayConvention = "FOLLOWING"
	ModifiedFollowing BusinessDayConvention = "MODIFIED_FOLLOWING"
	Preceding         BusinessDayConvention = "PRECEDING"
	ModifiedPreceding BusinessDayConvention = "MODIFIED_PRECEDING"
)

// BusinessCalendar holds weekend and holiday rules over an inclusive date range.
// Construct a calendar with NewBusinessCalendar.
type BusinessCalendar struct {
	validFrom, validThrough Date
	weekends                [8]bool // ISO weekdays are numbered 1 (Monday) through 7 (Sunday).
	holidays                map[Date]struct{}
}

// NewBusinessCalendar validates and copies the supplied weekend and holiday rules.
func NewBusinessCalendar(validFrom, validThrough Date, weekendDays []int, holidays []Date) (*BusinessCalendar, error) {
	if validFrom.Compare(validThrough) > 0 {
		return nil, fmt.Errorf("INVALID_CALENDAR: calendar start is after its end")
	}
	calendar := &BusinessCalendar{validFrom: validFrom, validThrough: validThrough, holidays: make(map[Date]struct{}, len(holidays))}
	for _, day := range weekendDays {
		if day < 1 || day > 7 || calendar.weekends[day] {
			return nil, fmt.Errorf("INVALID_CALENDAR: invalid or duplicate ISO weekend day %d", day)
		}
		calendar.weekends[day] = true
	}
	if len(weekendDays) == 7 {
		return nil, fmt.Errorf("INVALID_CALENDAR: at least one weekday must be a working day")
	}
	for _, date := range holidays {
		if date.Compare(validFrom) < 0 || date.Compare(validThrough) > 0 {
			return nil, fmt.Errorf("INVALID_CALENDAR: holiday %s is outside calendar coverage", date)
		}
		if _, exists := calendar.holidays[date]; exists {
			return nil, fmt.Errorf("INVALID_CALENDAR: duplicate holiday %s", date)
		}
		calendar.holidays[date] = struct{}{}
	}
	return calendar, nil
}

func (c *BusinessCalendar) checkCoverage(date Date) error {
	if c == nil || c.holidays == nil {
		return fmt.Errorf("INVALID_CALENDAR: a business calendar is required")
	}
	if date.Compare(c.validFrom) < 0 || date.Compare(c.validThrough) > 0 {
		return fmt.Errorf("CALENDAR_OUT_OF_RANGE: %s is outside calendar coverage", date)
	}
	return nil
}

// IsBusinessDay reports whether a covered date is neither a weekend nor a holiday.
func (c *BusinessCalendar) IsBusinessDay(date Date) (bool, error) {
	if err := c.checkCoverage(date); err != nil {
		return false, err
	}
	weekday := (int(date.utcMidnight().Weekday())+6)%7 + 1
	_, holiday := c.holidays[date]
	return !c.weekends[weekday] && !holiday, nil
}

// Adjust applies a convention to a date within calendar coverage.
func (c *BusinessCalendar) Adjust(date Date, convention BusinessDayConvention) (Date, error) {
	var step int32
	switch convention {
	case Unadjusted:
		if err := c.checkCoverage(date); err != nil {
			return Date{}, err
		}
		return date, nil
	case Following, ModifiedFollowing:
		step = 1
	case Preceding, ModifiedPreceding:
		step = -1
	default:
		return Date{}, fmt.Errorf("unsupported business-day convention %q", convention)
	}
	adjusted, err := c.findBusinessDay(date, step)
	if err != nil {
		return Date{}, err
	}
	if convention == ModifiedFollowing || convention == ModifiedPreceding {
		original, rolled := date.utcMidnight(), adjusted.utcMidnight()
		if original.Year() != rolled.Year() || original.Month() != rolled.Month() {
			return c.findBusinessDay(date, -step)
		}
	}
	return adjusted, nil
}

func (c *BusinessCalendar) findBusinessDay(date Date, step int32) (Date, error) {
	for {
		working, err := c.IsBusinessDay(date)
		if err != nil {
			return Date{}, err
		}
		if working {
			return date, nil
		}
		date.dayIndex += step
	}
}

// countBusinessDays starts strictly after or before the anchor according to step.
func (c *BusinessCalendar) countBusinessDays(date Date, count int, step int32) (Date, error) {
	for range count {
		date.dayIndex += step
		businessDay, err := c.findBusinessDay(date, step)
		if err != nil {
			return Date{}, err
		}
		date = businessDay
	}
	return date, nil
}
