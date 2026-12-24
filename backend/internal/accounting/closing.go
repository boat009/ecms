package accounting

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/cost"
	"ecms/backend/internal/finance"
	"ecms/backend/internal/gl"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/notify"
	"ecms/backend/internal/platform/valid"
)

const (
	checkOK    = "OK"
	checkWarn  = "WARN"
	checkBlock = "BLOCK"
)

// ---- รายการงวด

type PeriodSummary struct {
	Period     string     `json:"period"`
	Status     string     `json:"status"`
	ClosedBy   *string    `json:"closedBy"`
	ClosedAt   *time.Time `json:"closedAt"`
	Recognized int        `json:"recognized"`
	ReopenID   *uuid.UUID `json:"reopenId"`
}

// เดือนที่ไม่มีแถวแต่เก่ากว่างวดที่ปิดแล้วแสดงเป็นปิด ให้ตรงกับ finance.Closed
const periodSQL = `
	SELECT m.period::text, coalesce(a.status, CASE WHEN EXISTS (SELECT 1 FROM finance.accounting_periods l WHERE l.period > m.period AND l.status = 'CLOSED') THEN 'CLOSED' ELSE 'OPEN' END),
	  u.display_name, a.closed_at, (SELECT count(*) FROM finance.revenue_recognitions r WHERE r.period = m.period),
	  (SELECT id FROM finance.period_reopens o WHERE o.period = m.period ORDER BY o.created_at DESC LIMIT 1)
	FROM (SELECT generate_series(least((SELECT min(period) FROM finance.accounting_periods), date_trunc('month', $1::date)::date - interval '5 months'), date_trunc('month', $1::date), interval '1 month')::date AS period) m
	LEFT JOIN finance.accounting_periods a ON a.period = m.period LEFT JOIN iam.users u ON u.id = a.closed_by`

func (s *Service) ListPeriods(w http.ResponseWriter, r *http.Request) error {
	return list[PeriodSummary](s, w, r, periodSQL+` ORDER BY m.period DESC`, db.Today())
}

// ---- ฐานรับรู้รายได้ของโครงการ

type ProjectPosition struct {
	ProjectID        uuid.UUID        `json:"projectId"`
	ProjectCode      string           `json:"projectCode"`
	ProjectName      string           `json:"projectName"`
	EACID            *uuid.UUID       `json:"eacId"`
	EACStatus        *string          `json:"eacStatus"`
	ContractValue    *decimal.Decimal `json:"contractValue"`
	EAC              *decimal.Decimal `json:"eac"`
	POCCost          decimal.Decimal  `json:"pocCost"`
	POCPct           *decimal.Decimal `json:"pocPct"`
	Revenue          *decimal.Decimal `json:"revenue"`
	Billing          decimal.Decimal  `json:"billing"`
	ContractBalance  *decimal.Decimal `json:"contractBalance"`
	PreviousRevenue  decimal.Decimal  `json:"previousRevenue"`
	RecognizedLoss   *decimal.Decimal `json:"recognizedLoss"`
	ProvisionBalance decimal.Decimal  `json:"provisionBalance"`
	State            string           `json:"state"` // NO_CONTRACT, EAC_MISSING, NOT_RUN, STALE หรือ DONE
	eacVersion       int
}

func (p ProjectPosition) loss() decimal.Decimal {
	return decimal.Max(p.POCCost.Sub(*p.Revenue), decimal.Zero)
}

