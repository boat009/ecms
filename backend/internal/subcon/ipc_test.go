package subcon

import (
	"testing"

	"github.com/shopspring/decimal"
)

// TC-SUB-013
func TestCalculateIPC(t *testing.T) {
	d := decimal.RequireFromString
	rates := IPCRates{AdvancePct: d("10"), RetentionPct: d("5"), VATPct: d("7"), WHTPct: d("3")}

	got := CalculateIPC(d("200000"), d("100000"), rates)
	want := IPCAmounts{Advance: d("20000"), Retention: d("10000"), VAT: d("12600"), WHT: d("5400"), Net: d("177200")}
	for _, c := range []struct {
		name      string
		got, want decimal.Decimal
	}{{"advance", got.Advance, want.Advance}, {"retention", got.Retention, want.Retention}, {"vat", got.VAT, want.VAT}, {"wht", got.WHT, want.WHT}, {"net", got.Net, want.Net}} {
		if !c.got.Equal(c.want) {
			t.Errorf("%s = %s, want %s", c.name, c.got, c.want)
		}
	}

	if last := CalculateIPC(d("200000"), d("5000"), rates); !last.Advance.Equal(d("5000")) {
		t.Errorf("advance = %s, want 5000 because only 5000 is outstanding", last.Advance)
	}
}
