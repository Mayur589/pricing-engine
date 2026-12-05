package bond

import (
	"strings"
	"testing"
)

func TestResolveSettlement(t *testing.T) {
	friday := parseScheduleTestDate(t, "2025-01-03")
	saturday := parseScheduleTestDate(t, "2025-01-04")
	monday := parseScheduleTestDate(t, "2025-01-06")
	tuesday := parseScheduleTestDate(t, "2025-01-07")
	calendar := weekdayTestCalendar(t, "2025-01-01", "2025-01-10", monday)
	for _, tc := range []struct {
		name  string
		input SettlementInput
		lag   int
		want  string
	}{
		{"skip weekend and holiday", SettlementInput{TradeDate: &friday}, 2, "2025-01-08"},
		{"zero lag rolls trade date", SettlementInput{TradeDate: &saturday}, 0, "2025-01-07"},
		{"positive lag starts after rolled trade date", SettlementInput{TradeDate: &saturday}, 2, "2025-01-09"},
		{"explicit settlement", SettlementInput{SettlementDate: &tuesday}, 2, "2025-01-07"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveSettlement(tc.input, calendar, tc.lag)
			if err != nil || got.String() != tc.want {
				t.Errorf("ResolveSettlement = (%s, %v), want %s", got, err, tc.want)
			}
		})
	}
}

func TestResolveSettlementRejectsInvalidInput(t *testing.T) {
	friday := parseScheduleTestDate(t, "2025-01-03")
	saturday := parseScheduleTestDate(t, "2025-01-04")
	monday := parseScheduleTestDate(t, "2025-01-06")
	tuesday := parseScheduleTestDate(t, "2025-01-07")
	calendar := weekdayTestCalendar(t, "2025-01-01", "2025-01-07", monday)
	for _, tc := range []struct {
		name  string
		input SettlementInput
		lag   int
		code  string
	}{
		{"both dates", SettlementInput{TradeDate: &friday, SettlementDate: &tuesday}, 2, "INVALID_SETTLEMENT"},
		{"no dates", SettlementInput{}, 0, "INVALID_SETTLEMENT"},
		{"explicit weekend", SettlementInput{SettlementDate: &saturday}, 0, "INVALID_SETTLEMENT"},
		{"explicit holiday", SettlementInput{SettlementDate: &monday}, 0, "INVALID_SETTLEMENT"},
		{"negative lag", SettlementInput{TradeDate: &friday}, -1, "INVALID_SETTLEMENT"},
		{"lag above 31", SettlementInput{TradeDate: &friday}, 32, "INVALID_SETTLEMENT"},
		{"lag crosses calendar coverage", SettlementInput{TradeDate: &friday}, 2, "CALENDAR_OUT_OF_RANGE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ResolveSettlement(tc.input, calendar, tc.lag); err == nil || !strings.Contains(err.Error(), tc.code) {
				t.Errorf("ResolveSettlement error = %v, want %s", err, tc.code)
			}
		})
	}
}
