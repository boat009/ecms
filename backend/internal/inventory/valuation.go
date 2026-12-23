// Package inventory ดูแลสินค้า คลัง การโอนย้าย และอุปกรณ์หมุนเวียน
package inventory

import (
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

var ErrInsufficientStock = errors.New("stock would go negative")

// Stock เก็บมูลค่ารวม ไม่เก็บต้นทุนเฉลี่ย จึงไม่มีเศษปัดสะสมเมื่อเบิกจนหมด
type Stock struct {
	Qty   decimal.Decimal
	Value decimal.Decimal
}

func (s Stock) Receive(qty, value decimal.Decimal) Stock {
	return Stock{Qty: s.Qty.Add(qty), Value: s.Value.Add(value)}
}

// Take ตัดสต็อกด้วยต้นทุนเฉลี่ยเคลื่อนที่ และคืนมูลค่าที่ตัดออก
func (s Stock) Take(qty decimal.Decimal) (Stock, decimal.Decimal, error) {
	if qty.Sign() <= 0 || qty.GreaterThan(s.Qty) {
		return s, decimal.Zero, ErrInsufficientStock
	}
	value := s.Value
	if !qty.Equal(s.Qty) {
		value = s.Value.Mul(qty).Div(s.Qty).Round(2)
	}
	return Stock{Qty: s.Qty.Sub(qty), Value: s.Value.Sub(value)}, value, nil
}

// TransferReceipt คือผลต่องบและคลังเมื่อปลายทางรับของจาก STO (SRS FR-3.7 และ O3)
type TransferReceipt struct {
	ReleaseCommitted decimal.Decimal // ปล่อยทั้งก้อนที่จองไว้ รวมส่วนที่ของขาด
	ToUninstalled    decimal.Decimal // ของที่รับจริง รวมค่าขนส่งตามสัดส่วน
	Discrepancy      decimal.Decimal // ของขาด เป็นต้นทุนของคลัง HQ ไม่ใช่โครงการ
}

func ReceiveTransfer(shipped, received, reservedAmount, materialValue, freight decimal.Decimal) (TransferReceipt, error) {
	if shipped.Sign() <= 0 || received.Sign() < 0 || received.GreaterThan(shipped) {
		return TransferReceipt{}, errors.New("received quantity must be between zero and shipped quantity")
	}
	total := materialValue.Add(freight)
	arrived := total.Mul(received).Div(shipped).Round(2)
	return TransferReceipt{ReleaseCommitted: reservedAmount, ToUninstalled: arrived, Discrepancy: total.Sub(arrived)}, nil
}

// RentalCharge คิดค่าเช่าอุปกรณ์หมุนเวียนตามวันจริง ไม่นับวันที่คืน (FR-6.2)
func RentalCharge(qty, ratePerDay decimal.Decimal, from, until time.Time) decimal.Decimal {
	days := int64(until.Sub(from) / (24 * time.Hour))
	return qty.Mul(ratePerDay).Mul(decimal.NewFromInt(days)).Round(2)
}
