package schedule

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
	"github.com/xuri/excelize/v2"

	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/sheet"
)

var planHeaders = []string{"ลำดับ", "รหัส WBS", "ชื่องาน", "น้ำหนัก %", "วันเริ่ม", "วันเสร็จ", "งานก่อนหน้า"}

// ชื่อหัวตารางที่ยอมรับ ตามลำดับเดียวกับ planHeaders รวมชื่อคอลัมน์ที่ Microsoft Project ส่งออก
var planAliases = [][]string{
	{"ลำดับ", "ที่", "id", "no", "no."},
	{"รหัสwbs", "wbs", "wbscode"},
	{"ชื่องาน", "งาน", "name", "taskname", "task_name"},
	{"น้ำหนัก%", "น้ำหนัก", "weight", "weight%"},
	{"วันเริ่ม", "start", "start_date", "startdate"},
	{"วันเสร็จ", "finish", "finish_date", "finishdate", "end"},
	{"งานก่อนหน้า", "predecessors", "predecessor"},
}

func planColumns(row []string) (cols [7]int, ok bool) {
	for i, names := range planAliases {
		cols[i] = slices.IndexFunc(row, func(cell string) bool {
			return slices.Contains(names, strings.ToLower(strings.Join(strings.Fields(cell), "")))
		})
		if cols[i] < 0 && i != 0 && i != 6 { // ลำดับและงานก่อนหน้าไม่บังคับ
			return cols, false
		}
	}
	return cols, true
}

// parseDay รับวันที่จริงของ Excel, YYYY-MM-DD และ วัน/เดือน/ปี ทั้ง ค.ศ. และ พ.ศ.
func parseDay(text string) (string, bool) {
	if serial, err := strconv.ParseFloat(text, 64); err == nil {
		if serial < 1 || serial > 200000 {
			return "", false
		}
		day, err := excelize.ExcelDateToTime(serial, false)
		return day.Format(time.DateOnly), err == nil
	}
	text = commonEra(text)
	for _, layout := range []string{"2006-1-2", "2/1/2006"} {
		if day, err := time.Parse(layout, text); err == nil {
			return day.Format(time.DateOnly), true
		}
	}
	return "", false
}

// commonEra แปลงปี พ.ศ. เป็น ค.ศ. ก่อนอ่านวันที่ เพราะ 29 กุมภาพันธ์ พ.ศ. ไม่มีจริงในปี ค.ศ. เลขเดียวกัน
func commonEra(text string) string {
	parts := strings.FieldsFunc(text, func(r rune) bool { return r == '/' || r == '-' })
	if len(parts) != 3 {
		return text
	}
	for i, p := range parts {
		if year, err := strconv.Atoi(p); err == nil && year >= 2400 && year < 2700 {
			parts[i] = strconv.Itoa(year - 543)
		}
	}
	if len(parts[0]) == 4 {
		return strings.Join(parts, "-")
	}
	return strings.Join(parts, "/")
}

func parsePlan(rows [][]string, wbs map[string]uuid.UUID, current []TaskInput) ([]TaskInput, []sheet.FileError, error) {
	start, cols := -1, [7]int{}
	for i, row := range rows[:min(len(rows), 20)] {
		if found, ok := planColumns(row); ok {
			start, cols = i+1, found
			break
		}
	}
	if start < 0 {
		return nil, nil, sheet.BadFile("ไม่พบหัวตาราง ต้องมีคอลัมน์ " + strings.Join(planHeaders[1:6], ", "))
	}
	tasks, problems := []TaskInput{}, []sheet.FileError{}
	var rowNo []int
	var labels []string // เลขลำดับในไฟล์ อาจไม่เรียงต่อกันเมื่อส่งออกมาจากโปรแกรมอื่น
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
		t := TaskInput{WBSCode: cell(1), Name: cell(2), Predecessors: cell(6)}
		weight, err := decimal.NewFromString(strings.TrimSuffix(strings.ReplaceAll(cell(3), ",", ""), "%"))
		if err != nil {
			problems = append(problems, sheet.FileError{Row: no, Message: "น้ำหนักต้องเป็นตัวเลข"})
		} else if weight.Exponent() >= -30 && weight.Exponent() <= 18 {
			weight = weight.Round(4) // สูตรใน Excel ให้เศษทศนิยมยาว
		}
		t.WeightPct = weight
		t.PlannedStart, _ = parseDay(cell(4))
		t.PlannedFinish, _ = parseDay(cell(5))
		tasks, rowNo, labels = append(tasks, t), append(rowNo, no), append(labels, cell(0))
		if len(tasks) > maxTasks {
			return nil, nil, sheet.BadFile("ไฟล์มีเกิน 2,000 งาน")
		}
	}
	if len(tasks) == 0 {
		return nil, nil, sheet.BadFile("ไม่พบงานใต้หัวตาราง")
	}
	problems = append(problems, renumber(tasks, labels, rowNo)...)
	checkTasks(tasks, wbs, func(i int, _, message string) {
		problems = append(problems, sheet.FileError{Row: rowNo[i], Message: message})
	})
	matchTasks(tasks, current)
	return tasks, problems, nil
}

