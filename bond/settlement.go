package bond

import "fmt"

// SettlementInput supplies exactly one date from which to resolve settlement.
type SettlementInput struct {
	TradeDate      *Date
	SettlementDate *Date
}

// ResolveSettlement validates an explicit settlement date or rolls the trade
// date following and counts the lag in business days after that rolled date.
func ResolveSettlement(input SettlementInput, calendar *BusinessCalendar, lagBusinessDays int) (Date, error) {
	if (input.TradeDate == nil) == (input.SettlementDate == nil) {
		return Date{}, fmt.Errorf("INVALID_SETTLEMENT: supply exactly one of trade date and settlement date")
	}
	if lagBusinessDays < 0 || lagBusinessDays > 31 {
		return Date{}, fmt.Errorf("INVALID_SETTLEMENT: settlement lag must be between 0 and 31 business days")
	}
	if input.SettlementDate != nil {
		date := *input.SettlementDate
		working, err := calendar.IsBusinessDay(date)
		if err != nil {
			return Date{}, err
		}
		if !working {
			return Date{}, fmt.Errorf("INVALID_SETTLEMENT: settlement date %s must be a business day", date)
		}
		return date, nil
	}

	date, err := calendar.Adjust(*input.TradeDate, Following)
	if err != nil {
		return Date{}, err
	}
	return calendar.countBusinessDays(date, lagBusinessDays, 1)
}
