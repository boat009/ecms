// Package site ดูแลงานคุณภาพ ความปลอดภัย และเวลาแรงงานหน้างาน
package site

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/blob"
	"ecms/backend/internal/platform/crypt"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/notify"
	"ecms/backend/internal/platform/valid"
)

const (
	docInspection = "INSPECTION"
	docSafety     = "SAFETY_REPORT"
	docTimesheet  = "TIMESHEET"

	// PurposeConsumableReturn และ PurposeEquipmentReturn เกิดจากใบคืนคลัง HQ เท่านั้น
	PurposeConsumableReturn = "CONSUMABLE_RETURN"
	PurposeEquipmentReturn  = "EQUIPMENT_RETURN"
)

type Service struct {
	db        *db.DB
	approvals *approval.Service
	photos    blob.Store
	keys      *crypt.Keyring
}

func NewService(d *db.DB, a *approval.Service, photos blob.Store, keys *crypt.Keyring) *Service {
	s := &Service{db: d, approvals: a, photos: photos, keys: keys}
	a.Handle(docInspection, s.onInspectionDecided)
	a.Handle(docTimesheet, s.onTimesheetDecided)
	return s
}

// InspectReturn บันทึกผลประเมินสภาพของก่อนส่งคืนคลัง HQ (FR-3.7, FR-6.1 และ FR-6.2) ผลนี้ใช้กับใบคืนใบเดียว จึงไม่ต้องให้ PM อนุมัติและไม่เปิด NCR
func InspectReturn(ctx context.Context, tx pgx.Tx, purpose, returnDocNo string, project uuid.UUID, wbs *uuid.UUID, passed bool, note string, inspector, requester uuid.UUID) (id uuid.UUID, err error) {
	docNo, err := db.NextDocNo(ctx, tx, "IR")
	if err != nil {
		return id, err
	}
	result, status := "FAILED", "RETURNED"
	if passed {
		result, status = "PASSED", "QC_PASSED"
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO site.inspection_requests (doc_no, project_id, purpose, wbs_id, description, result, status, note, inspected_by, inspected_at, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, now(), $10) RETURNING id`, docNo, project, purpose, wbs, "ใบคืน "+returnDocNo, result, status, note, inspector, requester).Scan(&id)
	return id, err
}

// InspectionInput ตรวจงานผู้รับเหมาช่วงต้องอ้างสัญญา ส่วนการตรวจสเปกวัสดุต้องอ้าง WBS
type InspectionInput struct {
	Purpose     string     `json:"purpose"`
	ProjectID   uuid.UUID  `json:"projectId"`
	ContractID  *uuid.UUID `json:"contractId"`
	WBSID       *uuid.UUID `json:"wbsId"`
	Description string     `json:"description"`
	Result      string     `json:"result"`
	Note        string     `json:"note"`
	Version     int        `json:"version"`
}

func (in *InspectionInput) validate() error {
	f := valid.Fields{}
	f.Check(in.Purpose == "SUBCON_WORK" || in.Purpose == "MATERIAL_SPEC", "purpose", "โปรดเลือกประเภทการตรวจ")
	f.Check(in.ProjectID != uuid.Nil, "projectId", "โปรดเลือกโครงการ")
	if in.Purpose == "SUBCON_WORK" {
		f.Check(in.ContractID != nil, "contractId", "โปรดเลือกสัญญาผู้รับเหมาช่วง")
	} else {
		in.ContractID = nil
		f.Check(in.WBSID != nil, "wbsId", "โปรดเลือก WBS")
	}
	f.Text(&in.Description, "description", "โปรดระบุงานหรือพื้นที่ที่ตรวจ")
	f.Check(in.Result == "PASSED" || in.Result == "FAILED", "result", "โปรดเลือกผลตรวจ")
	in.Note = strings.TrimSpace(in.Note)
	f.Check(in.Result != "FAILED" || in.Note != "", "note", "โปรดระบุสิ่งที่ไม่ผ่าน ใช้เปิด NCR")
	f.Check(len([]rune(in.Note)) <= 500, "note", "ข้อความยาวเกิน 500 ตัวอักษร")
	return f.Err()
}

// ---- อ่านข้อมูล

type InspectionSummary struct {
	ID            uuid.UUID  `json:"id"`
	DocNo         string     `json:"docNo"`
	ProjectID     uuid.UUID  `json:"projectId"`
	ProjectCode   string     `json:"projectCode"`
	ProjectName   string     `json:"projectName"`
	Purpose       string     `json:"purpose"`
	ContractID    *uuid.UUID `json:"contractId"`
	ContractDocNo *string    `json:"contractDocNo"`
	VendorName    *string    `json:"vendorName"`
	WBSID         *uuid.UUID `json:"wbsId"`
	WBSCode       *string    `json:"wbsCode"`
	Description   string     `json:"description"`
	Result        *string    `json:"result"`
	Status        string     `json:"status"`
	InspectedBy   *string    `json:"inspectedBy"`
	InspectedAt   *time.Time `json:"inspectedAt"`
	CreatorID     uuid.UUID  `json:"-"`
}

const inspectionSQL = `
	SELECT q.id, q.doc_no, p.id, p.code, p.name, q.purpose, c.id, c.doc_no, v.name, w.id, w.code, q.description, q.result, q.status, u.display_name, q.inspected_at, q.created_by
	FROM site.inspection_requests q JOIN project.projects p ON p.id = q.project_id LEFT JOIN subcon.contracts c ON c.id = q.contract_id LEFT JOIN procurement.vendors v ON v.id = c.vendor_id
	LEFT JOIN project.wbs_codes w ON w.id = q.wbs_id LEFT JOIN iam.users u ON u.id = q.inspected_by`

func (s *Service) ListInspections(w http.ResponseWriter, r *http.Request) error {
	var out []InspectionSummary
	err := s.db.InTx(r.Context(), auth.Current(r.Context()).Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[InspectionSummary](r.Context(), tx, inspectionSQL+` ORDER BY q.status <> 'NCR_OPEN', q.created_at DESC, q.id LIMIT 300`)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

type NCR struct {
	Description      string     `json:"description"`
	OpenedAt         time.Time  `json:"openedAt"`
	CorrectiveAction *string    `json:"correctiveAction"`
	ClosedBy         *string    `json:"closedBy"`
	ClosedAt         *time.Time `json:"closedAt"`
}

type Inspection struct {
	InspectionSummary
	Note    string              `json:"note"`
	Version int                 `json:"version"`
	NCR     *NCR                `json:"ncr"`
	Photos  []Photo             `json:"photos"`
	Actions []string            `json:"actions"`
	Route   *approval.RouteView `json:"route"`
}

func (s *Service) GetInspection(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondInspection(w, r, http.StatusOK, id)
}

func (s *Service) respondInspection(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var d Inspection
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		list, err := db.List[InspectionSummary](ctx, tx, inspectionSQL+` WHERE q.id = $1`, id)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return httpx.ErrNotFound
		}
		d.InspectionSummary = list[0]
		if err := tx.QueryRow(ctx, `SELECT note, version FROM site.inspection_requests WHERE id = $1`, id).Scan(&d.Note, &d.Version); err != nil {
			return err
		}
		ncrs, err := db.List[NCR](ctx, tx, `
			SELECT n.description, n.opened_at, n.corrective_action, u.display_name, n.closed_at FROM site.ncrs n LEFT JOIN iam.users u ON u.id = n.closed_by WHERE n.inspection_id = $1`, id)
		if err != nil {
			return err
		}
		if len(ncrs) > 0 {
			d.NCR = &ncrs[0]
		}
		if d.Photos, err = listPhotos(ctx, tx, "inspection_id", id, d.CreatorID == u.ID || u.Can("inspection", "APPROVE")); err != nil {
			return err
		}
		d.Actions = []string{}
		if d.CreatorID == u.ID && u.Can("inspection", "UPDATE") && inspectionEditable(d.Purpose, d.Status) {
			d.Actions = append(d.Actions, "EDIT", "SUBMIT")
		}
		if d.Status == "NCR_OPEN" && u.Can("inspection", "UPDATE") {
			d.Actions = append(d.Actions, "CLOSE_NCR")
		}
		d.Route, err = approval.LatestRoute(ctx, tx, docInspection, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, status, d)
}

func inspectionEditable(purpose, status string) bool {
	return purpose != PurposeConsumableReturn && purpose != PurposeEquipmentReturn && (status == "DRAFT" || status == "RETURNED")
}

// ---- เขียนข้อมูล

type lockedInspection struct {
	ProjectID, Creator             uuid.UUID
	DocNo, Purpose, Status, Result string
	Description, Note              string
	Version                        int
}

func lockInspection(ctx context.Context, tx pgx.Tx, id uuid.UUID) (d lockedInspection, err error) {
	err = tx.QueryRow(ctx, `
		SELECT project_id, created_by, doc_no, purpose, status, coalesce(result, ''), description, note, version FROM site.inspection_requests WHERE id = $1 FOR UPDATE`, id).
		Scan(&d.ProjectID, &d.Creator, &d.DocNo, &d.Purpose, &d.Status, &d.Result, &d.Description, &d.Note, &d.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		err = httpx.ErrNotFound
	}
	return d, err
}

// draftInspection ล็อกฉบับที่ผู้ตรวจยังแก้ได้
func draftInspection(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID) (lockedInspection, error) {
	d, err := lockInspection(ctx, tx, id)
	switch {
	case err != nil:
		return d, err
	case d.Creator != u.ID:
		return d, httpx.ErrForbidden
	case !inspectionEditable(d.Purpose, d.Status):
		return d, httpx.ErrConflict
	}
	return d, nil
}

func (in *InspectionInput) check(ctx context.Context, tx pgx.Tx) error {
	var project, contract, wbs bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM project.projects WHERE id = $1 AND status <> 'CLOSED'),
		  EXISTS (SELECT 1 FROM subcon.contracts WHERE id = $2 AND project_id = $1 AND status IN ('APPROVED','PARTIALLY_CERTIFIED')),
		  EXISTS (SELECT 1 FROM cost.project_budgets WHERE project_id = $1 AND wbs_id = $3)`, in.ProjectID, in.ContractID, in.WBSID).Scan(&project, &contract, &wbs); err != nil {
		return err
	}
	f := valid.Fields{}
	f.Check(project, "projectId", "ไม่พบโครงการนี้หรือโครงการปิดแล้ว")
	f.Check(in.ContractID == nil || contract, "contractId", "สัญญานี้ยังไม่อนุมัติ ปิดแล้ว หรือไม่ใช่ของโครงการนี้")
	f.Check(in.WBSID == nil || wbs, "wbsId", "WBS นี้ยังไม่มี Control Budget ในโครงการ")
	return f.Err()
}

