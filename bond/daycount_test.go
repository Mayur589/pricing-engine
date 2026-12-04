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
