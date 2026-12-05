package cli

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"time"

	"github.com/Mayur589/pricing-engine/src/bond"
	"github.com/cockroachdb/apd/v3"
)

const invalidTerms = "INVALID_TERMS"

type CouponType string

const (
	Fixed    CouponType = "FIXED"
	StepUp   CouponType = "STEP_UP"
	Floating CouponType = "FLOATING"
	Zero     CouponType = "ZERO"
)

// BondTerms contains typed terms and payment periods prepared with the selected calendars.
type BondTerms struct {
	ID, Currency                 string
	AccrualStart, MaturityDate   bond.Date
	FaceAmount, RedemptionFactor *apd.Decimal
	DayCount                     bond.DayCount
	Periods                      []bond.CouponPeriod
	ZeroPaymentDate              bond.Date
	CouponType                   CouponType
	Rates                        []bond.CouponRateStep
	FloatingTerms                *bond.FloatingCouponTerms
	Repayments                   []bond.PrincipalRepayment
	SettlementCalendar           *bond.BusinessCalendar
	SettlementLagBusinessDays    int
}

// TermSet indexes validated terms by their bond IDs.
type TermSet struct {
	ID    string
	Bonds map[string]BondTerms
	order []string
}

type termFile struct {
	Version int        `json:"schemaVersion"`
	ID      string     `json:"termSetId"`
	Bonds   []bondWire `json:"bonds"`
}

type bondWire struct {
	ID                   string                     `json:"bondId"`
	Currency             string                     `json:"currency"`
	AccrualStart         *jsonDate                  `json:"accrualStart"`
	Maturity             *jsonDate                  `json:"maturityDate"`
	Face                 *jsonDecimal               `json:"faceAmount"`
	Redemption           *jsonDecimal               `json:"redemptionFactor"`
	Frequency            *int                       `json:"frequencyMonths"`
	Roll                 *rollWire                  `json:"roll"`
	Stub                 *stubWire                  `json:"stub"`
	DayCount             *bond.DayCount             `json:"dayCount"`
	PaymentConvention    bond.BusinessDayConvention `json:"paymentConvention"`
	PaymentCalendarID    string                     `json:"paymentCalendarId"`
	SettlementCalendarID string                     `json:"settlementCalendarId"`
	SettlementLag        *int                       `json:"settlementLagBusinessDays"`
	ExCouponDays         *int                       `json:"exCouponBusinessDays"`
	ExCouponCalendarID   *string                    `json:"exCouponCalendarId"`
	Coupon               jsontext.Value             `json:"coupon"`
	Repayments           []repaymentWire            `json:"repayments"`
}

type rollWire struct {
	Type bond.RollConvention `json:"type"`
	Day  *int                `json:"day"`
}

type stubWire struct {
	Type              bond.StubConvention `json:"type"`
	FirstRegularStart *jsonDate           `json:"firstRegularStart"`
	LastRegularEnd    *jsonDate           `json:"lastRegularEnd"`
}

type couponHeader struct {
	Type CouponType `json:"type"`
}

type fixedCouponWire struct {
	couponHeader
	Rate *jsonDecimal `json:"rate"`
}

type stepCouponWire struct {
	couponHeader
	Rates []rateWire `json:"rates"`
}

type rateWire struct {
	EffectiveDate *jsonDate    `json:"effectiveDate"`
	Rate          *jsonDecimal `json:"rate"`
}

type floatingCouponWire struct {
	couponHeader
	IndexID    string       `json:"indexId"`
	CalendarID string       `json:"fixingCalendarId"`
	Lag        *int         `json:"fixingLagBusinessDays"`
	Gearing    *jsonDecimal `json:"gearing"`
	Spread     *jsonDecimal `json:"spread"`
	Floor      *jsonDecimal `json:"floor"`
	Cap        *jsonDecimal `json:"cap"`
}

