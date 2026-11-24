package product

import (
	"runix/internal/calculator"
	"runix/internal/formattinglocale"
	"runix/internal/ui/localeformat"
)

func configureCalculatorFormatting(native *calculator.Runtime, format *localeformat.Formatter) error {
	decimal, separator, zero := format.NumericSymbols()
	policy := format.Policy()
	monetary := localeformat.New(formattinglocale.Policy{
		Time: policy.Time, Numeric: policy.Monetary, Monetary: policy.Monetary,
	})
	defer monetary.Close()
	moneyDecimal, _, moneyZero := monetary.NumericSymbols()
	return native.SetFormatting(calculator.PrintOptions{
		DecimalPoint: decimal, ArgumentSeparator: separator, ZeroDigit: zero, TimeLocale: policy.Time,
		MonetaryDecimalPoint: moneyDecimal, MonetaryZeroDigit: moneyZero,
	})
}
