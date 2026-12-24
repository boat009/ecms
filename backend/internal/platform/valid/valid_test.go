package valid

import (
	"testing"

	"github.com/shopspring/decimal"
)

func TestDecimal(t *testing.T) {
	for in, want := range map[string]bool{
		"0": true, "12.50": true, "12.500": true, "12.505": false, "-1": false,
		"9999999999999999.99": true, "10000000000000000": false, "1e3": true, "1e9999": false, "1e-9999": false,
	} {
		if got := Decimal(decimal.RequireFromString(in), 2); got != want {
			t.Errorf("Decimal(%s, 2) = %v, want %v", in, got, want)
		}
	}
}