type repaymentWire struct {
	PeriodEnd *jsonDate    `json:"periodEnd"`
	Amount    *jsonDecimal `json:"amount"`
}

// DecodeTerms decodes and prepares v1 bond terms against the supplied calendars.
func DecodeTerms(data []byte, calendars CalendarSet) (TermSet, error) {
	var wire termFile
	if err := decodeDataset(data, &wire, invalidTerms); err != nil {
		return TermSet{}, err
	}
	if err := checkVersion(wire.Version, invalidTerms); err != nil {
		return TermSet{}, err
	}
	if err := checkID(wire.ID, invalidTerms, "/termSetId"); err != nil {
		return TermSet{}, err
	}
	if wire.Bonds == nil {
		return TermSet{}, inputError(invalidTerms, "/bonds", "bonds are required")
	}
	result := TermSet{ID: wire.ID, Bonds: make(map[string]BondTerms, len(wire.Bonds))}
	for i, item := range wire.Bonds {
		path := indexPath("/bonds", i)
		if _, duplicate := result.Bonds[item.ID]; duplicate {
			return TermSet{}, inputError(invalidTerms, path+"/bondId", "duplicate bond ID %q", item.ID)
		}
		terms, err := item.prepare(calendars)
		if err != nil {
			return TermSet{}, atPath(path, err)
		}
		result.Bonds[terms.ID] = terms
		result.order = append(result.order, terms.ID)
	}
	return result, nil
}

func (wire bondWire) prepare(calendars CalendarSet) (BondTerms, error) {
	if err := checkID(wire.ID, invalidTerms, "/bondId"); err != nil {
		return BondTerms{}, err
	}
	if !currencies.MatchString(wire.Currency) {
		return BondTerms{}, inputError(invalidTerms, "/currency", "expected three uppercase ASCII letters")
	}
	if wire.AccrualStart == nil || wire.Maturity == nil || wire.AccrualStart.Date.Compare(wire.Maturity.Date) >= 0 {
		return BondTerms{}, inputError(invalidTerms, "/maturityDate", "accrual start and a later maturity date are required")
	}
	if wire.Face == nil || wire.Face.Decimal.Sign() <= 0 {
		return BondTerms{}, inputError(invalidTerms, "/faceAmount", "face amount must be positive")
	}
	redemption := wire.Redemption.optional()
	if redemption == nil {
		redemption = apd.New(1, 0)
	}
	if redemption.Sign() <= 0 {
		return BondTerms{}, inputError(invalidTerms, "/redemptionFactor", "redemption factor must be positive")
	}
	switch wire.PaymentConvention {
	case bond.Unadjusted, bond.Following, bond.ModifiedFollowing, bond.Preceding, bond.ModifiedPreceding:
	default:
		return BondTerms{}, inputError(invalidTerms, "/paymentConvention", "unsupported payment convention %q", wire.PaymentConvention)
	}
	paymentCalendar, err := calendars.termCalendar(wire.PaymentCalendarID, "/paymentCalendarId")
	if err != nil {
		return BondTerms{}, err
	}
	settlementCalendar, err := calendars.termCalendar(wire.SettlementCalendarID, "/settlementCalendarId")
	if err != nil {
		return BondTerms{}, err
	}
	if wire.SettlementLag == nil || !validLag(*wire.SettlementLag) {
		return BondTerms{}, inputError(invalidTerms, "/settlementLagBusinessDays", "expected a lag between 0 and 31")
	}
	terms := BondTerms{
		ID: wire.ID, Currency: wire.Currency, AccrualStart: wire.AccrualStart.Date, MaturityDate: wire.Maturity.Date,
		FaceAmount: wire.Face.Decimal, RedemptionFactor: redemption, SettlementCalendar: settlementCalendar,
		SettlementLagBusinessDays: *wire.SettlementLag,
	}
	if err := wire.readCoupon(calendars, &terms); err != nil {
		return BondTerms{}, atPath("/coupon", err)
	}
	if terms.CouponType == Zero {
		if wire.Frequency != nil || wire.Roll != nil || wire.Stub != nil || wire.DayCount != nil ||
			wire.ExCouponDays != nil || wire.ExCouponCalendarID != nil || wire.Repayments != nil {
			return BondTerms{}, inputError(invalidTerms, "/coupon/type", "zero coupons cannot have coupon schedule, ex-coupon, or intermediate repayment fields")
		}
		start, _ := time.Parse(time.DateOnly, terms.AccrualStart.String())
		maturity, _ := time.Parse(time.DateOnly, terms.MaturityDate.String())
		limit := start.AddDate(100, 0, 0)
		if limit.Month() != start.Month() {
			limit = limit.AddDate(0, 0, -1)
		}
		if maturity.After(limit) {
			return BondTerms{}, inputError(invalidTerms, "/maturityDate", "bond tenor exceeds 100 calendar years")
		}
		terms.ZeroPaymentDate, err = paymentCalendar.Adjust(terms.MaturityDate, wire.PaymentConvention)
		if err != nil {
			return BondTerms{}, inputError(invalidTerms, "/paymentConvention", "%v", err)
		}
		if terms.ZeroPaymentDate.Compare(terms.AccrualStart) <= 0 {
			return BondTerms{}, inputError(invalidTerms, "/paymentConvention", "payment date must be after accrual start")
		}
		return terms, nil
	}
	if err := wire.preparePeriods(&terms, calendars, paymentCalendar); err != nil {
		return BondTerms{}, err
	}
	if err := wire.validatePayouts(&terms); err != nil {
		return BondTerms{}, err
	}
	return terms, nil
}

