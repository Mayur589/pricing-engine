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

// ParseDecimal parses a plain base-10 number with up to 18 digits on each
// side of the decimal point and an optional leading minus sign.
func ParseDecimal(input string) (*apd.Decimal, error) {
	if !decimalPattern.MatchString(input) {
		return nil, errors.New("expected a plain decimal with up to 18 integer and 18 fractional digits")
	}
	value, _, err := apd.NewFromString(input)
	return value, err
}
