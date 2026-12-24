package subcon

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/cost"
	"ecms/backend/internal/finance"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/notify"
	"ecms/backend/internal/platform/valid"
)

// openIPC คือสถานะที่งวดยังไม่จบ สัญญาหนึ่งฉบับมีงวดค้างได้ครั้งละหนึ่งงวด ผลงานสะสมจึงไม่ทับกัน
var openIPC = []string{"DRAFT", "PENDING_APPROVAL", "RETURNED"}

var (
	errQCRequired = httpx.NewError(http.StatusUnprocessableEntity, "QC_REQUIRED", "ต้องมีผลตรวจ QC ของงวดงานนี้ที่ผ่านและ PM อนุมัติแล้ว จึงส่งเบิกงวดได้")
	errNCROpen    = httpx.NewError(http.StatusUnprocessableEntity, "NCR_OPEN", "สัญญานี้มี NCR ที่ยังไม่ปิด โปรดแก้ไขและให้ QC ปิด NCR ก่อนส่งเบิกงวด")
)

type IPCLineInput struct {
	ContractLineID uuid.UUID       `json:"contractLineId"`
	CumulativePct  decimal.Decimal `json:"cumulativePct"`
}

// IPCInput รับผลงานสะสมเป็นร้อยละ เพราะหน้างานผู้บันทึกไม่มีสิทธิ์เห็นมูลค่าสัญญา (SRS 2.2)
type IPCInput struct {
	ContractID   uuid.UUID      `json:"contractId"`
	InspectionID *uuid.UUID     `json:"inspectionId"`
	DocumentDate string         `json:"documentDate"`
	Note         string         `json:"note"`
	Lines        []IPCLineInput `json:"lines"`
	Version      int            `json:"version"`
}

func (in *IPCInput) validate() error {
	f := valid.Fields{}
	f.Check(in.ContractID != uuid.Nil, "contractId", "โปรดเลือกสัญญา")
	f.Check(valid.Date(in.DocumentDate) && in.DocumentDate <= db.Today(), "documentDate", "ต้องเป็นวันที่ไม่เกินวันนี้")
	in.Note = strings.TrimSpace(in.Note)
	f.Check(len([]rune(in.Note)) <= 500, "note", "ข้อความยาวเกิน 500 ตัวอักษร")
	f.Check(len(in.Lines) > 0, "lines", "ต้องมีผลงานอย่างน้อย 1 รายการ")
	seen := map[uuid.UUID]bool{}
	for i, l := range in.Lines {
		key := fmt.Sprintf("lines.%d.cumulativePct", i)
		f.Check(l.CumulativePct.Sign() > 0 && valid.Decimal(l.CumulativePct, 4) && l.CumulativePct.LessThanOrEqual(hundred), key, "ต้องมากกว่า 0 ไม่เกิน 100 และมีทศนิยมไม่เกิน 4 ตำแหน่ง")
		f.Check(!seen[l.ContractLineID], key, "มีรายการนี้แล้ว")
		seen[l.ContractLineID] = true
	}
	return f.Err()
}

// ---- อ่านข้อมูล

type IPCSummary struct {
	ID            uuid.UUID        `json:"id"`
	DocNo         string           `json:"docNo"`
	ContractID    uuid.UUID        `json:"contractId"`
	ContractDocNo string           `json:"contractDocNo"`
	ProjectCode   string           `json:"projectCode"`
	ProjectName   string           `json:"projectName"`
	VendorName    string           `json:"vendorName"`
	PeriodNo      int              `json:"periodNo"`
	DocumentDate  string           `json:"documentDate"`
	Gross         *decimal.Decimal `json:"gross"`
	Net           *decimal.Decimal `json:"net"`
	Status        string           `json:"status"`
	CreatedBy     string           `json:"createdBy"`
	CreatedAt     time.Time        `json:"createdAt"`
	CreatorID     uuid.UUID        `json:"-"`
}

