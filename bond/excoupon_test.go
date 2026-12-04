package bond

import (
	"testing"

	"github.com/cockroachdb/apd/v3"
)

func TestExCouponEntitlementAndAccruedInterest(t *testing.T) {
	start := parseScheduleTestDate(t, "2025-01-01")
	payment := parseScheduleTestDate(t, "2025-07-01")
	detachment := parseScheduleTestDate(t, "2025-06-27")
	calendar := weekdayTestCalendar(t, "2025-01-01", "2025-12-31")
	periods, err := RegularSchedule(start, payment, 6, ScheduleRoll{Convention: DayOfMonth, Day: 1})
	if err != nil {
		t.Fatal(err)
	}
	periods, err = AdjustPaymentDatesWithExCoupon(periods, calendar, Unadjusted, ExCouponTerms{BusinessDays: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got := periods[0].DetachmentDate(); got != detachment {
		t.Fatalf("detachment date = %s, want %s", got, detachment)
	}

	for _, tc := range []struct {
		settlement       string
		entitled         bool
		accruedNumerator int64
		dirtyNumerator   int64
	}{
		{"2025-06-26", true, 176 * 6, 365*100 + 181*6},
		{"2025-06-27", false, -4 * 6, 365 * 100},
	} {
		t.Run(tc.settlement, func(t *testing.T) {
			settlement := parseScheduleTestDate(t, tc.settlement)
			result, err := CashFlows(periods, Act365F, settlement, apd.New(100, 0), apd.New(6, -2), nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Events) != 2 {
				t.Fatalf("got %d events, want the coupon and principal for audit", len(result.Events))
			}
			coupon, principal := result.Events[0], result.Events[1]
			if coupon.Type != CouponPayment || coupon.Entitled() != tc.entitled || coupon.DetachmentDate == nil || *coupon.DetachmentDate != detachment {
				t.Errorf("coupon = %+v, want detachment %s and entitled = %t", coupon, detachment, tc.entitled)
			}
			if principal.Type != PrincipalPayment || principal.PaymentDate != payment || !principal.Entitled() || principal.DetachmentDate != nil {
				t.Errorf("principal = %+v, want entitled principal on %s", principal, payment)
			}
			assertExCouponFraction(t, "coupon accrued contribution", coupon.AccruedContribution, tc.accruedNumerator)
			price, err := result.Price(map[Date]*apd.Decimal{payment: apd.New(1, 0)})
			if err != nil {
				t.Fatal(err)
			}
			assertExCouponFraction(t, "accrued per 100", price.AccruedPer100, tc.accruedNumerator)
			assertExCouponFraction(t, "dirty per 100", price.DirtyPer100, tc.dirtyNumerator)
			assertExCouponFraction(t, "clean per 100", price.CleanPer100, tc.dirtyNumerator-tc.accruedNumerator)
		})
	}
}

func TestExCouponUsesAdjustedPaymentAndSeparateCalendar(t *testing.T) {
	start := parseScheduleTestDate(t, "2024-08-31")
	maturity := parseScheduleTestDate(t, "2025-08-31")
	sep1 := parseScheduleTestDate(t, "2025-09-01")
	paymentCalendar := weekdayTestCalendar(t, "2025-01-01", "2025-12-31", sep1)
	exCouponCalendar := weekdayTestCalendar(t, "2025-01-01", "2025-12-31")
	periods, err := RegularSchedule(start, maturity, 12, ScheduleRoll{Convention: EndOfMonth})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		terms ExCouponTerms
		want  string
	}{
		{"zero lag", ExCouponTerms{}, "2025-09-02"},
		{"payment calendar", ExCouponTerms{BusinessDays: 1}, "2025-08-29"},
		{"separate calendar", ExCouponTerms{BusinessDays: 1, Calendar: exCouponCalendar}, "2025-09-01"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			adjusted, err := AdjustPaymentDatesWithExCoupon(periods, paymentCalendar, Following, tc.terms)
			if err != nil {
				t.Fatal(err)
			}
			period := adjusted[0]
			if period.PaymentDate().String() != "2025-09-02" || period.End != maturity || period.DetachmentDate().String() != tc.want {
				t.Errorf("end = %s, payment = %s, detachment = %s, want %s, September 2, %s", period.End, period.PaymentDate(), period.DetachmentDate(), maturity, tc.want)
			}
		})
	}
}

func assertExCouponFraction(t *testing.T, field string, got *apd.Decimal, numerator int64) {
	t.Helper()
	var want, difference apd.Decimal
	if _, err := workingContext.Quo(&want, apd.New(numerator, 0), apd.New(365, 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := workingContext.Sub(&difference, got, &want); err != nil {
		t.Fatal(err)
	}
	if difference.Abs(&difference).Cmp(apd.New(1, -39)) > 0 {
		t.Errorf("%s = %s, want %s", field, got, &want)
	}
}
