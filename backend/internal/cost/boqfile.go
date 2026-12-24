package cost

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
	"github.com/xuri/excelize/v2"

	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/sheet"
)

var boqHeaders = []string{"รหัส WBS", "รหัสสินค้า", "รายการ", "หน่วย", "ปริมาณ", "ราคาเสนอขายรวม", "Control Budget รวม"}

// ชื่อหัวตารางที่ยอมรับ ตามลำดับเดียวกับ boqHeaders เทียบหลังตัดช่องว่างและตัวพิมพ์
var boqAliases = [][]string{
	{"รหัสwbs", "wbs", "wbscode"},
	{"รหัสสินค้า", "itemcode", "รหัสวัสดุ"},
	{"รายการ", "description", "รายละเอียด"},
	{"หน่วย", "unit"},
	{"ปริมาณ", "จำนวน", "qty", "quantity"},
	{"ราคาเสนอขายรวม", "ราคาเสนอขาย", "sellingamount"},
	{"controlbudgetรวม", "controlbudget", "controlamount", "งบควบคุม"},
}

// ParseBOQ อ่านไฟล์ .xlsx หรือ .csv แล้วคืนรายการให้ผู้ใช้ตรวจก่อนบันทึก ไม่เขียนฐานข้อมูล
// ถ้ามีบรรทัดผิดแม้บรรทัดเดียว จะคืนเฉพาะรายการข้อผิดพลาดและไม่นำเข้า (FR-0.1)
func (s *Service) ParseBOQ(w http.ResponseWriter, r *http.Request) error {
	rows, err := sheet.Read(w, r)
	if err != nil {
		return err
	}
	var c catalog
	if err := s.db.InTx(r.Context(), auth.Current(r.Context()).Scope, func(tx pgx.Tx) (err error) {
		c, err = loadCatalog(r.Context(), tx)
		return err
	}); err != nil {
		return err
	}
	lines, problems, err := parseBOQ(rows, c)
	if err != nil {
		return err
	}
	if len(problems) > 0 {
		lines = []BOQLine{}
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"lines": lines, "errors": problems})
}

func headerColumns(row []string) (cols [7]int, ok bool) {
	for i, names := range boqAliases {
		cols[i] = slices.IndexFunc(row, func(cell string) bool {
			return slices.Contains(names, strings.ToLower(strings.Join(strings.Fields(cell), "")))
		})
		if cols[i] < 0 && i != 1 { // รหัสสินค้าไม่บังคับ
			return cols, false
		}
	}
	return cols, true
}

func parseBOQ(rows [][]string, c catalog) ([]BOQLine, []sheet.FileError, error) {
	start, cols := -1, [7]int{}
	for i, row := range rows[:min(len(rows), 20)] {
		if found, ok := headerColumns(row); ok {
			start, cols = i+1, found
			break
		}
	}
	if start < 0 {
		return nil, nil, sheet.BadFile("ไม่พบหัวตาราง ต้องมีคอลัมน์ " + strings.Join(slices.Concat(boqHeaders[:1], boqHeaders[2:]), ", "))
	}
	lines, problems := []BOQLine{}, []sheet.FileError{}
	for i, row := range rows[start:] {
		if !slices.ContainsFunc(row, func(cell string) bool { return strings.TrimSpace(cell) != "" }) {
			continue
		}
		no := start + i + 1
		cell := func(k int) string {
			if cols[k] < 0 || cols[k] >= len(row) {
				return ""
			}
			return strings.TrimSpace(row[cols[k]])
		}
		number := func(k int, places int32) decimal.Decimal {
			d, err := decimal.NewFromString(strings.ReplaceAll(cell(k), ",", ""))
			if err != nil {
				problems = append(problems, sheet.FileError{Row: no, Message: boqHeaders[k] + " ต้องเป็นตัวเลข"})
				return decimal.Zero
			}
			if d.Exponent() < -30 || d.Exponent() > 18 {
				return d // ปล่อยให้ check ปฏิเสธ โดยไม่ปัดเลขที่ขยายแล้วกินหน่วยความจำ
			}
			return d.Round(places) // สูตรใน Excel ให้เศษทศนิยมยาว
		}
		l := BOQLine{WBSCode: cell(0), ItemCode: cell(1), Description: cell(2), Unit: cell(3)}
		before := len(problems)
		l.Qty = number(4, 4)
		badQty := len(problems) > before
		l.SellingAmount, l.ControlAmount = number(5, 2), number(6, 2)
		l.check(c, func(field, message string) {
			if field != "qty" || !badQty { // แจ้งไปแล้วว่าไม่ใช่ตัวเลข
				problems = append(problems, sheet.FileError{Row: no, Message: message})
			}
		})
		lines = append(lines, l)
		if len(lines) > maxBOQLines {
			return nil, nil, sheet.BadFile("ไฟล์มีเกิน 5,000 รายการ")
		}
	}
	if len(lines) == 0 {
		return nil, nil, sheet.BadFile("ไม่พบรายการใต้หัวตาราง")
	}
	return lines, problems, nil
}

// BOQTemplate คืนไฟล์ Excel เปล่าพร้อมรหัส WBS และรหัสสินค้าที่ใช้ได้
func (s *Service) BOQTemplate(w http.ResponseWriter, r *http.Request) error {
	type entry struct{ Code, Name, Unit string }
	var wbs, items []entry
	err := s.db.InTx(r.Context(), auth.Current(r.Context()).Scope, func(tx pgx.Tx) (err error) {
		if wbs, err = db.List[entry](r.Context(), tx, `SELECT code, name_th, '' FROM project.wbs_codes WHERE is_active ORDER BY code`); err != nil {
			return err
		}
		items, err = db.List[entry](r.Context(), tx, `SELECT code, trim(name || ' ' || spec), unit FROM inventory.items WHERE status = 'ACTIVE' ORDER BY code`)
		return err
	})
	if err != nil {
		return err
	}
	f := excelize.NewFile()
	defer f.Close()
	bold, err := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
	if err != nil {
		return err
	}
	addSheet := func(name string, header []string, rows []entry, width int) error {
		if _, err := f.NewSheet(name); err != nil {
			return err
		}
		if err := f.SetSheetRow(name, "A1", &header); err != nil {
			return err
		}
		if err := f.SetRowStyle(name, 1, 1, bold); err != nil {
			return err
		}
		if err := f.SetColWidth(name, "A", "G", 20); err != nil {
			return err
		}
		for i, e := range rows {
			values := []string{e.Code, e.Name, e.Unit}[:width]
			if err := f.SetSheetRow(name, fmt.Sprintf("A%d", i+2), &values); err != nil {
				return err
			}
		}
		return nil
	}
	if err := f.SetSheetName("Sheet1", "BOQ"); err != nil {
		return err
	}
	if err := errors.Join(addSheet("BOQ", boqHeaders, nil, 0), addSheet("WBS", []string{"รหัส", "ชื่อ"}, wbs, 2), addSheet("สินค้า", []string{"รหัส", "ชื่อ", "หน่วย"}, items, 3)); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="boq-template.xlsx"`)
	return f.Write(w)
}