// positions คำนวณฐานะของทุกโครงการที่เริ่มก่อนสิ้นงวดจากข้อมูลล่าสุด แล้วเทียบกับผลที่รันไว้
func positions(ctx context.Context, tx pgx.Tx, period string) ([]ProjectPosition, error) {
	rows, err := tx.Query(ctx, `
		SELECT p.id, p.code, p.name, e.id, e.status, e.version, (SELECT sum(actual_to_date + estimate_to_complete) FROM cost.eac_lines l WHERE l.eac_id = e.id),
		  coalesce((SELECT sum(b.gross_amount - b.advance_deduct) FROM finance.ar_billings b WHERE b.project_id = p.id AND b.kind <> 'RETENTION' AND b.status IN `+billedStatuses+` AND b.posting_date < $2::date), 0)
		    + coalesce((SELECT cumulative_billing + advance_balance FROM finance.opening_balances o WHERE o.project_id = p.id AND o.status = 'LOCKED' AND o.as_of < $2::date), 0),
		  coalesce((SELECT cumulative_revenue FROM finance.revenue_recognitions r WHERE r.project_id = p.id AND r.period < $1::date ORDER BY r.period DESC LIMIT 1),
		    (SELECT round(o.previous_poc_pct * c.original_value / 100, 2) FROM finance.opening_balances o JOIN project.client_contracts c ON c.project_id = o.project_id WHERE o.project_id = p.id AND o.status = 'LOCKED'), 0),
		  coalesce((SELECT sum(o.adjustment) FROM finance.onerous_provisions o JOIN finance.revenue_recognitions r ON r.id = o.recognition_id WHERE o.project_id = p.id AND o.status = 'APPROVED' AND r.period <= $1::date), 0)
		FROM project.projects p LEFT JOIN cost.eac_reviews e ON e.project_id = p.id AND e.period = $1::date
		WHERE p.status IN ('ACTIVE','ON_HOLD') AND coalesce(p.start_date, p.created_at::date) < $2::date ORDER BY p.code`, period, finance.PeriodEnd(period))
	if err != nil {
		return nil, err
	}
	out, err := pgx.AppendRows([]ProjectPosition{}, rows, func(row pgx.CollectableRow) (p ProjectPosition, err error) {
		var version *int
		err = row.Scan(&p.ProjectID, &p.ProjectCode, &p.ProjectName, &p.EACID, &p.EACStatus, &version, &p.EAC, &p.Billing, &p.PreviousRevenue, &p.ProvisionBalance)
		if version != nil {
			p.eacVersion = *version
		}
		return p, err
	})
	if err != nil {
		return nil, err
	}
	for i := range out {
		p := &out[i]
		if p.POCCost, err = cost.POCCost(ctx, tx, p.ProjectID, period); err != nil {
			return nil, err
		}
		if p.ContractValue, err = cost.ContractValue(ctx, tx, p.ProjectID); err != nil {
			return nil, err
		}
		if p.ContractValue == nil {
			p.State = "NO_CONTRACT"
			continue
		}
		if p.EACStatus == nil || *p.EACStatus != "APPROVED" {
			p.State, p.EAC = "EAC_MISSING", nil
			continue
		}
		rec, err := finance.Recognize(*p.ContractValue, *p.EAC, p.POCCost, p.Billing)
		if err != nil {
			return nil, err
		}
		p.POCPct, p.Revenue, p.ContractBalance = &rec.POCPct, &rec.Revenue, &rec.ContractBalance
		loss := p.loss()
		p.RecognizedLoss = &loss
		var same bool
		err = tx.QueryRow(ctx, `
			SELECT (eac_id, eac_version, contract_value, poc_cost, eac_amount, cumulative_billing) = ($3, $4, $5, $6, $7, $8) FROM finance.revenue_recognitions WHERE project_id = $1 AND period = $2`,
			p.ProjectID, period, p.EACID, p.eacVersion, p.ContractValue, p.POCCost, p.EAC, p.Billing).Scan(&same)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			p.State = "NOT_RUN"
		case err != nil:
			return nil, err
		case same:
			p.State = "DONE"
		default:
			p.State = "STALE"
		}
	}
	return out, nil
}

// ---- รายการตรวจก่อนปิดงวด

