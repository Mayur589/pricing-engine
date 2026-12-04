package bond

import "testing"

func TestRegularSchedule(t *testing.T) {
	for _, tc := range []struct {
		name       string
		frequency  int
		roll       ScheduleRoll
		boundaries []string
	}{
		{"annual", 12, ScheduleRoll{Convention: DayOfMonth, Day: 2}, []string{"2025-01-02", "2026-01-02", "2027-01-02"}},
		{"day 31", 1, ScheduleRoll{Convention: DayOfMonth, Day: 31}, []string{"2025-01-31", "2025-02-28", "2025-03-31", "2025-04-30"}},
		{"EOM", 1, ScheduleRoll{Convention: EndOfMonth}, []string{"2024-01-31", "2024-02-29", "2024-03-31"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			boundaries := make([]Date, len(tc.boundaries))
			for i, input := range tc.boundaries {
				boundaries[i] = parseScheduleTestDate(t, input)
			}
			periods, err := RegularSchedule(boundaries[0], boundaries[len(boundaries)-1], tc.frequency, tc.roll)
			if err != nil {
				t.Fatal(err)
			}
			if len(periods) != len(boundaries)-1 {
				t.Fatalf("got %d periods, want %d", len(periods), len(boundaries)-1)
			}
			for i, period := range periods {
				want := DateInterval{Start: boundaries[i], End: boundaries[i+1]}
				if period.Index != i || period.DateInterval != want {
					t.Errorf("period %d = %+v, want interval %+v with index %d", i, period, want, i)
				}
				if len(period.ReferencePeriods) != 1 || period.ReferencePeriods[0] != want {
					t.Errorf("period %d reference periods = %v, want [%v]", i, period.ReferencePeriods, want)
				}
			}
		})
	}
}

func TestRegularScheduleRejectsInvalidTerms(t *testing.T) {
	day2 := ScheduleRoll{Convention: DayOfMonth, Day: 2}
	for _, tc := range []struct {
		name       string
		start, end string
		frequency  int
		roll       ScheduleRoll
	}{
		{"start day off grid", "2025-01-03", "2027-01-02", 12, day2},
		{"start month off grid", "2025-02-02", "2027-01-02", 12, day2},
		{"maturity off grid", "2025-01-02", "2027-01-03", 12, day2},
		{"equal dates", "2025-01-02", "2025-01-02", 12, day2},
		{"reversed dates", "2027-01-02", "2025-01-02", 12, day2},
		{"unsupported frequency", "2025-01-02", "2027-01-02", 5, day2},
		{"invalid roll day", "2025-01-02", "2027-01-02", 12, ScheduleRoll{Convention: DayOfMonth, Day: 32}},
		{"tenor above 100 years", "2000-01-02", "2100-02-02", 1, day2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start, end := parseScheduleTestDate(t, tc.start), parseScheduleTestDate(t, tc.end)
			if _, err := RegularSchedule(start, end, tc.frequency, tc.roll); err == nil {
				t.Error("RegularSchedule succeeded, want an error")
			}
		})
	}
}

func parseScheduleTestDate(t *testing.T, input string) Date {
	t.Helper()
	date, err := ParseDate(input)
	if err != nil {
		t.Fatal(err)
	}
	return date
}