// renumber แปลงงานก่อนหน้าที่อ้างเลขลำดับในไฟล์ เป็นลำดับบรรทัด 1..n ที่ระบบใช้
func renumber(tasks []TaskInput, labels []string, rowNo []int) []sheet.FileError {
	position := map[string]int{}
	for i, label := range labels {
		if label == "" {
			return nil // ไม่มีคอลัมน์ลำดับ ถือว่าอ้างลำดับบรรทัดอยู่แล้ว
		}
		if _, dup := position[label]; dup {
			return []sheet.FileError{{Row: rowNo[i], Message: "ลำดับ " + label + " ซ้ำกับแถวอื่น"}}
		}
		position[label] = i + 1
	}
	var problems []sheet.FileError
	for i := range tasks {
		refs := strings.FieldsFunc(tasks[i].Predecessors, func(r rune) bool { return r == ',' || r == ';' })
		for k, ref := range refs {
			ref = strings.TrimSpace(ref)
			digits := len(ref) - len(strings.TrimLeft(ref, "0123456789"))
			to, ok := position[ref[:digits]]
			if !ok && digits > 0 {
				problems = append(problems, sheet.FileError{Row: rowNo[i], Message: "ไม่พบงานก่อนหน้าลำดับ " + ref[:digits] + " ในไฟล์"})
				refs = nil
				break
			}
			if digits > 0 {
				ref = strconv.Itoa(to) + ref[digits:]
			}
			refs[k] = ref
		}
		tasks[i].Predecessors = strings.Join(refs, ", ")
	}
	return problems
}

// matchTasks ผูกงานในไฟล์กับงานเดิมที่ WBS และชื่อตรงกัน เพื่อให้ความคืบหน้าติดมาด้วย ชื่อที่ซ้ำกันในไฟล์หรือในแผนเดิมไม่จับคู่
func matchTasks(tasks, current []TaskInput) {
	key := func(t TaskInput) string { return t.WBSCode + "\n" + strings.Join(strings.Fields(t.Name), " ") }
	count := map[string]int{}
	for _, t := range tasks {
		count[key(t)]++
	}
	ids := map[string]*uuid.UUID{}
	for _, t := range current {
		if _, dup := ids[key(t)]; dup {
			ids[key(t)] = nil
			continue
		}
		ids[key(t)] = t.ID
	}
	for i := range tasks {
		if k := key(tasks[i]); count[k] == 1 {
			tasks[i].ID = ids[k]
		}
	}
}

func queryProject(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(r.URL.Query().Get("projectId"))
	if err != nil {
		return id, httpx.Invalid(map[string]string{"projectId": "โปรดเลือกโครงการ"})
	}
	return id, nil
}

// ParsePlan อ่านไฟล์แล้วคืนงานให้ PM ตรวจก่อนบันทึก ไม่เขียนฐานข้อมูล ถ้ามีแถวผิดจะคืนเฉพาะรายการข้อผิดพลาด
func (s *Service) ParsePlan(w http.ResponseWriter, r *http.Request) error {
	project, err := queryProject(r)
	if err != nil {
		return err
	}
	rows, err := sheet.Read(w, r)
	if err != nil {
		return err
	}
	var tasks []TaskInput
	var problems []sheet.FileError
	err = s.db.InTx(r.Context(), auth.Current(r.Context()).Scope, func(tx pgx.Tx) error {
		wbs, err := loadWBS(r.Context(), tx)
		if err != nil {
			return err
		}
		current, err := currentTasks(r.Context(), tx, project)
		if err != nil {
			return err
		}
		tasks, problems, err = parsePlan(rows, wbs, current)
		return err
	})
	if err != nil {
		return err
	}
	if len(problems) > 0 {
		tasks = []TaskInput{}
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"tasks": tasks, "errors": problems})
}

// PlanTemplate คืนไฟล์ Excel ที่มีแผนปัจจุบันของโครงการ หรือตารางเปล่าถ้ายังไม่มีแผน
func (s *Service) PlanTemplate(w http.ResponseWriter, r *http.Request) error {
	project, err := queryProject(r)
	if err != nil {
		return err
	}
	var tasks []TaskInput
	var wbs map[string]uuid.UUID
	err = s.db.InTx(r.Context(), auth.Current(r.Context()).Scope, func(tx pgx.Tx) (err error) {
		if tasks, err = currentTasks(r.Context(), tx, project); err != nil {
			return err
		}
		wbs, err = loadWBS(r.Context(), tx)
		return err
	})
	if err != nil {
		return err
	}
	f := excelize.NewFile()
	defer f.Close()
	if err := writePlan(f, tasks, sortedCodes(wbs)); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="plan.xlsx"`)
	return f.Write(w)
}

func writePlan(f *excelize.File, tasks []TaskInput, codes []string) error {
	const name = "แผนงาน"
	if err := f.SetSheetName("Sheet1", name); err != nil {
		return err
	}
	bold, err := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
	if err != nil {
		return err
	}
	format := "yyyy-mm-dd"
	date, err := f.NewStyle(&excelize.Style{CustomNumFmt: &format})
	if err != nil {
		return err
	}
	if err := f.SetSheetRow(name, "A1", &planHeaders); err != nil {
		return err
	}
	for i, t := range tasks {
		start, _ := time.Parse(time.DateOnly, t.PlannedStart)
		finish, _ := time.Parse(time.DateOnly, t.PlannedFinish)
		row := []any{i + 1, t.WBSCode, t.Name, t.WeightPct.InexactFloat64(), start, finish, t.Predecessors}
		if err := f.SetSheetRow(name, fmt.Sprintf("A%d", i+2), &row); err != nil {
			return err
		}
	}
	if err := f.SetColStyle(name, "E:F", date); err != nil {
		return err
	}
	if err := f.SetRowStyle(name, 1, 1, bold); err != nil {
		return err
	}
	for col, width := range map[string]float64{"B": 14, "C": 45, "D": 12, "E": 14, "F": 14, "G": 18} {
		if err := f.SetColWidth(name, col, col, width); err != nil {
			return err
		}
	}
	if _, err := f.NewSheet("WBS"); err != nil {
		return err
	}
	return f.SetSheetCol("WBS", "A1", &codes)
}
