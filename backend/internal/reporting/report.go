// Package reporting สร้างรายงานตามงวดบัญชี (FR-8.1) ทุกรายงานคืนตารางรูปแบบเดียวกัน จึงใช้หน้าเว็บและ Excel ตัวเดียว
//
// ยอด ณ สิ้นงวดคิดจาก posting_date เสมอ รายงานของงวดที่ปิดแล้วจึงได้ตัวเลขเดิมทุกครั้ง
package reporting

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
	"github.com/xuri/excelize/v2"

	"ecms/backend/internal/auth"
	"ecms/backend/internal/finance"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
)

type Service struct{ db *db.DB }

func NewService(d *db.DB) *Service { return &Service{db: d} }

// Column คือหนึ่งคอลัมน์ Kind กำหนดรูปแบบการแสดงผล และ Sum คือรวมยอดท้ายตาราง
type Column struct {
	Label string `json:"label"`
	Kind  string `json:"kind"`
	Sum   bool   `json:"-"`
}

const (
	text  = "text"
	date  = "date"
	money = "money"
	qty   = "qty"
	pct   = "percent"
)

type Table struct {
	Title   string      `json:"title"`
	Note    string      `json:"note"`
	Columns []Column    `json:"columns"`
	Rows    [][]*string `json:"rows"`
	Total   []*string   `json:"total"` // ว่างเมื่อไม่มีคอลัมน์ที่รวมยอดได้
}

type Report struct {
	Code   string  `json:"code"`
	Title  string  `json:"title"`
	Period string  `json:"period"`
	Closed bool    `json:"closed"`
	Tables []Table `json:"tables"`
}

type Info struct {
	Code        string `json:"code"`
	Title       string `json:"title"`
	Description string `json:"description"`
	ByProject   bool   `json:"byProject"`
	Quarterly   bool   `json:"quarterly"`
}

type params struct {
	Period, End string // วันแรกของงวด และวันแรกหลังงวด
	Project     *uuid.UUID
	All         bool // ผู้เรียกเห็นทุกโครงการ
}

type definition struct {
	Info
	roles  []string
	tables func(p params) []query
}

// query ต้องคืนทุกคอลัมน์เป็น text และใช้พารามิเตอร์ $1 สิ้นงวด $2 โครงการ $3 ต้นงวด
type query struct {
	Table
	sql string
}

func catalog() []definition {
	control := []string{"MD", "CFO", "SENIOR_PM", "PM", "COST_CONTROL_MANAGER", "SENIOR_COST_ENGINEER", "ACCOUNTING_MANAGER", "SENIOR_ACCOUNTANT", "INTERNAL_AUDIT"}
	return []definition{
		{Info{"cost-status", "งบควบคุมเทียบต้นทุนราย WBS", "Control Budget เทียบ Committed, Uninstalled, Actual และ EAC", true, false}, control, costStatus},
		{Info{"wip", "งานระหว่างก่อสร้างและการรับรู้รายได้", "มูลค่าสัญญา ต้นทุนสะสม POC รายได้ การวางบิล และสำรองขาดทุน", true, false}, control, wip},
		{Info{"in-transit", "ของระหว่างทาง ณ สิ้นงวด", "ใบโอนที่ออกจากต้นทางแล้วแต่ปลายทางยังไม่รับ", true, false}, append(control, "WAREHOUSE_MANAGER"), inTransit},
		{Info{"inventory-aging", "อายุสินค้าและค่าเผื่อมูลค่าลดลง", "มูลค่าสต็อกแยกตามอายุ พร้อมค่าเผื่อตาม TAS 2", true, false}, append(control, "WAREHOUSE_MANAGER"), inventoryAging},
		{Info{"equipment", "ที่ตั้งและการใช้อุปกรณ์หมุนเวียน", "อุปกรณ์อยู่ที่ใด ใช้งานกี่วัน และค่าเช่าภายในของงวด", true, false}, append(control, "WAREHOUSE_MANAGER"), equipment},
		{Info{"trial-balance", "งบทดลองจากใบสำคัญบัญชี", "ยอดเดบิตและเครดิตรายบัญชี พร้อมกระทบกับทะเบียนย่อย", false, false}, []string{"MD", "CFO", "ACCOUNTING_MANAGER", "SENIOR_ACCOUNTANT", "INTERNAL_AUDIT"}, trialBalance},
		{Info{"md-documents", "เอกสารที่ MD จัดทำเอง", "รายไตรมาส สำหรับคณะกรรมการตรวจสอบ (SRS 6.2)", false, true}, []string{"INTERNAL_AUDIT"}, mdDocuments},
	}
}

func (d definition) allowed(u *auth.User) bool { return !u.HidesCost && u.HasRole(d.roles...) }

func (s *Service) List(w http.ResponseWriter, r *http.Request) error {
	out := []Info{}
	for _, d := range catalog() {
		if d.allowed(auth.Current(r.Context())) {
			out = append(out, d.Info)
		}
	}
	return httpx.JSON(w, http.StatusOK, out)
}

