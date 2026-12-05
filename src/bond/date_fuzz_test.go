package bond

import (
	"testing"
	"time"
)

func FuzzParseDate(f *testing.F) {
	for _, seed := range []string{
		"1900-01-01", "1900-02-29", "1969-12-31", "1970-01-01", "2000-02-29",
		"2025-01-2", "2199-12-31", "2200-01-01", "2025-01-02T00:00:00Z", "",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) {
		parsed, parseErr := time.Parse(time.DateOnly, input)
		valid := parseErr == nil && parsed.Year() >= 1900 && parsed.Year() <= 2199 && parsed.Format(time.DateOnly) == input
		result, err := ParseDate(input)
		if (err == nil) != valid {
			t.Fatalf("ParseDate(%q) = %v, expected valid=%t", input, err, valid)
		}
		if valid && (result.String() != input || (Date{}).DaysUntil(result) != int(parsed.Unix()/86_400)) {
			t.Errorf("ParseDate(%q) gave %s, %d days from the epoch", input, result, (Date{}).DaysUntil(result))
		}
	})
}
