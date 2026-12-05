package bond

import (
	"testing"

	"github.com/cockroachdb/apd/v3"
)

func TestParseDecimal(t *testing.T) {
	for _, input := range []string{"0", "-0.5", "123456789012345678.123456789012345678"} {
		t.Run(input, func(t *testing.T) {
			value, err := ParseDecimal(input)
			if err != nil {
				t.Fatal(err)
			}
			if got := value.Text('f'); got != input {
				t.Errorf("parsed value = %s, want %s", got, input)
			}
		})
	}

	for _, input := range []string{
		"", "1e-3", "NaN", "Infinity", "+1", " 1", "1\n", ".1", "1.",
		"1234567890123456789", "0.1234567890123456789",
	} {
		t.Run("reject/"+input, func(t *testing.T) {
			if value, err := ParseDecimal(input); err == nil || value != nil {
				t.Errorf("ParseDecimal(%q) = (%v, %v), want nil and an error", input, value, err)
			}
		})
	}
}

func TestDecimalWorkingContext(t *testing.T) {
	var result apd.Decimal
	condition, err := workingContext.Add(&result, apd.New(1, -1), apd.New(2, -1))
	if err != nil || condition != 0 || result.Cmp(apd.New(3, -1)) != 0 {
		t.Fatalf("0.1 + 0.2 = %s (%v, %v), want exact 0.3", &result, condition, err)
	}

	condition, err = workingContext.Quo(&result, apd.New(1, 0), apd.New(3, 0))
	const want = "0.333333333333333333333333333333333333333333"
	if got := result.Text('f'); err != nil || !condition.Inexact() || got != want {
		t.Errorf("1 / 3 = %s (%v, %v), want %s and inexact", got, condition, err, want)
	}
}

func TestDecimalLnAndExpBoundaries(t *testing.T) {
	zero, err := decimalLn(apd.New(1, 0))
	if err != nil || zero.Sign() != 0 {
		t.Fatalf("ln(1) = (%v, %v), want 0", zero, err)
	}
	one, err := decimalExp(zero)
	if err != nil || one.Cmp(apd.New(1, 0)) != 0 {
		t.Errorf("exp(0) = (%v, %v), want 1", one, err)
	}
	if _, err := decimalLn(zero); err == nil {
		t.Error("ln(0) succeeded")
	}
	for _, input := range []int64{-1025, 1025} {
		if _, err := decimalExp(apd.New(input, 0)); err == nil {
			t.Errorf("exp(%d) exceeded the argument limit", input)
		}
	}
}