type Check struct {
	Code   string `json:"code"`
	Level  string `json:"level"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Link   string `json:"link"`
}

type ProvisionSummary struct {
	ID              uuid.UUID       `json:"id"`
	DocNo           string          `json:"docNo"`
	ProjectID       uuid.UUID       `json:"projectId"`
	ProjectCode     string          `json:"projectCode"`
	ProjectName     string          `json:"projectName"`
	Period          string          `json:"period"`
	ExpectedLoss    decimal.Decimal `json:"expectedLoss"`
	RecognizedLoss  decimal.Decimal `json:"recognizedLoss"`
	RequiredBalance decimal.Decimal `json:"requiredBalance"`
	Adjustment      decimal.Decimal `json:"adjustment"`
	Status          string          `json:"status"`
	CreatedBy       string          `json:"createdBy"`
	CreatedAt       time.Time       `json:"createdAt"`
}

const provisionSQL = `
	SELECT o.id, o.doc_no, p.id, p.code, p.name, r.period::text, o.expected_loss, o.recognized_loss, o.required_balance, o.adjustment, o.status, u.display_name, o.created_at
	FROM finance.onerous_provisions o JOIN finance.revenue_recognitions r ON r.id = o.recognition_id JOIN project.projects p ON p.id = o.project_id JOIN iam.users u ON u.id = o.created_by`

type PeriodECL struct {
	ProjectCode string          `json:"projectCode"`
	Bucket      string          `json:"bucket"`
	Exposure    decimal.Decimal `json:"exposure"`
	LossRate    decimal.Decimal `json:"lossRate"`
	Provision   decimal.Decimal `json:"provision"`
}

type Period struct {
	PeriodSummary
	Projects   []ProjectPosition  `json:"projects"`
	Checks     []Check            `json:"checks"`
	Provisions []ProvisionSummary `json:"provisions"`
	ECL        []PeriodECL        `json:"ecl"`
	Actions    []string           `json:"actions"`
}

func readPeriod(r *http.Request) (string, error) {
	period := r.PathValue("period")
	if !finance.ValidPeriod(period) {
		return "", httpx.ErrNotFound
	}
	return period, nil
}

func codes(list []ProjectPosition, states ...string) string {
	var out []string
	for _, p := range list {
		for _, state := range states {
			if p.State == state {
				out = append(out, p.ProjectCode)
			}
		}
	}
	return strings.Join(out, ", ")
}

func isPast(period string) bool { return finance.PeriodEnd(period) <= db.Today() }

// periodChecks ตรวจทุกเงื่อนไขก่อนปิดงวด รายการ BLOCK ต้องแก้ก่อน ส่วน WARN ให้ผู้จัดการบัญชีตัดสินใจเอง
func periodChecks(ctx context.Context, tx pgx.Tx, period string, list []ProjectPosition) ([]Check, error) {
	end := finance.PeriodEnd(period)
	var laterRun bool
	var earlier, pending, held, unbilled, uncounted, unposted int
	if err := tx.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM finance.accounting_periods WHERE period < $1::date AND status <> 'CLOSED'),
		  EXISTS (SELECT 1 FROM finance.revenue_recognitions WHERE period > $1::date),
		  (SELECT count(*) FROM core.approval_requests WHERE status = 'PENDING' AND submitted_at < $2::date AND doc_type NOT IN ('PERIOD_REOPEN','ONEROUS_PROVISION')),
		  (SELECT count(*) FROM finance.ap_invoices WHERE match_status = 'ON_HOLD_MATCH' AND posting_date < $2::date),
		  (SELECT count(*) FROM procurement.goods_receipts g WHERE g.kind = 'RECEIPT' AND g.status = 'POSTED' AND g.posting_date < $2::date AND NOT EXISTS (SELECT 1 FROM finance.invoice_receipts x WHERE x.gr_id = g.id)),
		  (SELECT count(*) FROM finance.petty_cash_funds f WHERE NOT EXISTS (SELECT 1 FROM finance.cash_counts c WHERE c.fund_id = f.id AND c.counted_on >= $1::date AND c.counted_on < $2::date)),
		  (SELECT count(*) FROM finance.journal_vouchers WHERE posting_date >= $1::date AND posting_date < $2::date AND status <> 'POSTED')`,
		period, end).Scan(&earlier, &laterRun, &pending, &held, &unbilled, &uncounted, &unposted); err != nil {
		return nil, err
	}
	var checks []Check
	add := func(ok bool, level, code, title, fine, detail, link string) {
		if ok {
			level, detail, link = checkOK, fine, ""
		}
		checks = append(checks, Check{code, level, title, detail, link})
	}
	add(isPast(period), checkBlock, "PAST", "เดือนสิ้นสุดแล้ว", "", "ปิดงวดได้เมื่อขึ้นเดือนใหม่แล้ว", "")
	add(earlier == 0, checkBlock, "PREVIOUS", "งวดก่อนหน้าปิดครบ", "", fmt.Sprintf("ยังมีงวดก่อนหน้าเปิดอยู่ %d งวด โปรดปิดตามลำดับ", earlier), "")

	missing := codes(list, "EAC_MISSING")
	level := checkBlock
	if laterRun { // งวดหลังรับรู้รายได้สะสมไปแล้ว งวดที่เปิดใหม่จึงไม่รันย้อน ผลต่างไปรวมในงวดล่าสุด
		level = checkWarn
	}
	add(missing == "", level, "EAC", "EAC ของเดือนนี้อนุมัติครบ", "", "ยังไม่มี EAC ที่อนุมัติ: "+missing, "/eac")
	stale := codes(list, "NOT_RUN", "STALE")
	add(stale == "", level, "RECOGNITION", "รับรู้รายได้ตรงกับข้อมูลล่าสุด", "", "ต้องรันรับรู้รายได้: "+stale, "")

	var problems []string
	for _, p := range list {
		if p.State == "DONE" && !finance.OnerousAdjustment(*p.ContractValue, *p.EAC, *p.RecognizedLoss, p.ProvisionBalance).IsZero() {
			problems = append(problems, p.ProjectCode)
		}
	}
	add(len(problems) == 0, level, "PROVISION", "สำรองขาดทุนอนุมัติครบ", "", "รออนุมัติหรือต้องรันใหม่: "+strings.Join(problems, ", "), "")

	none := codes(list, "NO_CONTRACT")
	add(none == "", checkWarn, "CONTRACT", "ทุกโครงการมีสัญญาที่อนุมัติแล้ว", "", "ไม่รับรู้รายได้ของ "+none+" เพราะยังไม่มีสัญญาที่อนุมัติ", "/contracts")
	add(pending == 0, checkWarn, "PENDING", "ไม่มีเอกสารรออนุมัติ", "", fmt.Sprintf("เอกสารที่ส่งก่อนสิ้นงวดยังรออนุมัติ %d ฉบับ ถ้าปิดงวดก่อนจะลงบัญชีในงวดปัจจุบัน", pending), "")
	add(held == 0, checkWarn, "HELD", "ไม่มีใบแจ้งหนี้ที่พักจ่าย", "", fmt.Sprintf("ใบแจ้งหนี้ไม่ผ่าน 3-Way Match %d ใบ", held), "/payables")
	add(unbilled == 0, checkWarn, "UNBILLED", "ใบรับของตั้งหนี้ครบ", "", fmt.Sprintf("รับของแล้วแต่ยังไม่ได้ใบแจ้งหนี้ %d ใบ", unbilled), "/payables/new")
	add(uncounted == 0, checkWarn, "CASH_COUNT", "ตรวจนับเงินสดย่อยครบ", "", fmt.Sprintf("ยังไม่ได้สุ่มตรวจนับเงินสดย่อยของเดือนนี้ %d โครงการ", uncounted), "/petty-cash/funds")
	add(unposted == 0, checkWarn, "GL", "ใบสำคัญบัญชีเข้า ERP ครบ", "", fmt.Sprintf("ใบสำคัญบัญชีของเดือนนี้ยังไม่เข้า ERP %d ใบ", unposted), "/gl")
	return checks, nil
}

