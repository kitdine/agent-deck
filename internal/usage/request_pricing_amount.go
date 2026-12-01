package usage

import (
	"math"
	"math/big"
	"slices"
)

const pricingCurrency = "USD"

func valueOf(count *int64) int64 {
	if count == nil {
		return 0
	}
	return *count
}

func countSum(a, b int64) (int64, bool) {
	if a < 0 || b < 0 || a > math.MaxInt64-b {
		return 0, false
	}
	return a + b, true
}

func exactPrice(value *big.Rat, minScale int) string {
	precision, finite := value.FloatPrec()
	if !finite {
		precision = max(precision, 18)
	}
	return value.FloatString(max(minScale, precision))
}

func displayUnitRate(value *big.Rat) string {
	if _, finite := value.FloatPrec(); !finite {
		return value.RatString()
	}
	return exactPrice(value, 0)
}

func scaleEstimate(amount PricingAmount, components []PricingComponent, raw string) (PricingAmount, []PricingComponent) {
	scale, err := multiplier(raw)
	if err != nil {
		return PricingAmount{Currency: pricingCurrency, Status: pricingUnavailable}, nil
	}
	scaled := func(value *string, minScale int) *string {
		if value == nil {
			return nil
		}
		parsed, _ := decimal(*value)
		parsed.Mul(parsed, scale)
		result := exactPrice(parsed, minScale)
		if minScale == 0 {
			result = displayUnitRate(parsed)
		}
		return &result
	}
	amount.Amount, amount.KnownAmount = scaled(amount.Amount, 9), scaled(amount.KnownAmount, 9)
	components = slices.Clone(components)
	for i := range components {
		components[i].Rate = scaled(components[i].Rate, 0)
		components[i].Amount = scaled(components[i].Amount, 9)
	}
	return amount, components
}