func (s *Service) CreateInspection(w http.ResponseWriter, r *http.Request) error {
	var in InspectionInput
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
			if err := in.check(ctx, tx); err != nil {
				return id, err
			}
			docNo, err := db.NextDocNo(ctx, tx, "IR")
			if err != nil {
				return id, err
			}
			if err := tx.QueryRow(ctx, `
				INSERT INTO site.inspection_requests (doc_no, project_id, purpose, contract_id, wbs_id, description, result, note, inspected_by, inspected_at, created_by)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, now(), $9) RETURNING id`, docNo, in.ProjectID, in.Purpose, in.ContractID, in.WBSID, in.Description, in.Result, in.Note, u.ID).Scan(&id); err != nil {
				return id, err
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", docInspection, id.String(), map[string]any{"doc_no": docNo, "result": in.Result})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondInspection(w, r, http.StatusCreated, id)
}

func (s *Service) UpdateInspection(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in InspectionInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		d, err := draftInspection(ctx, tx, u, id)
		if err != nil {
			return err
		}
		if d.Version != in.Version {
			return httpx.ErrConflict
		}
		if in.ProjectID != d.ProjectID {
			return httpx.Invalid(map[string]string{"projectId": "เปลี่ยนโครงการไม่ได้"})
		}
		if err := in.check(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE site.inspection_requests SET purpose = $2, contract_id = $3, wbs_id = $4, description = $5, result = $6, note = $7, inspected_at = now(), version = version + 1 WHERE id = $1`,
			id, in.Purpose, in.ContractID, in.WBSID, in.Description, in.Result, in.Note); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docInspection, id.String(), map[string]any{"doc_no": d.DocNo, "result": in.Result})
	})
	if err != nil {
		return err
	}
	return s.respondInspection(w, r, http.StatusOK, id)
}

func (s *Service) SubmitInspection(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		d, err := draftInspection(ctx, tx, u, id)
		if err != nil {
			return err
		}
		if d.Version != version {
			return httpx.ErrConflict
		}
		if _, err := tx.Exec(ctx, `UPDATE site.inspection_requests SET status = 'PENDING_APPROVAL', version = version + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		title := "ผลตรวจผ่าน: "
		if d.Result == "FAILED" {
			title = "ผลตรวจไม่ผ่าน: "
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{DocType: docInspection, DocID: id, DocNo: d.DocNo, Title: title + d.Description, Variant: "ANY", ProjectID: &d.ProjectID, CreatedBy: u.ID})
	})
	if err != nil {
		return err
	}
	return s.respondInspection(w, r, http.StatusOK, id)
}