func blocked(checks []Check) string {
	var out []string
	for _, c := range checks {
		if c.Level == checkBlock {
			out = append(out, c.Detail)
		}
	}
	return strings.Join(out, " / ")
}

func (s *Service) respondPeriod(w http.ResponseWriter, r *http.Request, period string) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	d := Period{Actions: []string{}}
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		found, err := db.List[PeriodSummary](ctx, tx, `SELECT * FROM (`+periodSQL+`) x WHERE x.period = $2`, db.Today(), period)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return httpx.ErrNotFound
		}
		d.PeriodSummary = found[0]
		if d.Projects, err = positions(ctx, tx, period); err != nil {
			return err
		}
		if d.Checks, err = periodChecks(ctx, tx, period, d.Projects); err != nil {
			return err
		}
		if d.Status == "CLOSED" { // แสดงตัวเลขที่ปิดไปแล้ว ไม่ใช่ข้อมูลล่าสุด
			d.Checks = []Check{}
			if err := closedPositions(ctx, tx, period, &d.Projects); err != nil {
				return err
			}
		}
		if d.Provisions, err = db.List[ProvisionSummary](ctx, tx, provisionSQL+` WHERE r.period = $1 ORDER BY p.code, o.created_at DESC`, period); err != nil {
			return err
		}
		if d.ECL, err = db.List[PeriodECL](ctx, tx, `
			SELECT p.code, e.aging_bucket, e.exposure, e.loss_rate, e.provision FROM finance.ecl_provisions e JOIN project.projects p ON p.id = e.project_id
			WHERE e.period = $1 ORDER BY p.code, array_position(ARRAY['CURRENT','D1_30','D31_60','D61_90','OVER_90'], e.aging_bucket)`, period); err != nil {
			return err
		}
		if d.Status == "CLOSED" {
			var waiting bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM finance.period_reopens WHERE period = $1 AND status = 'PENDING_APPROVAL')`, period).Scan(&waiting); err != nil {
				return err
			}
			if !waiting && u.HasRole("SENIOR_ACCOUNTANT", "ACCOUNTING_MANAGER") {
				d.Actions = append(d.Actions, "REOPEN")
			}
			return nil
		}
		if u.Can("closing", "CREATE") {
			d.Actions = append(d.Actions, "RECOGNIZE")
		}
		if u.Can("closing", "UPDATE") && blocked(d.Checks) == "" {
			d.Actions = append(d.Actions, "CLOSE")
		}
		return nil
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, d)
}

func closedPositions(ctx context.Context, tx pgx.Tx, period string, list *[]ProjectPosition) error {
	rows, err := tx.Query(ctx, `
		SELECT p.id, p.code, p.name, r.eac_id, r.contract_value, r.eac_amount, r.poc_cost, r.poc_pct, r.cumulative_revenue, r.cumulative_billing, r.contract_balance, greatest(r.poc_cost - r.cumulative_revenue, 0),
		  coalesce((SELECT cumulative_revenue FROM finance.revenue_recognitions e WHERE e.project_id = p.id AND e.period < r.period ORDER BY e.period DESC LIMIT 1),
		    (SELECT round(o.previous_poc_pct * c.original_value / 100, 2) FROM finance.opening_balances o JOIN project.client_contracts c ON c.project_id = o.project_id WHERE o.project_id = p.id AND o.status = 'LOCKED'), 0),
		  coalesce((SELECT sum(o.adjustment) FROM finance.onerous_provisions o JOIN finance.revenue_recognitions e ON e.id = o.recognition_id WHERE o.project_id = p.id AND o.status = 'APPROVED' AND e.period <= r.period), 0)
		FROM finance.revenue_recognitions r JOIN project.projects p ON p.id = r.project_id WHERE r.period = $1 ORDER BY p.code`, period)
	if err != nil {
		return err
	}
	*list, err = pgx.AppendRows([]ProjectPosition{}, rows, func(row pgx.CollectableRow) (p ProjectPosition, err error) {
		approved := approval.Approved
		p.State, p.EACStatus = "DONE", &approved
		err = row.Scan(&p.ProjectID, &p.ProjectCode, &p.ProjectName, &p.EACID, &p.ContractValue, &p.EAC, &p.POCCost, &p.POCPct, &p.Revenue, &p.Billing, &p.ContractBalance, &p.RecognizedLoss, &p.PreviousRevenue, &p.ProvisionBalance)
		return p, err
	})
	return err
}

func (s *Service) GetPeriod(w http.ResponseWriter, r *http.Request) error {
	period, err := readPeriod(r)
	if err != nil {
		return err
	}
	return s.respondPeriod(w, r, period)
}

// ---- รับรู้รายได้สิ้นเดือน

// Recognize รันรับรู้รายได้แบบ POC สำรองขาดทุน และ ECL ของงวด รันซ้ำได้จนกว่างวดจะปิด (FR-5.2, FR-5.3)
func (s *Service) Recognize(w http.ResponseWriter, r *http.Request) error {
	period, err := readPeriod(r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		if err := finance.LockPeriods(ctx, tx); err != nil {
			return err
		}
		if closed, err := finance.Closed(ctx, tx, period); err != nil || closed {
			return errOr(err, errPeriodClosed)
		}
		var later, earlier bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM finance.revenue_recognitions WHERE period > $1::date),
			  EXISTS (SELECT 1 FROM finance.accounting_periods WHERE period < $1::date AND status <> 'CLOSED')`, period).Scan(&later, &earlier); err != nil {
			return err
		}
		if later {
			return httpx.NewError(http.StatusUnprocessableEntity, "LATER_RECOGNIZED", "งวดหลังจากนี้รับรู้รายได้สะสมไปแล้ว ผลต่างของงวดนี้จะรวมในงวดล่าสุดเมื่อรันใหม่")
		}
		if earlier {
			return httpx.NewError(http.StatusUnprocessableEntity, "PREVIOUS_OPEN", "โปรดปิดงวดก่อนหน้าให้ครบก่อนรับรู้รายได้ของงวดนี้")
		}
		list, err := positions(ctx, tx, period)
		if err != nil {
			return err
		}
		if missing := codes(list, "EAC_MISSING"); missing != "" {
			return httpx.NewError(http.StatusUnprocessableEntity, "EAC_NOT_APPROVED", "ต้องทบทวนและอนุมัติ EAC ของเดือนนี้ให้ครบก่อน: "+missing)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO finance.accounting_periods (period) VALUES ($1) ON CONFLICT DO NOTHING`, period); err != nil {
			return err
		}
		count := 0
		for _, p := range list {
			if p.State == "NO_CONTRACT" {
				continue
			}
			count++
			if err := s.recognize(ctx, tx, u, period, p); err != nil {
				return err
			}
		}
		if err := saveECL(ctx, tx, period); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "RECOGNIZE", docPeriod, period, map[string]any{"projects": count})
	})
	if err != nil {
		return err
	}
	return s.respondPeriod(w, r, period)
}

func (s *Service) recognize(ctx context.Context, tx pgx.Tx, u *auth.User, period string, p ProjectPosition) error {
	var pending bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM finance.onerous_provisions WHERE project_id = $1 AND status = 'PENDING_APPROVAL')`, p.ProjectID).Scan(&pending); err != nil {
		return err
	}
	if pending {
		if p.State == "DONE" {
			return nil // รอผลอนุมัติของชุดตัวเลขเดิม
		}
		return httpx.NewError(http.StatusUnprocessableEntity, "PROVISION_PENDING", "สำรองขาดทุนของ "+p.ProjectCode+" กำลังรออนุมัติ โปรดรอผลก่อนรันใหม่")
	}
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO finance.revenue_recognitions (project_id, period, eac_id, eac_version, contract_value, poc_cost, eac_amount, poc_pct, cumulative_revenue, cumulative_billing, contract_balance, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		ON CONFLICT (project_id, period) DO UPDATE SET eac_id = excluded.eac_id, eac_version = excluded.eac_version, contract_value = excluded.contract_value, poc_cost = excluded.poc_cost,
		  eac_amount = excluded.eac_amount, poc_pct = excluded.poc_pct, cumulative_revenue = excluded.cumulative_revenue, cumulative_billing = excluded.cumulative_billing,
		  contract_balance = excluded.contract_balance, created_by = excluded.created_by, created_at = now()
		RETURNING id`,
		p.ProjectID, period, p.EACID, p.eacVersion, p.ContractValue, p.POCCost, p.EAC, p.POCPct, p.Revenue, p.Billing, p.ContractBalance, u.ID).Scan(&id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE finance.onerous_provisions SET status = 'SUPERSEDED' WHERE project_id = $1 AND status IN ('RETURNED','REJECTED')`, p.ProjectID); err != nil {
		return err
	}
	adjustment := finance.OnerousAdjustment(*p.ContractValue, *p.EAC, p.loss(), p.ProvisionBalance)
	if adjustment.IsZero() {
		return nil
	}
	docNo, err := db.NextDocNo(ctx, tx, "ONP")
	if err != nil {
		return err
	}
	var provision uuid.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO finance.onerous_provisions (doc_no, project_id, recognition_id, expected_loss, recognized_loss, required_balance, adjustment, status, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, 'PENDING_APPROVAL', $8) RETURNING id`,
		docNo, p.ProjectID, id, decimal.Max(p.EAC.Sub(*p.ContractValue), decimal.Zero), p.loss(), p.ProvisionBalance.Add(adjustment), adjustment, u.ID).Scan(&provision); err != nil {
		return err
	}
	title := "ตั้งสำรองสัญญาขาดทุน " + p.ProjectCode
	if adjustment.Sign() < 0 {
		title = "กลับรายการสำรองสัญญาขาดทุน " + p.ProjectCode
	}
	return s.approvals.Submit(ctx, tx, approval.Submission{DocType: docProvision, DocID: provision, DocNo: docNo, Title: title + " งวด " + period[:7], Variant: "ANY",
		ProjectID: &p.ProjectID, Amount: adjustment.Abs(), RoutedAmount: adjustment.Abs(), CreatedBy: u.ID})
}

// saveECL คำนวณค่าเผื่อผลขาดทุนด้านเครดิตรายโครงการจากลูกหนี้ ณ สิ้นงวด
func saveECL(ctx context.Context, tx pgx.Tx, period string) error {
	rows, err := receivables(ctx, tx, finance.PeriodEnd(period))
	if err != nil {
		return err
	}
	rates, err := lossRates(ctx, tx)
	if err != nil {
		return err
	}
	byProject := map[uuid.UUID][]AgingRow{}
	for _, r := range rows {
		byProject[r.ProjectID] = append(byProject[r.ProjectID], r)
	}
	b := &pgx.Batch{}
	b.Queue(`DELETE FROM finance.ecl_provisions WHERE period = $1`, period)
	for project, rows := range byProject {
		for _, x := range provisions(rows, rates) {
			if !x.Exposure.IsZero() {
				b.Queue(`INSERT INTO finance.ecl_provisions (period, project_id, aging_bucket, exposure, loss_rate, provision) VALUES ($1, $2, $3, $4, $5, $6)`, period, project, x.Bucket, x.Exposure, x.LossRate, x.Provision)
			}
		}
	}
	return tx.SendBatch(ctx, b).Close()
}

func (s *Service) onProvisionDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, _ uuid.UUID) error {
	_, err := tx.Exec(ctx, `UPDATE finance.onerous_provisions SET status = $2 WHERE id = $1`, id, outcome)
	return err
}

type Provision struct {
	ProvisionSummary
	ContractValue decimal.Decimal     `json:"contractValue"`
	EAC           decimal.Decimal     `json:"eac"`
	POCPct        decimal.Decimal     `json:"pocPct"`
	Route         *approval.RouteView `json:"route"`
}

func (s *Service) GetProvision(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	var d Provision
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		found, err := db.List[ProvisionSummary](ctx, tx, provisionSQL+` WHERE o.id = $1`, id)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return httpx.ErrNotFound
		}
		d.ProvisionSummary = found[0]
		if err := tx.QueryRow(ctx, `SELECT r.contract_value, r.eac_amount, r.poc_pct FROM finance.onerous_provisions o JOIN finance.revenue_recognitions r ON r.id = o.recognition_id WHERE o.id = $1`, id).
			Scan(&d.ContractValue, &d.EAC, &d.POCPct); err != nil {
			return err
		}
		d.Route, err = approval.LatestRoute(ctx, tx, docProvision, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, d)
}

// ---- ปิดและเปิดงวด

// ClosePeriod ล็อกงวดหลังผ่านทุกข้อที่บังคับ เอกสารที่ลงย้อนหลังจากนี้ใช้ posting_date ของวันที่บันทึก (FR-5.5)
func (s *Service) ClosePeriod(w http.ResponseWriter, r *http.Request) error {
	period, err := readPeriod(r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		if err := finance.LockPeriods(ctx, tx); err != nil {
			return err
		}
		if closed, err := finance.Closed(ctx, tx, period); err != nil || closed {
			return errOr(err, httpx.ErrConflict)
		}
		list, err := positions(ctx, tx, period)
		if err != nil {
			return err
		}
		checks, err := periodChecks(ctx, tx, period, list)
		if err != nil {
			return err
		}
		if reason := blocked(checks); reason != "" {
			return httpx.NewError(http.StatusUnprocessableEntity, "PERIOD_NOT_READY", reason)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO finance.accounting_periods (period, status, closed_by, closed_at) VALUES ($1, 'CLOSED', $2, now())
			ON CONFLICT (period) DO UPDATE SET status = 'CLOSED', closed_by = excluded.closed_by, closed_at = excluded.closed_at`, period, u.ID); err != nil {
			return err
		}
		if err := saveECL(ctx, tx, period); err != nil {
			return err
		}
		if _, err := gl.Generate(ctx, tx, period); err != nil {
			return err
		}
		warnings := []string{}
		for _, c := range checks {
			if c.Level == checkWarn {
				warnings = append(warnings, c.Detail)
			}
		}
		return audit.Write(ctx, tx, u.ID, "CLOSE", docPeriod, period, map[string]any{"warnings": warnings})
	})
	if err != nil {
		return err
	}
	return s.respondPeriod(w, r, period)
}