const ipcSQL = `
	SELECT i.id, i.doc_no, c.id, c.doc_no, p.code, p.name, v.name, i.period_no, i.document_date::text, i.gross_amount, i.net_payable, i.status, u.display_name, i.created_at, i.created_by
	FROM subcon.ipcs i JOIN subcon.contracts c ON c.id = i.contract_id JOIN project.projects p ON p.id = i.project_id JOIN procurement.vendors v ON v.id = c.vendor_id JOIN iam.users u ON u.id = i.created_by`

func (s *Service) ListIPCs(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var out []IPCSummary
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[IPCSummary](ctx, tx, ipcSQL+` ORDER BY i.created_at DESC, i.id LIMIT 300`)
		return err
	})
	if err != nil {
		return err
	}
	if u.HidesCost {
		for i := range out {
			out[i].Gross, out[i].Net = nil, nil
		}
	}
	return httpx.JSON(w, http.StatusOK, out)
}

type IPCLine struct {
	ContractLineID uuid.UUID        `json:"contractLineId"`
	WBSCode        string           `json:"wbsCode"`
	Description    string           `json:"description"`
	CumulativePct  decimal.Decimal  `json:"cumulativePct"`
	Amount         *decimal.Decimal `json:"amount"`
}

type IPC struct {
	IPCSummary
	InspectionID    *uuid.UUID          `json:"inspectionId"`
	InspectionDocNo *string             `json:"inspectionDocNo"`
	Advance         *decimal.Decimal    `json:"advance"`
	Retention       *decimal.Decimal    `json:"retention"`
	VAT             *decimal.Decimal    `json:"vat"`
	WHT             *decimal.Decimal    `json:"wht"`
	PostingDate     *string             `json:"postingDate"`
	DueDate         *string             `json:"dueDate"`
	Note            string              `json:"note"`
	Version         int                 `json:"version"`
	Lines           []IPCLine           `json:"lines"`
	CanEdit         bool                `json:"canEdit"`
	Route           *approval.RouteView `json:"route"`
}

func (s *Service) GetIPC(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondIPC(w, r, http.StatusOK, id)
}