// onInspectionDecided ผ่านแล้วใช้เบิกงวดได้ ไม่ผ่านเปิด NCR ซึ่งบล็อกการเบิกงวดของสัญญานั้นจนกว่าจะปิด (FR-6.1)
func (s *Service) onInspectionDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, _ uuid.UUID) error {
	d, err := lockInspection(ctx, tx, id)
	if err != nil {
		return err
	}
	status := "RETURNED" // PM ไม่รับผลตรวจ QC ต้องตรวจใหม่
	if outcome == approval.Approved {
		status = "QC_PASSED"
		if d.Result == "FAILED" {
			status = "NCR_OPEN"
			if _, err := tx.Exec(ctx, `INSERT INTO site.ncrs (inspection_id, description) VALUES ($1, $2)`, id, d.Note); err != nil {
				return err
			}
		}
	}
	_, err = tx.Exec(ctx, `UPDATE site.inspection_requests SET status = $2, version = version + 1 WHERE id = $1`, id, status)
	return err
}

// CloseNCR ให้ QC ยืนยันว่าแก้ไขแล้ว ผลตรวจเดิมจึงใช้อ้างในใบเบิกงวดได้
func (s *Service) CloseNCR(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		CorrectiveAction string `json:"correctiveAction"`
		Version          int    `json:"version"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	f := valid.Fields{}
	f.Text(&in.CorrectiveAction, "correctiveAction", "โปรดระบุการแก้ไขที่ตรวจแล้ว")
	if err := f.Err(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		d, err := lockInspection(ctx, tx, id)
		if err != nil {
			return err
		}
		if d.Version != in.Version || d.Status != "NCR_OPEN" {
			return httpx.ErrConflict
		}
		if _, err := tx.Exec(ctx, `UPDATE site.ncrs SET corrective_action = $2, closed_by = $3, closed_at = now() WHERE inspection_id = $1`, id, in.CorrectiveAction, u.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE site.inspection_requests SET status = 'NCR_CLOSED', version = version + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		if err := notify.ProjectPM(ctx, tx, d.ProjectID, "NCR_CLOSED", "ปิด NCR แล้ว "+d.DocNo, "/inspections/"+id.String()); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "CLOSE_NCR", docInspection, id.String(), map[string]any{"doc_no": d.DocNo, "action": in.CorrectiveAction})
	})
	if err != nil {
		return err
	}
	return s.respondInspection(w, r, http.StatusOK, id)
}