func (wire bondWire) preparePeriods(terms *BondTerms, calendars CalendarSet, paymentCalendar *bond.BusinessCalendar) error {
	if wire.Frequency == nil || wire.Roll == nil || wire.Stub == nil || wire.DayCount == nil {
		return inputError(invalidTerms, "", "frequencyMonths, roll, stub, and dayCount are required for coupon bonds")
	}
	switch *wire.DayCount {
	case bond.Act360, bond.Act365F, bond.ActActISDA, bond.ActActICMA, bond.ThirtyU360, bond.ThirtyE360, bond.ThirtyE360ISDA:
		terms.DayCount = *wire.DayCount
	default:
		return inputError(invalidTerms, "/dayCount", "unsupported coupon day count %q", *wire.DayCount)
	}
	roll := bond.ScheduleRoll{Convention: wire.Roll.Type}
	if wire.Roll.Day != nil {
		if wire.Roll.Type == bond.EndOfMonth {
			return inputError(invalidTerms, "/roll/day", "end-of-month roll does not take a day")
		}
		roll.Day = *wire.Roll.Day
	}
	stub := bond.StubTerms{Convention: wire.Stub.Type, FirstRegularStart: wire.Stub.FirstRegularStart.optional(), LastRegularEnd: wire.Stub.LastRegularEnd.optional()}
	periods, err := bond.GenerateSchedule(terms.AccrualStart, terms.MaturityDate, *wire.Frequency, roll, stub)
	if err != nil {
		return inputError("INVALID_SCHEDULE", "/stub", "%v", err)
	}
	var ex bond.ExCouponTerms
	if wire.ExCouponDays != nil {
		if !validLag(*wire.ExCouponDays) {
			return inputError(invalidTerms, "/exCouponBusinessDays", "expected a lag between 0 and 31")
		}
		ex.BusinessDays = *wire.ExCouponDays
	}
	if wire.ExCouponCalendarID != nil {
		ex.Calendar, err = calendars.termCalendar(*wire.ExCouponCalendarID, "/exCouponCalendarId")
		if err != nil {
			return err
		}
	}
	terms.Periods, err = bond.AdjustPaymentDatesWithExCoupon(periods, paymentCalendar, wire.PaymentConvention, ex)
	if err != nil {
		return inputError("INVALID_SCHEDULE", "/paymentConvention", "%v", err)
	}
	if terms.FloatingTerms != nil {
		for _, period := range terms.Periods {
			if _, err := terms.FloatingTerms.FixingDate(period); err != nil {
				return inputError("INVALID_SCHEDULE", "/coupon/fixingCalendarId", "period %d: %v", period.Index+1, err)
			}
		}
	}
	return nil
}