func (s *Service) respondIPC(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var d IPC
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		list, err := db.List[IPCSummary](ctx, tx, ipcSQL+` WHERE i.id = $1`, id)
		if err != nil {
			return err
		}
		if len(list) == 0 || !u.Can("subcon_ipc", "READ") && list[0].CreatorID != u.ID {
			return httpx.ErrNotFound
		}
		d.IPCSummary = list[0]
		if err := tx.QueryRow(ctx, `
			SELECT i.inspection_id, q.doc_no, i.advance_deduct, i.retention_deduct, i.vat_amount, i.wht_amount, i.posting_date::text, a.due_date::text, i.note, i.version
			FROM subcon.ipcs i LEFT JOIN site.inspection_requests q ON q.id = i.inspection_id LEFT JOIN finance.ap_invoices a ON a.ipc_id = i.id WHERE i.id = $1`, id).
			Scan(&d.InspectionID, &d.InspectionDocNo, &d.Advance, &d.Retention, &d.VAT, &d.WHT, &d.PostingDate, &d.DueDate, &d.Note, &d.Version); err != nil {
			return err
		}
		if d.Lines, err = db.List[IPCLine](ctx, tx, `
			SELECT l.id, w.code, l.description, x.cumulative_pct, x.amount FROM subcon.ipc_lines x JOIN subcon.contract_lines l ON l.id = x.contract_line_id
			JOIN project.wbs_codes w ON w.id = l.wbs_id WHERE x.ipc_id = $1 ORDER BY l.line_no`, id); err != nil {
			return err
		}
		d.CanEdit = (d.Status == "DRAFT" || d.Status == "RETURNED") && d.CreatorID == u.ID
		d.Route, err = approval.LatestRoute(ctx, tx, docIPC, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	if u.HidesCost {
		d.Gross, d.Net, d.Advance, d.Retention, d.VAT, d.WHT = nil, nil, nil, nil, nil, nil
		for i := range d.Lines {
			d.Lines[i].Amount = nil
		}
	}
	return httpx.JSON(w, status, d)
}

type BillableLine struct {
	ID           uuid.UUID        `json:"id"`
	WBSID        uuid.UUID        `json:"wbsId"`
	WBSCode      string           `json:"wbsCode"`
	Description  string           `json:"description"`
	CertifiedPct decimal.Decimal  `json:"certifiedPct"`
	Amount       *decimal.Decimal `json:"amount"`
	Certified    *decimal.Decimal `json:"certified"`
}

type BillableInspection struct {
	ID          uuid.UUID `json:"id"`
	DocNo       string    `json:"docNo"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
}

// Billable คือสัญญาที่ยังทำงานอยู่ ใช้เลือกในใบเบิกงวดและใบตรวจ QC โดยไม่เปิดเผยมูลค่าให้หน้างาน
type Billable struct {
	ID          uuid.UUID            `json:"id"`
	DocNo       string               `json:"docNo"`
	ProjectID   uuid.UUID            `json:"projectId"`
	ProjectCode string               `json:"projectCode"`
	VendorName  string               `json:"vendorName"`
	Scope       string               `json:"scope"`
	OpenIPC     bool                 `json:"openIpc"`
	OpenNCR     bool                 `json:"openNcr"`
	Lines       []BillableLine       `json:"lines"`
	Inspections []BillableInspection `json:"inspections"`
}

func (s *Service) ListBillable(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	out := []Billable{}
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		type head struct {
			ID                         uuid.UUID
			DocNo                      string
			ProjectID                  uuid.UUID
			ProjectCode, Vendor, Scope string
			OpenIPC, OpenNCR           bool
		}
		list, err := db.List[head](ctx, tx, `
			SELECT c.id, c.doc_no, p.id, p.code, v.name, c.scope, EXISTS (SELECT 1 FROM subcon.ipcs WHERE contract_id = c.id AND status = ANY ($1)),
			  EXISTS (SELECT 1 FROM site.inspection_requests WHERE contract_id = c.id AND status = 'NCR_OPEN')
			FROM subcon.contracts c JOIN project.projects p ON p.id = c.project_id JOIN procurement.vendors v ON v.id = c.vendor_id
			WHERE c.status IN ('APPROVED','PARTIALLY_CERTIFIED') ORDER BY p.code, c.doc_no`, openIPC)
		if err != nil {
			return err
		}
		for _, h := range list {
			b := Billable{ID: h.ID, DocNo: h.DocNo, ProjectID: h.ProjectID, ProjectCode: h.ProjectCode, VendorName: h.Vendor, Scope: h.Scope, OpenIPC: h.OpenIPC, OpenNCR: h.OpenNCR}
			if b.Lines, err = db.List[BillableLine](ctx, tx, `
				SELECT x.id, w.id, w.code, x.description, round(x.certified * 100 / x.amount, 4), x.amount, x.certified
				FROM (SELECT l.*, `+lineCertified+` AS certified FROM subcon.contract_lines l WHERE l.contract_id = $1) x JOIN project.wbs_codes w ON w.id = x.wbs_id ORDER BY x.line_no`, h.ID); err != nil {
				return err
			}
			if b.Inspections, err = db.List[BillableInspection](ctx, tx, `
				SELECT q.id, q.doc_no, q.description, q.status FROM site.inspection_requests q WHERE q.contract_id = $1 AND q.status IN ('QC_PASSED','NCR_CLOSED')
				  AND NOT EXISTS (SELECT 1 FROM subcon.ipcs i WHERE i.inspection_id = q.id AND i.status NOT IN ('REJECTED','CANCELLED','DRAFT','RETURNED')) ORDER BY q.doc_no DESC`, h.ID); err != nil {
				return err
			}
			if u.HidesCost {
				for i := range b.Lines {
					b.Lines[i].Amount, b.Lines[i].Certified = nil, nil
				}
			}
			out = append(out, b)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// ---- เขียนข้อมูล

type lockedIPC struct {
	ID, ContractID, ProjectID uuid.UUID
	InspectionID              *uuid.UUID
	DocNo, Status, Date       string
	PeriodNo, Version         int
	Creator                   uuid.UUID
	Amounts                   IPCAmounts
	Gross                     decimal.Decimal
}

// lockIPC ล็อกสัญญาก่อนใบเบิกงวดเสมอ
func lockIPC(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*lockedIPC, *lockedContract, error) {
	d := &lockedIPC{ID: id}
	err := tx.QueryRow(ctx, `SELECT contract_id FROM subcon.ipcs WHERE id = $1`, id).Scan(&d.ContractID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	c, err := lockContract(ctx, tx, d.ContractID)
	if err != nil {
		return nil, nil, err
	}
	err = tx.QueryRow(ctx, `
		SELECT project_id, inspection_id, doc_no, status, document_date::text, period_no, version, created_by, gross_amount, advance_deduct, retention_deduct, vat_amount, wht_amount, net_payable
		FROM subcon.ipcs WHERE id = $1 FOR UPDATE`, id).
		Scan(&d.ProjectID, &d.InspectionID, &d.DocNo, &d.Status, &d.Date, &d.PeriodNo, &d.Version, &d.Creator, &d.Gross,
			&d.Amounts.Advance, &d.Amounts.Retention, &d.Amounts.VAT, &d.Amounts.WHT, &d.Amounts.Net)
	return d, c, err
}

// openDraft ล็อกฉบับที่ผู้จัดทำยังแก้ได้
func openDraft(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID, version int) (*lockedIPC, *lockedContract, error) {
	d, c, err := lockIPC(ctx, tx, id)
	if err != nil {
		return nil, nil, err
	}
	if d.Creator != u.ID {
		return nil, nil, httpx.ErrForbidden
	}
	if d.Version != version || d.Status != "DRAFT" && d.Status != "RETURNED" {
		return nil, nil, httpx.ErrConflict
	}
	return d, c, nil
}

func (s *Service) CreateIPC(w http.ResponseWriter, r *http.Request) error {
	var in IPCInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	var id uuid.UUID
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, in, func() (id uuid.UUID, err error) {
			c, err := lockContract(ctx, tx, in.ContractID)
			if errors.Is(err, httpx.ErrNotFound) || err == nil && c.Status != "APPROVED" && c.Status != "PARTIALLY_CERTIFIED" {
				return id, httpx.Invalid(map[string]string{"contractId": "สัญญานี้ยังไม่อนุมัติหรือปิดแล้ว"})
			}
			if err != nil {
				return id, err
			}
			if err := noOpenIPC(ctx, tx, c.ID); err != nil {
				return id, err
			}
			docNo, err := db.NextDocNo(ctx, tx, "IPC")
			if err != nil {
				return id, err
			}
			// ยอดจริงคำนวณใน saveIPC
			if err := tx.QueryRow(ctx, `
				INSERT INTO subcon.ipcs (doc_no, contract_id, project_id, period_no, gross_amount, net_payable, document_date, created_by)
				SELECT $1, $2, $3, coalesce(max(period_no), 0) + 1, 1, 1, $4, $5 FROM subcon.ipcs WHERE contract_id = $2 RETURNING id`,
				docNo, c.ID, c.ProjectID, in.DocumentDate, u.ID).Scan(&id); err != nil {
				return id, err
			}
			if err := saveIPC(ctx, tx, id, c, in); err != nil {
				return id, err
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", docIPC, id.String(), map[string]any{"doc_no": docNo, "contract": c.DocNo})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondIPC(w, r, http.StatusCreated, id)
}

// saveIPC แปลงผลงานสะสมเป็นมูลค่างวด แล้วคำนวณเงินล่วงหน้า เงินประกัน VAT และ WHT
func saveIPC(ctx context.Context, tx pgx.Tx, id uuid.UUID, c *lockedContract, in IPCInput) error {
	f := valid.Fields{}
	gross, amounts := decimal.Zero, make([]decimal.Decimal, len(in.Lines))
	for i, l := range in.Lines {
		key := fmt.Sprintf("lines.%d.cumulativePct", i)
		at := slices.IndexFunc(c.Lines, func(x contractLine) bool { return x.ID == l.ContractLineID })
		if at < 0 {
			f.Check(false, key, "ไม่พบรายการนี้ในสัญญา")
			continue
		}
		line := c.Lines[at]
		amounts[i] = line.Amount.Mul(l.CumulativePct).Div(hundred).Round(2).Sub(line.Certified)
		f.Check(amounts[i].Sign() > 0, key, "ต้องมากกว่าผลงานที่รับรองแล้ว "+line.Certified.Mul(hundred).Div(line.Amount).Round(4).String()+"%")
		gross = gross.Add(amounts[i])
	}
	if in.InspectionID != nil {
		var own bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM site.inspection_requests WHERE id = $1 AND contract_id = $2)`, in.InspectionID, c.ID).Scan(&own); err != nil {
			return err
		}
		f.Check(own, "inspectionId", "ใบตรวจ QC นี้ไม่ใช่ของสัญญานี้")
	}
	if err := f.Err(); err != nil {
		return err
	}
	m, err := contractMoney(ctx, tx, c.ID)
	if err != nil {
		return err
	}
	a := CalculateIPC(gross, m.AdvanceLeft, c.Rates)
	if a.Net.Sign() <= 0 {
		return httpx.Invalid(map[string]string{"lines": "หักเงินล่วงหน้าและเงินประกันแล้วไม่เหลือยอดจ่าย โปรดรวมผลงานกับงวดถัดไป"})
	}
	_, err = tx.Exec(ctx, `
		UPDATE subcon.ipcs SET inspection_id = $2, document_date = $3, note = $4, gross_amount = $5, advance_deduct = $6, retention_deduct = $7, vat_amount = $8, wht_amount = $9, net_payable = $10,
		  version = version + 1 WHERE id = $1`, id, in.InspectionID, in.DocumentDate, in.Note, gross, a.Advance, a.Retention, a.VAT, a.WHT, a.Net)
	if db.Violates(err, "ipcs_inspection_once") {
		return httpx.Invalid(map[string]string{"inspectionId": "ใบตรวจ QC นี้ใช้กับงวดอื่นไปแล้ว"})
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM subcon.ipc_lines WHERE ipc_id = $1`, id); err != nil {
		return err
	}
	for i, l := range in.Lines {
		if _, err := tx.Exec(ctx, `INSERT INTO subcon.ipc_lines (ipc_id, contract_line_id, cumulative_pct, amount) VALUES ($1, $2, $3, $4)`, id, l.ContractLineID, l.CumulativePct, amounts[i]); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) UpdateIPC(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in IPCInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		d, c, err := openDraft(ctx, tx, u, id, in.Version)
		if err != nil {
			return err
		}
		if in.ContractID != c.ID {
			return httpx.Invalid(map[string]string{"contractId": "เปลี่ยนสัญญาไม่ได้"})
		}
		if err := saveIPC(ctx, tx, id, c, in); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docIPC, id.String(), map[string]any{"doc_no": d.DocNo})
	})
	if err != nil {
		return err
	}
	return s.respondIPC(w, r, http.StatusOK, id)
}

// checkQC บังคับ QC Sign-off ก่อนส่งเบิกงวด (FR-3.6 และ FR-6.1)
func checkQC(ctx context.Context, tx pgx.Tx, d *lockedIPC) error {
	var openNCR, passed bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM site.inspection_requests WHERE contract_id = $1 AND status = 'NCR_OPEN'),
		  EXISTS (SELECT 1 FROM site.inspection_requests WHERE id = $2 AND contract_id = $1 AND status IN ('QC_PASSED','NCR_CLOSED'))`, d.ContractID, d.InspectionID).Scan(&openNCR, &passed); err != nil {
		return err
	}
	if openNCR {
		return errNCROpen
	}
	if !passed {
		return errQCRequired
	}
	return nil
}

