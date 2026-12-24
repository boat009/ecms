// Package valid ตรวจข้อมูลนำเข้าและรวบรวมข้อผิดพลาดรายช่อง
package valid

import (
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/shopspring/decimal"

	"ecms/backend/internal/platform/httpx"
)

const maxText = 500

// Fields คือข้อผิดพลาดรายช่อง เก็บเฉพาะข้อแรกของแต่ละช่อง
type Fields map[string]string

func (f Fields) Check(ok bool, field, message string) {
	if _, seen := f[field]; !ok && !seen {
		f[field] = message
	}
}

// Text ตัดช่องว่างหัวท้าย แล้วบังคับว่าต้องไม่ว่าง
func (f Fields) Text(s *string, field, message string) {
	*s = strings.TrimSpace(*s)
	f.Check(*s != "", field, message)
	f.Check(utf8.RuneCountInString(*s) <= maxText, field, "ข้อความยาวเกิน 500 ตัวอักษร")
}

func (f Fields) Err() error {
	if len(f) == 0 {
		return nil
	}
	return httpx.Invalid(f)
}

// Decimal บอกว่าค่าไม่ติดลบ มีทศนิยมไม่เกินที่กำหนด และเก็บใน numeric(18, places) ได้
// ตรวจ exponent ก่อนเปรียบเทียบ เพราะค่าอย่าง 1e999999999 ใช้หน่วยความจำมหาศาลเมื่อขยาย
func Decimal(d decimal.Decimal, places int32) bool {
	if d.Exponent() > 18 || d.Exponent() < -30 || d.NumDigits() > 48 {
		return false
	}
	return d.Sign() >= 0 && d.Equal(d.Truncate(places)) && d.LessThan(decimal.New(1, 18-places))
}

func Date(s string) bool {
	_, err := time.Parse(time.DateOnly, s)
	return err == nil
}

var taxID = regexp.MustCompile(`^[0-9]{13}$`)

func TaxID(s string) bool { return taxID.MatchString(s) }