func (wire bondWire) readCoupon(calendars CalendarSet, terms *BondTerms) error {
	if len(wire.Coupon) == 0 {
		return inputError(invalidTerms, "", "coupon is required")
	}
	var header couponHeader
	if err := json.Unmarshal(wire.Coupon, &header); err != nil {
		return decodeError(invalidTerms, err)
	}
	terms.CouponType = header.Type
	switch header.Type {
	case Zero:
		return decodeStrict(wire.Coupon, &header, invalidTerms)
	case Fixed:
		var coupon fixedCouponWire
		if err := decodeStrict(wire.Coupon, &coupon, invalidTerms); err != nil {
			return err
		}
		if coupon.Rate == nil || !validContractRate(coupon.Rate.Decimal) {
			return inputError(invalidTerms, "/rate", "coupon rate must be between -1 and 3")
		}
		terms.Rates = []bond.CouponRateStep{{EffectiveDate: terms.AccrualStart, AnnualRate: coupon.Rate.Decimal}}
	case StepUp:
		var coupon stepCouponWire
		if err := decodeStrict(wire.Coupon, &coupon, invalidTerms); err != nil {
			return err
		}
		if len(coupon.Rates) == 0 || len(coupon.Rates) > 1200 {
			return inputError(invalidTerms, "/rates", "expected 1 to 1200 rate steps")
		}
		for i, step := range coupon.Rates {
			path := indexPath("/rates", i)
			if step.EffectiveDate == nil {
				return inputError(invalidTerms, path+"/effectiveDate", "rate effective date is required")
			}
			if step.Rate == nil || !validContractRate(step.Rate.Decimal) {
				return inputError(invalidTerms, path+"/rate", "coupon rate must be between -1 and 3")
			}
			terms.Rates = append(terms.Rates, bond.CouponRateStep{EffectiveDate: step.EffectiveDate.Date, AnnualRate: step.Rate.Decimal})
		}
	case Floating:
		var coupon floatingCouponWire
		if err := decodeStrict(wire.Coupon, &coupon, invalidTerms); err != nil {
			return err
		}
		floating, err := coupon.prepare(calendars, terms.Currency)
		if err != nil {
			return err
		}
		terms.FloatingTerms = &floating
	default:
		return inputError(invalidTerms, "/type", "unsupported coupon type %q", header.Type)
	}
	return nil
}

func (wire floatingCouponWire) prepare(calendars CalendarSet, currency string) (bond.FloatingCouponTerms, error) {
	if err := checkID(wire.IndexID, invalidTerms, "/indexId"); err != nil {
		return bond.FloatingCouponTerms{}, err
	}
	calendar, err := calendars.termCalendar(wire.CalendarID, "/fixingCalendarId")
	if err != nil {
		return bond.FloatingCouponTerms{}, err
	}
	if wire.Lag == nil || !validLag(*wire.Lag) {
		return bond.FloatingCouponTerms{}, inputError(invalidTerms, "/fixingLagBusinessDays", "expected a lag between 0 and 31")
	}
	gearing := wire.Gearing.optional()
	if gearing != nil && (gearing.Sign() < 0 || gearing.Cmp(apd.New(10, 0)) > 0) {
		return bond.FloatingCouponTerms{}, inputError(invalidTerms, "/gearing", "gearing must be between 0 and 10")
	}
	for _, field := range []struct {
		path  string
		value *jsonDecimal
	}{
		{"/spread", wire.Spread}, {"/floor", wire.Floor}, {"/cap", wire.Cap},
	} {
		if field.value != nil && !validContractRate(field.value.Decimal) {
			return bond.FloatingCouponTerms{}, inputError(invalidTerms, field.path, "expected a value between -1 and 3")
		}
	}
	floor, cap := wire.Floor.optional(), wire.Cap.optional()
	if floor != nil && cap != nil && floor.Cmp(cap) > 0 {
		return bond.FloatingCouponTerms{}, inputError(invalidTerms, "/floor", "floor must be at or below cap")
	}
	return bond.FloatingCouponTerms{Currency: currency, IndexID: wire.IndexID, FixingCalendar: calendar, FixingLagBusinessDays: *wire.Lag, Gearing: gearing, Spread: wire.Spread.optional(), Floor: floor, Cap: cap}, nil
}

