# Pricing conventions

The engine values single-currency fixed, step-up, floating, amortizing and zero-coupon bonds from local term, calendar and market files. The [v1 schemas](../schemas/v1) define the accepted request and response fields.

## Dates, coupons and principal

- Dates use the Gregorian calendar from 1900 through 2199. Bond tenors and curve horizons are limited to 100 years. Coupon schedules support monthly, bimonthly, quarterly, four-monthly, semiannual and annual frequencies, with end-of-month or day-of-month rolls and short, long or explicit stubs.
- Accrual uses unadjusted coupon boundaries. Payments can use unadjusted, following, modified following, preceding or modified preceding adjustment. Payment, settlement, ex-coupon and fixing calendars can differ. Supply explicit settlement or derive it by rolling the trade date following and applying the business-day lag. A payment on the settlement date belongs to the prior holder.
- Day-count conventions are `ACT_360`, `ACT_365F`, `ACT_ACT_ISDA`, `ACT_ACT_ICMA`, `THIRTY_U_360`, `THIRTY_E_360` and `THIRTY_E_360_ISDA`. ICMA uses the coupon's reference periods, including those that span a stub. The 30E/360 ISDA rule has a February exception at contractual maturity.
- A coupon uses its period's opening nominal balance. An intermediate repayment retires nominal principal at par. Maturity pays the residual principal times the redemption factor. Accrued interest uses the same day-count convention as the coupon and can be negative after ex-coupon detachment.
- An outstanding floating coupon uses its published fixing when its fixing date is on or before the valuation date. Future fixings use the projection curve's simple forward rate on unadjusted coupon dates. Gearing and spread apply before the floor and cap. Paid coupons do not require a fixing.

## Price, yield and demand

- The curve price discounts each entitled payment using its issuer discount factor divided by the settlement-date factor, then applies `exp(−spread × actualDays/365)`. The settlement curve defaults to the issuer curve. Between nodes, curves interpolate logarithms by calendar days. Dates outside curve coverage return an error. The continuous spread range is −0.50 through 0.50.
- Quotes are per 100 of nominal principal outstanding at settlement. The clean price is dirty price minus accrued interest. The CLI reports both those quotes and their corresponding currency amounts.
- `PERIODIC_ACT_365F` yield pricing derives a factor from `(1 + annualYield / frequency)` raised to `−frequency × actualDays/365`. Supported compounding frequencies are 1, 2, 4 and 12, and the annual yield range is −0.95 through 3.00. The inverse solver accepts a clean or dirty target and requires nonnegative net entitled cash flows by payment date with at least one positive group.
- DV01 is half the difference between prices at a downward and an upward one-basis-point bump, with cash flows and accrued interest held fixed. Curve duration uses spread DV01 and the dirty quote.
- Demand scenarios use a supplied constant elasticity to compute `baseQuantity × (price / basePrice)^elasticity`. The arc operation uses signed midpoint elasticity between two observations. Demand estimates are scenario inputs or descriptive comparisons. Fitting demand or inferring a causal effect is outside v1.

## Precision and scope

Financial inputs are decimal strings with at most 18 digits on either side of the decimal point. The core works at 42 significant decimal digits with round-half-even. The wire uses eight decimal places for amounts and quantities, twelve for quoted prices, rates, fractions, slope, duration and elasticity, and twenty-four for the solver residual. Outputs use unsigned zero. Invoicing rules, trading tick sizes, live data, multicurrency valuation and a separate valuation-date PV are outside v1.
