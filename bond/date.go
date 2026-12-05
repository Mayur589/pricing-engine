package bond

import (
	"cmp"
	"fmt"
	"time"
)

const secondsPerDay = 86_400

// Date is a Gregorian calendar date from 1900-01-01 through 2199-12-31.
// Its zero value represents 1970-01-01.
type Date struct {
	dayIndex int32 // Calendar days since 1970-01-01.
}

// ParseDate parses a date in YYYY-MM-DD format within the supported range.
func ParseDate(input string) (Date, error) {
	parsed, err := time.Parse(time.DateOnly, input)
	if err != nil {
		return Date{}, fmt.Errorf("invalid date %q: %w", input, err)
	}
	if parsed.Year() < 1900 || parsed.Year() > 2199 {
		return Date{}, fmt.Errorf("date %q is outside 1900-01-01 through 2199-12-31", input)
	}
	return Date{dayIndex: int32(parsed.Unix() / secondsPerDay)}, nil
}

// Compare returns -1, 0, or 1 according to whether d is before, equal to, or after other.
func (d Date) Compare(other Date) int {
	return cmp.Compare(d.dayIndex, other.dayIndex)
}

// DaysUntil returns the signed number of calendar days from d to end.
func (d Date) DaysUntil(end Date) int {
	return int(end.dayIndex - d.dayIndex)
}

// String returns the date in YYYY-MM-DD format.
func (d Date) String() string {
	return d.utcMidnight().Format(time.DateOnly)
}

func (d Date) utcMidnight() time.Time {
	return time.Unix(int64(d.dayIndex)*secondsPerDay, 0).UTC()
}

func (d Date) exceedsYearsFrom(start Date, years int) bool {
	anchor := start.utcMidnight()
	year, month := anchor.Year()+years, anchor.Month()
	lastDay := time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
	anniversary := time.Date(year, month, min(anchor.Day(), lastDay), 0, 0, 0, 0, time.UTC)
	return d.utcMidnight().After(anniversary)
}
