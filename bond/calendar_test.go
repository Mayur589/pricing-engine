package bond

import (
	"strings"
	"testing"

	"github.com/cockroachdb/apd/v3"
)

func TestBusinessCalendarAdjust(t *testing.T) {
	calendar := weekdayTestCalendar(t, "2025-01-01", "2025-12-31",
		parseScheduleTestDate(t, "2025-09-01"), parseScheduleTestDate(t, "2025-09-02"))
	for _, tc := range []struct {
		convention BusinessDayConvention
		input      string
		want       string
	}{
		{Unadjusted, "2025-08-31", "2025-08-31"},
		{Following, "2025-08-31", "2025-09-03"},
		{ModifiedFollowing, "2025-08-31", "2025-08-29"},
		{Preceding, "2025-02-01", "2025-01-31"},
		{ModifiedPreceding, "2025-02-01", "2025-02-03"},
	} {
		t.Run(string(tc.convention), func(t *testing.T) {
			got, err := calendar.Adjust(parseScheduleTestDate(t, tc.input), tc.convention)
			if err != nil || got.String() != tc.want {
				t.Errorf("Adjust(%s) = (%s, %v), want %s", tc.input, got, err, tc.want)
			}
		})
	}
}

func TestBusinessCalendarCoverage(t *testing.T) {
	calendar := weekdayTestCalendar(t, "2025-08-01", "2025-08-31")
	for _, input := range []string{"2025-07-31", "2025-08-31"} {
		if _, err := calendar.Adjust(parseScheduleTestDate(t, input), Following); err == nil || !strings.Contains(err.Error(), "CALENDAR_OUT_OF_RANGE") {
			t.Errorf("Adjust(%s) = %v, want a calendar coverage error", input, err)
		}
	}
}

func TestAdjustPaymentDatesPreservesAccrual(t *testing.T) {
	start := parseScheduleTestDate(t, "2024-08-31")
	end := parseScheduleTestDate(t, "2025-08-31")
	periods, err := RegularSchedule(start, end, 12, ScheduleRoll{Convention: EndOfMonth})
	if err != nil {
		t.Fatal(err)
	}
	calendar := weekdayTestCalendar(t, "2025-01-01", "2025-12-31")
	for _, tc := range []struct {
		convention BusinessDayConvention
		payment    string
	}{
		{Following, "2025-09-01"},
		{ModifiedFollowing, "2025-08-29"},
	} {
		t.Run(string(tc.convention), func(t *testing.T) {
			adjusted, err := AdjustPaymentDates(periods, calendar, tc.convention)
			if err != nil {
				t.Fatal(err)
			}
			period := adjusted[0]
			original := periods[0]
			if period.DateInterval != original.DateInterval || period.ReferencePeriods[0] != original.ReferencePeriods[0] || original.PaymentDate() != end {
				t.Fatal("adjusting payments changed the unadjusted schedule")
			}
			if got := period.PaymentDate().String(); got != tc.payment {
				t.Errorf("payment date = %s, want %s", got, tc.payment)
			}
			events, err := FixedCashFlows(adjusted, Act365F, apd.New(1000, 0), apd.New(5, -2), nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(events) != 2 || events[0].Type != CouponPayment || events[1].Type != PrincipalPayment || events[0].PaymentDate != period.PaymentDate() || events[1].PaymentDate != period.PaymentDate() {
				t.Fatalf("got %+v, want separate coupon and principal on %s", events, tc.payment)
			}
			if events[0].Amount.Cmp(apd.New(50, 0)) != 0 {
				t.Errorf("coupon = %s, want 50 from the unadjusted accrual interval", events[0].Amount)
			}
		})
	}
}

func weekdayTestCalendar(t *testing.T, start, end string, holidays ...Date) *BusinessCalendar {
	t.Helper()
	calendar, err := NewBusinessCalendar(parseScheduleTestDate(t, start), parseScheduleTestDate(t, end), []int{6, 7}, holidays)
	if err != nil {
		t.Fatal(err)
	}
	return calendar
}
