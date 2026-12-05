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

func TestGenerateScheduleStubs(t *testing.T) {
	for _, tc := range []struct {
		name               string
		stub               StubConvention
		frequency          int
		boundaries         []string
		referenceDates     []string
		referencesByPeriod []int
	}{
		{
			name: "long first fixture", stub: LongFirst, frequency: 6,
			boundaries:         []string{"2023-06-30", "2024-02-29", "2024-08-31", "2025-02-28"},
			referenceDates:     []string{"2023-02-28", "2023-08-31", "2024-02-29", "2024-08-31", "2025-02-28"},
			referencesByPeriod: []int{2, 1, 1},
		},
		{
			name: "short first sole coupon", stub: ShortFirst, frequency: 6,
			boundaries:         []string{"2024-01-15", "2024-02-29"},
			referenceDates:     []string{"2023-08-31", "2024-02-29"},
			referencesByPeriod: []int{1},
		},
		{
			name: "short last", stub: ShortLast, frequency: 6,
			boundaries:         []string{"2023-08-31", "2024-02-29", "2024-06-30"},
			referenceDates:     []string{"2023-08-31", "2024-02-29", "2024-08-31"},
			referencesByPeriod: []int{1, 1},
		},
		{
			name: "long last", stub: LongLast, frequency: 6,
			boundaries:         []string{"2023-02-28", "2023-08-31", "2024-06-30"},
			referenceDates:     []string{"2023-02-28", "2023-08-31", "2024-02-29", "2024-08-31"},
			referencesByPeriod: []int{1, 2},
		},
		{
			name: "explicit long stubs at both ends", stub: ExplicitStub, frequency: 3,
			boundaries:         []string{"2023-11-15", "2024-03-31", "2024-06-30", "2024-09-30", "2025-02-15"},
			referenceDates:     []string{"2023-09-30", "2023-12-31", "2024-03-31", "2024-06-30", "2024-09-30", "2024-12-31", "2025-03-31"},
			referencesByPeriod: []int{2, 1, 1, 2},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := parseScheduleTestDate(t, tc.boundaries[0])
			maturity := parseScheduleTestDate(t, tc.boundaries[len(tc.boundaries)-1])
			stub := StubTerms{Convention: tc.stub}
			if tc.stub == ExplicitStub {
				first := parseScheduleTestDate(t, tc.boundaries[1])
				last := parseScheduleTestDate(t, tc.boundaries[len(tc.boundaries)-2])
				stub.FirstRegularStart, stub.LastRegularEnd = &first, &last
			}
			periods, err := GenerateSchedule(start, maturity, tc.frequency, ScheduleRoll{Convention: EndOfMonth}, stub)
			if err != nil {
				t.Fatal(err)
			}
			if len(periods) != len(tc.boundaries)-1 {
				t.Fatalf("got %d periods, want %d", len(periods), len(tc.boundaries)-1)
			}
			referenceIndex := 0
			for i, period := range periods {
				if period.Index != i || period.Start.String() != tc.boundaries[i] || period.End.String() != tc.boundaries[i+1] {
					t.Errorf("period %d = %+v, want %s to %s", i, period, tc.boundaries[i], tc.boundaries[i+1])
				}
				if len(period.ReferencePeriods) != tc.referencesByPeriod[i] {
					t.Fatalf("period %d has %d references, want %d", i, len(period.ReferencePeriods), tc.referencesByPeriod[i])
				}
				for _, reference := range period.ReferencePeriods {
					left, right := tc.referenceDates[referenceIndex], tc.referenceDates[referenceIndex+1]
					if reference.Start.String() != left || reference.End.String() != right {
						t.Errorf("period %d reference = %+v, want %s to %s", i, reference, left, right)
					}
					referenceIndex++
				}
			}
		})
	}
}

func TestGenerateScheduleRejectsInvalidStubs(t *testing.T) {
	first := parseScheduleTestDate(t, "2024-06-30")
	offGrid := parseScheduleTestDate(t, "2024-11-30")
	for _, tc := range []struct {
		name       string
		start, end string
		stub       StubTerms
	}{
		{"exact fit first", "2024-02-29", "2024-08-31", StubTerms{Convention: ShortFirst}},
		{"exact fit last", "2024-02-29", "2024-08-31", StubTerms{Convention: ShortLast}},
		{"long first without regular period", "2024-06-15", "2024-08-31", StubTerms{Convention: LongFirst}},
		{"long last without regular period", "2024-02-29", "2024-06-15", StubTerms{Convention: LongLast}},
		{"explicit missing boundary", "2024-05-15", "2025-01-15", StubTerms{Convention: ExplicitStub, FirstRegularStart: &first}},
		{"explicit off-grid end", "2024-05-15", "2025-01-15", StubTerms{Convention: ExplicitStub, FirstRegularStart: &first, LastRegularEnd: &offGrid}},
		{"reference starts before supported dates", "1900-01-15", "1900-02-28", StubTerms{Convention: ShortFirst}},
		{"reference ends after supported dates", "2199-08-31", "2199-10-15", StubTerms{Convention: ShortLast}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start, end := parseScheduleTestDate(t, tc.start), parseScheduleTestDate(t, tc.end)
			if _, err := GenerateSchedule(start, end, 6, ScheduleRoll{Convention: EndOfMonth}, tc.stub); err == nil {
				t.Error("GenerateSchedule succeeded, want an error")
			}
		})
	}
}

func TestGenerateScheduleReferencePeriodLimit(t *testing.T) {
	start := parseScheduleTestDate(t, "2000-01-15")
	maturity := parseScheduleTestDate(t, "2100-01-15")
	periods, err := RegularSchedule(start, maturity, 1, ScheduleRoll{Convention: DayOfMonth, Day: 15})
	if err != nil || len(periods) != 1200 {
		t.Fatalf("100-year monthly schedule = %d periods, %v, want 1200 periods", len(periods), err)
	}

	first := parseScheduleTestDate(t, "2000-02-01")
	last := parseScheduleTestDate(t, "2100-01-01")
	stub := StubTerms{Convention: ExplicitStub, FirstRegularStart: &first, LastRegularEnd: &last}
	if _, err := GenerateSchedule(start, maturity, 1, ScheduleRoll{Convention: DayOfMonth, Day: 1}, stub); err == nil {
		t.Error("schedule with 1201 reference periods succeeded")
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
