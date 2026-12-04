package bond

import (
	"testing"

	"github.com/cockroachdb/apd/v3"
)

func TestYearFraction(t *testing.T) {
	start, err := ParseDate("2025-01-02")
	if err != nil {
		t.Fatal(err)
	}
	end, err := ParseDate("2025-04-02")
	if err != nil {
		t.Fatal(err)
	}
	if got := start.DaysUntil(end); got != 90 {
		t.Fatalf("date difference = %d, want 90", got)
	}

	for _, tc := range []struct {
		convention DayCount
		want       string
	}{
		{Act360, "0.25"},
		{Act365F, "0.246575342465753424657534246575342465753425"},
		{ActActISDA, "0.246575342465753424657534246575342465753425"},
	} {
		t.Run(string(tc.convention), func(t *testing.T) {
			fraction, err := YearFraction(tc.convention, start, end)
			if err != nil {
				t.Fatal(err)
			}
			want, _, err := apd.NewFromString(tc.want)
			if err != nil {
				t.Fatal(err)
			}
			if fraction.Cmp(want) != 0 {
				t.Errorf("year fraction = %s, want %s", fraction.Text('f'), tc.want)
			}

			zero, err := YearFraction(tc.convention, start, start)
			if err != nil || zero.Text('f') != "0" {
				t.Errorf("year fraction for equal dates = (%v, %v), want zero", zero, err)
			}
			if _, err := YearFraction(tc.convention, end, start); err == nil {
				t.Error("year fraction for reversed dates succeeded")
			}
		})
	}

	if _, err := YearFraction(DayCount("UNKNOWN"), start, end); err == nil {
		t.Error("year fraction for unknown convention succeeded")
	}
}

func TestYearFractionActualActualISDA(t *testing.T) {
	for _, tc := range []struct {
		name, start, end, want string
	}{
		{"enter leap year", "2023-12-31", "2024-01-02", "0.00547196646455573021932779399655662849015644"},
		{"leave leap year", "2024-12-31", "2025-01-02", "0.00547196646455573021932779399655662849015644"},
		{"include leap day", "2024-02-28", "2024-03-02", "0.00819672131147540983606557377049180327868852"},
		{"century divisible by 400", "2000-01-01", "2001-01-01", "1"},
		// The two 1/365 segments are rounded before they are added.
		{"non-leap century", "2099-12-31", "2100-01-02", "0.00547945205479452054794520547945205479452054"},
		{"two complete years", "2023-01-01", "2025-01-01", "2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start, end := parseScheduleTestDate(t, tc.start), parseScheduleTestDate(t, tc.end)
			got, err := YearFraction(ActActISDA, start, end)
			if err != nil {
				t.Fatal(err)
			}
			want, _, err := apd.NewFromString(tc.want)
			if err != nil {
				t.Fatal(err)
			}
			if got.Cmp(want) != 0 {
				t.Errorf("year fraction = %s, want %s", got.Text('f'), tc.want)
			}
		})
	}
}
