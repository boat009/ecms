// Package finance ดูแลเจ้าหนี้ ลูกหนี้ เงินสดย่อย งวดบัญชี และการรับรู้รายได้
package finance

import (
	"errors"

	"github.com/shopspring/decimal"
)

var hundred = decimal.NewFromInt(100)

type Recognition struct {
	POCPct          decimal.Decimal
	Revenue         decimal.Decimal
	ContractBalance decimal.Decimal // บวก = Contract Asset, ลบ = Contract Liability
}

// Recognize รับรู้รายได้สะสมแบบ cost-to-cost (FR-5.2)
// pocCost ต้องตัด Uninstalled Materials และ Rework ที่ exclude_from_poc ออกแล้ว
func Recognize(contractValue, eac, pocCost, billed decimal.Decimal) (Recognition, error) {
	if eac.Sign() <= 0 {
		return Recognition{}, errors.New("EAC must be positive")
	}
	ratio := decimal.Min(pocCost.Div(eac), decimal.NewFromInt(1))
	revenue := contractValue.Mul(ratio).Round(2)
	return Recognition{POCPct: ratio.Mul(hundred).Round(6), Revenue: revenue, ContractBalance: revenue.Sub(billed)}, nil
}

// OnerousAdjustment คืนยอดที่ต้องตั้งสำรองเพิ่ม (บวก) หรือกลับรายการ (ลบ) ในงวดนี้ (FR-5.3)
func OnerousAdjustment(contractValue, eac, recognizedLoss, currentProvision decimal.Decimal) decimal.Decimal {
	expectedLoss := decimal.Max(eac.Sub(contractValue), decimal.Zero)
	required := decimal.Max(expectedLoss.Sub(recognizedLoss), decimal.Zero)
	return required.Sub(currentProvision)
}

// WithinPriceTolerance ตรวจส่วนต่างราคาแบบ 3-Way Match: min(pct% ของยอดเอกสาร, เพดานบาท) (FR-5.1)
func WithinPriceTolerance(received, invoiced, pct, maxBaht decimal.Decimal) bool {
	limit := decimal.Min(received.Mul(pct).Div(hundred), maxBaht)
	return invoiced.Sub(received).Abs().LessThanOrEqual(limit)
}

// WithinQtyTolerance ตรวจปริมาณที่เรียกเก็บกับที่รับจริง pct คือค่าที่ตั้งไว้ในรหัสสินค้าสำหรับวัสดุชั่งน้ำหนัก ปกติเป็น 0 (FR-5.1)
func WithinQtyTolerance(received, invoiced, pct decimal.Decimal) bool {
	return invoiced.Sub(received).Abs().LessThanOrEqual(received.Abs().Mul(pct).Div(hundred))
}