func (wire bondWire) validatePayouts(terms *BondTerms) error {
	starts, intermediateEnds := make(map[bond.Date]bool), make(map[bond.Date]bool)
	for i, period := range terms.Periods {
		starts[period.Start] = true
		if i < len(terms.Periods)-1 {
			intermediateEnds[period.End] = true
		}
	}
	if len(terms.Rates) > 0 && terms.Rates[0].EffectiveDate != terms.AccrualStart {
		return inputError(invalidTerms, "/coupon/rates/0/effectiveDate", "rate ladder must begin on accrual start")
	}
	for i, step := range terms.Rates {
		if !starts[step.EffectiveDate] || (i > 0 && step.EffectiveDate.Compare(terms.Rates[i-1].EffectiveDate) <= 0) {
			return inputError(invalidTerms, indexPath("/coupon/rates", i)+"/effectiveDate", "rate dates must increase on unadjusted coupon starts")
		}
	}
	if len(wire.Repayments) > 1200 {
		return inputError(invalidTerms, "/repayments", "expected at most 1200 repayments")
	}
	balance := new(apd.Decimal).Set(terms.FaceAmount)
	for i, repayment := range wire.Repayments {
		path := indexPath("/repayments", i)
		if repayment.PeriodEnd == nil || !intermediateEnds[repayment.PeriodEnd.Date] ||
			(i > 0 && repayment.PeriodEnd.Date.Compare(terms.Repayments[i-1].PeriodEnd) <= 0) {
			return inputError(invalidTerms, path+"/periodEnd", "repayment dates must increase on unadjusted coupon ends before maturity")
		}
		if repayment.Amount == nil || repayment.Amount.Decimal.Sign() <= 0 {
			return inputError(invalidTerms, path+"/amount", "repayment amount must be positive")
		}
		if _, err := apd.BaseContext.Sub(balance, balance, repayment.Amount.Decimal); err != nil || balance.Sign() <= 0 {
			return inputError(invalidTerms, path+"/amount", "repayments must leave positive nominal principal at maturity")
		}
		terms.Repayments = append(terms.Repayments, bond.PrincipalRepayment{PeriodEnd: repayment.PeriodEnd.Date, Amount: repayment.Amount.Decimal})
	}
	return nil
}

func (calendars CalendarSet) termCalendar(id, path string) (*bond.BusinessCalendar, error) {
	if err := checkID(id, invalidTerms, path); err != nil {
		return nil, err
	}
	calendar, exists := calendars.Calendars[id]
	if !exists {
		return nil, inputError(invalidTerms, path, "unknown calendar %q", id)
	}
	return calendar, nil
}

func validLag(lag int) bool { return lag >= 0 && lag <= 31 }

func validContractRate(value *apd.Decimal) bool {
	return value.Cmp(apd.New(-1, 0)) >= 0 && value.Cmp(apd.New(3, 0)) <= 0
}

func atPath(path string, err error) error {
	var input *InputError
	if errors.As(err, &input) {
		return &InputError{Code: input.Code, Path: path + input.Path, Message: input.Message}
	}
	return err
}
