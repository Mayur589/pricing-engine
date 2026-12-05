package bond

import "testing"

func TestParseDate(t *testing.T) {
	for _, input := range []string{"1900-01-01", "2000-02-29", "2024-02-29", "2199-12-31"} {
		date, err := ParseDate(input)
		if err != nil || date.String() != input {
			t.Errorf("ParseDate(%q) = (%s, %v), want the input date", input, date, err)
		}
	}

	for _, input := range []string{
		"", "2025-02-29", "1900-02-29", "2025-04-31", "1899-12-31", "2200-01-01",
		"2025-1-02", "2025-01-2", "2025-01-02Z", "2025-01-02T00:00:00Z", "2025-01-02 ",
	} {
		if _, err := ParseDate(input); err == nil {
			t.Errorf("ParseDate(%q) succeeded, want an error", input)
		}
	}
}

func TestDateDaysUntilAndCompare(t *testing.T) {
	for _, tc := range []struct {
		start, end  string
		days, order int
	}{
		{"2024-02-28", "2024-03-01", 2, -1},
		{"2024-03-01", "2024-02-28", -2, 1},
		{"2024-02-29", "2024-02-29", 0, 0},
		{"2024-03-09", "2024-03-11", 2, -1}, // US daylight-saving transition.
		{"1969-12-31", "1970-01-01", 1, -1},
	} {
		t.Run(tc.start+"/"+tc.end, func(t *testing.T) {
			start, err := ParseDate(tc.start)
			if err != nil {
				t.Fatal(err)
			}
			end, err := ParseDate(tc.end)
			if err != nil {
				t.Fatal(err)
			}
			if got := start.DaysUntil(end); got != tc.days {
				t.Errorf("DaysUntil = %d, want %d", got, tc.days)
			}
			if got := start.Compare(end); got != tc.order {
				t.Errorf("Compare = %d, want %d", got, tc.order)
			}
		})
	}
}
