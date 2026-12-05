package bond

import (
	"errors"
	"fmt"
	"regexp"

	"github.com/cockroachdb/apd/v3"
)

var decimalPattern = regexp.MustCompile(`^-?[0-9]{1,18}(\.[0-9]{1,18})?$`)

var workingContext = apd.Context{
	Precision:   42,
	MaxExponent: apd.MaxExponent,
	MinExponent: apd.MinExponent,
	Traps:       apd.DefaultTraps,
	Rounding:    apd.RoundHalfEven,
}

func checkDecimalResult(operation string, result *apd.Decimal, err error) error {
	if err != nil {
		return fmt.Errorf("NUMERIC_RANGE: %s: %w", operation, err)
	}
	if result.Form != apd.Finite {
		return fmt.Errorf("NUMERIC_RANGE: %s produced a non-finite result", operation)
	}
	return nil
}

func decimalLn(value *apd.Decimal) (*apd.Decimal, error) {
	if value.Form != apd.Finite || value.Sign() <= 0 {
		return nil, fmt.Errorf("NUMERIC_RANGE: logarithm requires a finite positive value")
	}
	if value.Cmp(apd.New(1, 0)) == 0 {
		return apd.New(0, 0), nil
	}
	var result apd.Decimal
	_, err := workingContext.Ln(&result, value)
	if err := checkDecimalResult("calculate natural logarithm", &result, err); err != nil {
		return nil, err
	}
	return &result, nil
}

func decimalExp(value *apd.Decimal) (*apd.Decimal, error) {
	if value.Form != apd.Finite || value.Cmp(apd.New(-1024, 0)) < 0 || value.Cmp(apd.New(1024, 0)) > 0 {
		return nil, fmt.Errorf("NUMERIC_RANGE: exponential argument must be between -1024 and 1024")
	}
	if value.Sign() == 0 {
		return apd.New(1, 0), nil
	}
	var result apd.Decimal
	_, err := workingContext.Exp(&result, value)
	if err := checkDecimalResult("calculate exponential", &result, err); err != nil {
		return nil, err
	}
	return &result, nil
}

// ParseDecimal parses a plain base-10 number with up to 18 digits on each
// side of the decimal point and an optional leading minus sign.
func ParseDecimal(input string) (*apd.Decimal, error) {
	if !decimalPattern.MatchString(input) {
		return nil, errors.New("expected a plain decimal with up to 18 integer and 18 fractional digits")
	}
	value, _, err := apd.NewFromString(input)
	return value, err
}
