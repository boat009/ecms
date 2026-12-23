package finance

import (
	"testing"

	"github.com/shopspring/decimal"
)

var d = decimal.RequireFromString

// FR-5.2: สัญญา 10M, EAC 8M, ต้นทุนเข้า POC 4M
func TestRecognize(t *testing.T) {
	r, err := Recognize(d("10000000"), d("8000000"), d("4000000"), d("5500000"))
	if err != nil {
		t.Fatal(err)
	}
	if !r.POCPct.Equal(d("50")) || !r.Revenue.Equal(d("5000000")) || !r.ContractBalance.Equal(d("-500000")) {
		t.Errorf("got %+v", r)
	}
	if _, err := Recognize(d("1"), d("0"), d("0"), d("0")); err == nil {
		t.Error("zero EAC must fail")
	}
}

// TC-ACC-021
func TestOnerousAdjustment(t *testing.T) {
	cases := []struct{ name, contract, eac, recognized, provision, want string }{
		{"ตั้งเพิ่มเฉพาะส่วนต่าง", "10000000", "10800000", "300000", "0", "500000"},
		{"ตั้งไว้ครบแล้ว", "10000000", "10800000", "300000", "500000", "0"},
		{"กลับมามีกำไร ต้องกลับรายการ", "11500000", "10800000", "0", "500000", "-500000"},
	}
	for _, c := range cases {
		if got := OnerousAdjustment(d(c.contract), d(c.eac), d(c.recognized), d(c.provision)); !got.Equal(d(c.want)) {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

// TC-AP-019
func TestWithinPriceTolerance(t *testing.T) {
	cases := []struct {
		received, invoiced string
		want               bool
	}{
		{"50000.00", "50000.40", true},
		{"50000.00", "50150.00", false},
		{"50000.00", "50100.00", true},
		{"50000.00", "49850.00", false},
		{"1000.00", "1005.01", false},
	}
	for _, c := range cases {
		if got := WithinPriceTolerance(d(c.received), d(c.invoiced), d("0.5"), d("100")); got != c.want {
			t.Errorf("received %s invoiced %s: got %v, want %v", c.received, c.invoiced, got, c.want)
		}
	}
}
