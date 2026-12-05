package cli

import (
	"strings"

	"github.com/Mayur589/pricing-engine/src/bond"
)

// CalendarSet holds the validated calendars named by a v1 data file.
type CalendarSet struct {
	ID        string
	Calendars map[string]*bond.BusinessCalendar
}

type calendarFile struct {
	Version   int            `json:"schemaVersion"`
	ID        string         `json:"calendarSetId"`
	Calendars []calendarWire `json:"calendars"`
}

type calendarWire struct {
	ID           string     `json:"id"`
	ValidFrom    *jsonDate  `json:"validFrom"`
	ValidThrough *jsonDate  `json:"validThrough"`
	WeekendDays  []int      `json:"weekendDays"`
	Holidays     []jsonDate `json:"holidays"`
}

// DecodeCalendars decodes a v1 calendar file into the core calendar types.
func DecodeCalendars(data []byte) (CalendarSet, error) {
	const code = "INVALID_CALENDAR"
	var wire calendarFile
	if err := decodeDataset(data, &wire, code); err != nil {
		return CalendarSet{}, err
	}
	if err := checkVersion(wire.Version, code); err != nil {
		return CalendarSet{}, err
	}
	if err := checkID(wire.ID, code, "/calendarSetId"); err != nil {
		return CalendarSet{}, err
	}
	if wire.Calendars == nil {
		return CalendarSet{}, inputError(code, "/calendars", "calendars are required")
	}
	set := CalendarSet{ID: wire.ID, Calendars: make(map[string]*bond.BusinessCalendar, len(wire.Calendars))}
	for i, calendar := range wire.Calendars {
		path := indexPath("/calendars", i)
		if err := checkID(calendar.ID, code, path+"/id"); err != nil {
			return CalendarSet{}, err
		}
		if _, exists := set.Calendars[calendar.ID]; exists {
			return CalendarSet{}, inputError(code, path+"/id", "duplicate calendar ID %q", calendar.ID)
		}
		if calendar.ValidFrom == nil || calendar.ValidThrough == nil || calendar.WeekendDays == nil || calendar.Holidays == nil {
			return CalendarSet{}, inputError(code, path, "validFrom, validThrough, weekendDays, and holidays are required")
		}
		holidays := make([]bond.Date, len(calendar.Holidays))
		for j, day := range calendar.Holidays {
			holidays[j] = day.Date
		}
		parsed, err := bond.NewBusinessCalendar(calendar.ValidFrom.Date, calendar.ValidThrough.Date, calendar.WeekendDays, holidays)
		if err != nil {
			return CalendarSet{}, inputError(code, path, "%s", strings.TrimPrefix(err.Error(), code+": "))
		}
		set.Calendars[calendar.ID] = parsed
	}
	return set, nil
}
