package inventory

import (
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func d(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func equal(t *testing.T, name string, got decimal.Decimal, want string) {
	t.Helper()
	if !got.Equal(d(want)) {
		t.Errorf("%s = %s, want %s", name, got, want)
	}
}

// TC-WHS-014: ปูน 100 ถุง ถุงละ 120 ค่าขนส่ง 500
func TestTransferFullReceipt(t *testing.T) {
	left, material, err := Stock{Qty: d("500"), Value: d("60000")}.Take(d("100"))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "material", material, "12000")
	equal(t, "HQ qty left", left.Qty, "400")

	r, err := ReceiveTransfer(d("100"), d("100"), d("12000"), material, d("500"))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "release committed", r.ReleaseCommitted, "12000")
	equal(t, "uninstalled", r.ToUninstalled, "12500")
	equal(t, "discrepancy", r.Discrepancy, "0")
}

// TC-WHS-015: รับได้ 95 จาก 100 ถุง
func TestTransferShortReceipt(t *testing.T) {
	r, err := ReceiveTransfer(d("100"), d("95"), d("12000"), d("12000"), d("500"))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "release committed", r.ReleaseCommitted, "12000")
	equal(t, "uninstalled", r.ToUninstalled, "11875")
	equal(t, "discrepancy", r.Discrepancy, "625")
	if _, err := ReceiveTransfer(d("100"), d("101"), d("12000"), d("12000"), d("500")); err == nil {
		t.Error("receiving more than shipped must fail")
	}
}

func TestMovingAverage(t *testing.T) {
	s := Stock{}.Receive(d("3"), d("100"))
	var out, total decimal.Decimal
	for range 3 {
		var err error
		if s, out, err = s.Take(d("1")); err != nil {
			t.Fatal(err)
		}
		total = total.Add(out)
	}
	equal(t, "value issued", total, "100")
	equal(t, "value left", s.Value, "0")
	if _, _, err := s.Take(d("1")); !errors.Is(err, ErrInsufficientStock) {
		t.Errorf("err = %v, want ErrInsufficientStock", err)
	}
}

// TC-HR-026: แบบเหล็ก 100 ตร.ม. วันละ 10 บาท ตั้งแต่ 1 ถึง 16 พ.ย.
func TestRentalCharge(t *testing.T) {
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	equal(t, "rental", RentalCharge(d("100"), d("10"), from, from.AddDate(0, 0, 15)), "15000")
}