func (s *Service) build(r *http.Request) (out Report, err error) {
	ctx, u := r.Context(), auth.Current(r.Context())
	list := catalog()
	i := slices.IndexFunc(list, func(d definition) bool { return d.Code == r.PathValue("code") })
	if i < 0 {
		return out, httpx.ErrNotFound
	}
	d := list[i]
	if !d.allowed(u) {
		return out, httpx.ErrForbidden
	}
	p := params{Period: r.URL.Query().Get("period"), All: u.Scope.AllProjects}
	if !finance.ValidPeriod(p.Period) {
		return out, httpx.Invalid(map[string]string{"period": "เลือกเดือนที่ไม่เกินเดือนปัจจุบัน"})
	}
	if v := r.URL.Query().Get("projectId"); v != "" && d.ByProject {
		id, err := uuid.Parse(v)
		if err != nil || !u.Scope.Includes(id) {
			return out, httpx.ErrNotFound
		}
		p.Project = &id
	}
	p.End = finance.PeriodEnd(p.Period)
	out = Report{Code: d.Code, Title: d.Title, Period: p.Period}
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		if out.Closed, err = finance.Closed(ctx, tx, p.Period); err != nil {
			return err
		}
		for _, q := range d.tables(p) {
			if err := q.run(ctx, tx, p); err != nil {
				return fmt.Errorf("report %s: %w", d.Code, err)
			}
			out.Tables = append(out.Tables, q.Table)
		}
		return nil
	})
	return out, err
}

func (q *query) run(ctx context.Context, tx pgx.Tx, p params) error {
	// ทุกพารามิเตอร์ต้องมีชนิด แม้บางรายงานใช้ไม่ครบ
	rows, err := tx.Query(ctx, `WITH p AS (SELECT $1::date AS until, $2::uuid AS project, $3::date AS start) `+q.sql, p.End, p.Project, p.Period)
	if err != nil {
		return err
	}
	q.Rows, err = pgx.AppendRows([][]*string{}, rows, func(row pgx.CollectableRow) ([]*string, error) {
		values := make([]*string, len(q.Columns))
		dest := make([]any, len(values))
		for i := range values {
			dest[i] = &values[i]
		}
		return values, row.Scan(dest...)
	})
	if err != nil || !slices.ContainsFunc(q.Columns, func(c Column) bool { return c.Sum }) {
		return err
	}
	q.Total = make([]*string, len(q.Columns))
	for i, c := range q.Columns {
		if !c.Sum {
			continue
		}
		sum, found := decimal.Zero, false
		for _, row := range q.Rows {
			if row[i] != nil {
				v, err := decimal.NewFromString(*row[i])
				if err != nil {
					return err
				}
				sum, found = sum.Add(v), true
			}
		}
		// ทั้งคอลัมน์ว่างแปลว่ายังไม่มีข้อมูล ไม่ใช่ศูนย์
		if found {
			v := sum.StringFixed(2)
			q.Total[i] = &v
		}
	}
	return nil
}

func (s *Service) Get(w http.ResponseWriter, r *http.Request) error {
	out, err := s.build(r)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// Download ส่งรายงานเดียวกันเป็น Excel ตัวเลขเป็นเซลล์ตัวเลขเพื่อให้คำนวณต่อได้
func (s *Service) Download(w http.ResponseWriter, r *http.Request) error {
	out, err := s.build(r)
	if err != nil {
		return err
	}
	f := excelize.NewFile()
	defer f.Close()
	if err := out.write(f); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="`+out.Code+"-"+out.Period[:7]+`.xlsx"`)
	if err := f.Write(w); err != nil {
		slog.WarnContext(r.Context(), "write report", "error", err)
	}
	return nil
}

func (out Report) write(f *excelize.File) error {
	name := f.GetSheetName(0)
	bold, err := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
	if err != nil {
		return err
	}
	formats := map[string]string{money: "#,##0.00", qty: "#,##0.####", pct: "0.00"}
	styles := map[string]int{}
	for kind, format := range formats {
		if styles[kind], err = f.NewStyle(&excelize.Style{CustomNumFmt: &format}); err != nil {
			return err
		}
	}
	state := "งวดยังไม่ปิด ตัวเลขเปลี่ยนได้"
	if out.Closed {
		state = "งวดปิดแล้ว"
	}
	row, width := 1, 1
	line := func(values []any, style int) error {
		cell := fmt.Sprintf("A%d", row)
		if err := f.SetSheetRow(name, cell, &values); err != nil {
			return err
		}
		if style != 0 {
			if err := f.SetRowStyle(name, row, row, style); err != nil {
				return err
			}
		}
		row++
		return nil
	}
	if err := cmp.Or(line([]any{out.Title}, bold), line([]any{"งวด " + out.Period[:7], state}, 0)); err != nil {
		return err
	}
	for _, t := range out.Tables {
		row++
		width = max(width, len(t.Columns))
		header := make([]any, len(t.Columns))
		for i, c := range t.Columns {
			header[i] = c.Label
			if c.Kind == pct {
				header[i] = c.Label + " (%)"
			}
		}
		if err := cmp.Or(line([]any{t.Title}, bold), line(header, bold)); err != nil {
			return err
		}
		first := row
		body := t.Rows
		if t.Total != nil {
			body = append(slices.Clone(body), t.Total)
		}
		for n, values := range body {
			cells := make([]any, len(values))
			for i, v := range values {
				if v == nil {
					continue
				}
				cells[i] = *v
				if styles[t.Columns[i].Kind] != 0 {
					d, err := decimal.NewFromString(*v)
					if err != nil {
						return err
					}
					cells[i] = d.InexactFloat64()
				}
			}
			if n == len(t.Rows) {
				cells[0] = "รวม"
			}
			if err := line(cells, 0); err != nil {
				return err
			}
		}
		for i, c := range t.Columns {
			if styles[c.Kind] == 0 || row == first {
				continue
			}
			col, err := excelize.ColumnNumberToName(i + 1)
			if err != nil {
				return err
			}
			if err := f.SetCellStyle(name, fmt.Sprintf("%s%d", col, first), fmt.Sprintf("%s%d", col, row-1), styles[c.Kind]); err != nil {
				return err
			}
		}
	}
	last, err := excelize.ColumnNumberToName(width)
	if err != nil {
		return err
	}
	return f.SetColWidth(name, "A", last, 20)
}
