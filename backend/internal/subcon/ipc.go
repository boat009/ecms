// Package subcon ดูแลสัญญาผู้รับเหมาช่วงและการเบิกงวด
package subcon

import "github.com/shopspring/decimal"

var hundred = decimal.NewFromInt(100)

type IPCRates struct {
	AdvancePct, RetentionPct, VATPct, WHTPct decimal.Decimal
}

type IPCAmounts struct {
	Advance, Retention, VAT, WHT, Net decimal.Decimal
}

// CalculateIPC คำนวณยอดจ่ายสุทธิ ฐาน VAT และ WHT คือยอดหลังหักเงินล่วงหน้า (FR-3.6)
// advanceLeft คือเงินล่วงหน้าที่ยังหักคืนไม่ครบ ใช้กันไม่ให้หักเกินยอดที่จ่ายไป
func CalculateIPC(gross, advanceLeft decimal.Decimal, r IPCRates) IPCAmounts {
	pct := func(base, rate decimal.Decimal) decimal.Decimal { return base.Mul(rate).Div(hundred).Round(2) }
	advance := decimal.Min(pct(gross, r.AdvancePct), advanceLeft)
	base := gross.Sub(advance)
	a := IPCAmounts{Advance: advance, Retention: pct(gross, r.RetentionPct), VAT: pct(base, r.VATPct), WHT: pct(base, r.WHTPct)}
	a.Net = base.Sub(a.Retention).Add(a.VAT).Sub(a.WHT)
	return a
}