// RequestReopen ขอเปิดงวดที่ปิดแล้ว ต้องอนุมัติตาม TOA #25 ก่อนจึงลงบัญชีย้อนหลังได้
func (s *Service) RequestReopen(w http.ResponseWriter, r *http.Request) error {
	period, err := readPeriod(r)
	if err != nil {
		return err
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	f := valid.Fields{}
	f.Text(&in.Reason, "reason", "โปรดระบุเหตุผลที่ต้องเปิดงวด")
	if err := f.Err(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if !u.HasRole("SENIOR_ACCOUNTANT", "ACCOUNTING_MANAGER") {
		return httpx.ErrForbidden
	}
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		if err := finance.LockPeriods(ctx, tx); err != nil {
			return err
		}
		if closed, err := finance.Closed(ctx, tx, period); err != nil || !closed {
			return errOr(err, httpx.ErrConflict)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO finance.accounting_periods (period, status) VALUES ($1, 'CLOSED') ON CONFLICT DO NOTHING`, period); err != nil {
			return err
		}
		var id uuid.UUID
		err := tx.QueryRow(ctx, `INSERT INTO finance.period_reopens (period, reason, created_by) VALUES ($1, $2, $3) RETURNING id`, period, in.Reason, u.ID).Scan(&id)
		if db.Violates(err, "period_reopens_one_open") {
			return httpx.ErrConflict
		}
		if err != nil {
			return err
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{DocType: docReopen, DocID: id, DocNo: period[:7], Title: "เปิดงวดบัญชี " + period[:7], Variant: "ANY", CreatedBy: u.ID})
	})
	if err != nil {
		return err
	}
	return s.respondPeriod(w, r, period)
}

func (s *Service) onReopenDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, by uuid.UUID) error {
	if err := finance.LockPeriods(ctx, tx); err != nil {
		return err
	}
	var period string
	var creator uuid.UUID
	if err := tx.QueryRow(ctx, `UPDATE finance.period_reopens SET status = $2 WHERE id = $1 RETURNING period::text, created_by`, id, outcome).Scan(&period, &creator); err != nil || outcome != approval.Approved {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE finance.accounting_periods SET status = 'REOPENED' WHERE period = $1`, period); err != nil {
		return err
	}
	if err := notify.User(ctx, tx, creator, "PERIOD_REOPENED", "เปิดงวดบัญชี "+period[:7]+" แล้ว โปรดปิดงวดอีกครั้งเมื่อลงรายการเสร็จ", "/closing/"+period); err != nil {
		return err
	}
	return audit.Write(ctx, tx, by, "REOPEN", docPeriod, period, map[string]any{"request": id})
}

type Reopen struct {
	ID        uuid.UUID           `json:"id"`
	Period    string              `json:"period"`
	Reason    string              `json:"reason"`
	Status    string              `json:"status"`
	CreatedBy string              `json:"createdBy"`
	CreatedAt time.Time           `json:"createdAt"`
	Route     *approval.RouteView `json:"route"`
}

func (s *Service) GetReopen(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	var d Reopen
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT o.id, o.period::text, o.reason, o.status, u.display_name, o.created_at FROM finance.period_reopens o JOIN iam.users u ON u.id = o.created_by WHERE o.id = $1`, id).
			Scan(&d.ID, &d.Period, &d.Reason, &d.Status, &d.CreatedBy, &d.CreatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		}
		if err != nil {
			return err
		}
		d.Route, err = approval.LatestRoute(ctx, tx, docReopen, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, d)
}