func (s *Service) SubmitIPC(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		d, c, err := openDraft(ctx, tx, u, id, version)
		if err != nil {
			return err
		}
		if err := checkQC(ctx, tx, d); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE subcon.ipcs SET status = 'PENDING_APPROVAL', version = version + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{DocType: docIPC, DocID: id, DocNo: d.DocNo, Title: fmt.Sprintf("เบิกงวดที่ %d %s ตาม %s", d.PeriodNo, c.Vendor, c.DocNo), Variant: "ANY",
			ProjectID: &d.ProjectID, Amount: d.Gross, RoutedAmount: d.Gross, CreatedBy: u.ID})
	})
	if err != nil {
		return err
	}
	return s.respondIPC(w, r, http.StatusOK, id)
}

func (s *Service) CancelIPC(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		d, _, err := openDraft(ctx, tx, u, id, version)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE subcon.ipcs SET status = 'CANCELLED', version = version + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "CANCEL", docIPC, id.String(), map[string]any{"doc_no": d.DocNo})
	})
	if err != nil {
		return err
	}
	return s.respondIPC(w, r, http.StatusOK, id)
}

// onIPCDecided เมื่ออนุมัติครบ ย้ายมูลค่างวดจาก Committed ไป Actual และตั้งเจ้าหนี้ใน transaction เดียวกัน
func (s *Service) onIPCDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, actor uuid.UUID) error {
	d, c, err := lockIPC(ctx, tx, id)
	if err != nil {
		return err
	}
	if outcome != approval.Approved {
		_, err := tx.Exec(ctx, `UPDATE subcon.ipcs SET status = $2, version = version + 1 WHERE id = $1`, id, outcome)
		return err
	}
	if err := checkQC(ctx, tx, d); err != nil {
		return err
	}
	posting, err := finance.PostingDate(ctx, tx, d.Date)
	if err != nil {
		return err
	}
	type share struct {
		WBSID  uuid.UUID
		Amount decimal.Decimal
	}
	shares, err := db.List[share](ctx, tx, `
		SELECT l.wbs_id, sum(x.amount) FROM subcon.ipc_lines x JOIN subcon.contract_lines l ON l.id = x.contract_line_id WHERE x.ipc_id = $1 GROUP BY 1 ORDER BY 1`, id)
	if err != nil {
		return err
	}
	for _, x := range shares {
		if _, err := cost.Post(ctx, tx, cost.Entry{ProjectID: c.ProjectID, WBSID: x.WBSID, Event: "CERTIFY", SourceType: docIPC, SourceID: id,
			Committed: x.Amount.Neg(), Actual: x.Amount, DocumentDate: d.Date, PostingDate: posting, By: actor}); err != nil {
			return err
		}
		if err := c.setCommitted(ctx, tx, x.WBSID, c.Committed[x.WBSID].Sub(x.Amount)); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE subcon.ipcs SET status = 'POSTED_TO_AP', posting_date = $2, version = version + 1 WHERE id = $1`, id, posting); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO finance.ap_invoices (vendor_id, project_id, invoice_no, ipc_id, net_amount, vat_amount, wht_amount, document_date, posting_date, due_date, match_status, created_by)
		SELECT v.id, $10, $2, $3, $4, $5, $6, $7::date, $8, $7::date + v.credit_days, 'MATCHED', $9 FROM procurement.vendors v WHERE v.id = $1`,
		c.VendorID, d.DocNo, id, d.Gross.Sub(d.Amounts.Advance).Sub(d.Amounts.Retention), d.Amounts.VAT, d.Amounts.WHT, d.Date, posting, actor, c.ProjectID); err != nil {
		return err
	}
	if c, err = lockContract(ctx, tx, c.ID); err != nil { // อ่านผลงานสะสมใหม่หลังรับรองงวดนี้
		return err
	}
	if err := c.setStatus(ctx, tx, c.progress()); err != nil {
		return err
	}
	if err := notify.Role(ctx, tx, "SENIOR_ACCOUNTANT", "IPC_POSTED", "ตั้งเจ้าหนี้จากใบเบิกงวดแล้ว "+d.DocNo, "/ipcs/"+id.String()); err != nil {
		return err
	}
	return audit.Write(ctx, tx, actor, "POST_TO_AP", docIPC, id.String(), map[string]any{"doc_no": d.DocNo, "gross": d.Gross, "net": d.Amounts.Net})
}
