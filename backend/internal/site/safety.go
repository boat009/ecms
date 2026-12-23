package site

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/attach"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/notify"
	"ecms/backend/internal/platform/valid"
)

// SafetyInput แอปและหน้าเว็บสร้าง id เอง เพื่อให้บันทึกขณะออฟไลน์แล้วส่งซ้ำได้โดยไม่เกิดรายการใหม่
type SafetyInput struct {
	ID         uuid.UUID `json:"id"`
	ProjectID  uuid.UUID `json:"projectId"`
	ReportDate string    `json:"reportDate"`
	Location   string    `json:"location"`
	RiskLevel  string    `json:"riskLevel"`
	Finding    string    `json:"finding"`
	Action     string    `json:"actionTaken"`
	attach.Capture
}

type SafetySummary struct {
	ID          uuid.UUID `json:"id"`
	DocNo       string    `json:"docNo"`
	ProjectID   uuid.UUID `json:"projectId"`
	ProjectCode string    `json:"projectCode"`
	ProjectName string    `json:"projectName"`
	ReportDate  string    `json:"reportDate"`
	Location    string    `json:"location"`
	RiskLevel   string    `json:"riskLevel"`
	Finding     string    `json:"finding"`
	Status      string    `json:"status"`
	PhotoCount  int       `json:"photoCount"`
	CreatedBy   string    `json:"createdBy"`
	CreatedAt   time.Time `json:"createdAt"`
	CreatorID   uuid.UUID `json:"-"`
}

const safetySQL = `
	SELECT x.id, x.doc_no, p.id, p.code, p.name, x.report_date::text, x.location, x.risk_level, x.finding, x.status, (SELECT count(*)::int FROM site.photos WHERE safety_id = x.id), u.display_name, x.created_at, x.created_by
	FROM site.safety_reports x JOIN project.projects p ON p.id = x.project_id JOIN iam.users u ON u.id = x.created_by`

// ListSafety แสดงจุดเสี่ยงที่ยังไม่แก้ก่อน เรียงจากเสี่ยงสูง
func (s *Service) ListSafety(w http.ResponseWriter, r *http.Request) error {
	var out []SafetySummary
	err := s.db.InTx(r.Context(), auth.Current(r.Context()).Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[SafetySummary](r.Context(), tx, safetySQL+`
			ORDER BY x.status = 'RESOLVED', CASE WHEN x.status = 'OPEN' THEN array_position(ARRAY['HIGH','MEDIUM','LOW'], x.risk_level) END, x.report_date DESC, x.doc_no DESC LIMIT 300`)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

type Safety struct {
	SafetySummary
	Action     *string    `json:"actionTaken"`
	ResolvedBy *string    `json:"resolvedBy"`
	ResolvedAt *time.Time `json:"resolvedAt"`
	Photos     []Photo    `json:"photos"`
	CanResolve bool       `json:"canResolve"`
}

func (s *Service) GetSafety(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondSafety(w, r, http.StatusOK, id)
}

func (s *Service) respondSafety(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var d Safety
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		list, err := db.List[SafetySummary](ctx, tx, safetySQL+` WHERE x.id = $1`, id)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return httpx.ErrNotFound
		}
		d.SafetySummary = list[0]
		if err := tx.QueryRow(ctx, `SELECT x.action_taken, u.display_name, x.resolved_at FROM site.safety_reports x LEFT JOIN iam.users u ON u.id = x.resolved_by WHERE x.id = $1`, id).
			Scan(&d.Action, &d.ResolvedBy, &d.ResolvedAt); err != nil {
			return err
		}
		d.CanResolve = d.Status == "OPEN" && u.Can("safety", "UPDATE")
		d.Photos, err = listPhotos(ctx, tx, "safety_id", id, d.CreatorID == u.ID)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, status, d)
}

// CreateSafety จุดเสี่ยงสูงแจ้ง PM ทันที รายงานนี้เป็นบันทึก ไม่ต้องผ่านการอนุมัติ
func (s *Service) CreateSafety(w http.ResponseWriter, r *http.Request) error {
	var in SafetyInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	f := valid.Fields{}
	f.Check(in.ID != uuid.Nil, "id", "ต้องส่ง id ที่แอปสร้าง")
	f.Check(in.ProjectID != uuid.Nil, "projectId", "โปรดเลือกโครงการ")
	f.Check(valid.Date(in.ReportDate) && in.ReportDate <= db.Today(), "reportDate", "ต้องเป็นวันที่ไม่เกินวันนี้")
	f.Text(&in.Location, "location", "โปรดระบุพื้นที่ที่ตรวจ")
	f.Check(slices.Contains([]string{"LOW", "MEDIUM", "HIGH"}, in.RiskLevel), "riskLevel", "โปรดเลือกระดับความเสี่ยง")
	f.Text(&in.Finding, "finding", "โปรดระบุสิ่งที่ตรวจพบ")
	in.Action = strings.TrimSpace(in.Action)
	f.Check(len([]rune(in.Action)) <= 500, "actionTaken", "ข้อความยาวเกิน 500 ตัวอักษร")
	in.Capture.Check(f, time.Now())
	if err := f.Err(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	var id uuid.UUID
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, in, func() (uuid.UUID, error) {
			var open bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM project.projects WHERE id = $1 AND status <> 'CLOSED')`, in.ProjectID).Scan(&open); err != nil {
				return in.ID, err
			}
			if !open {
				return in.ID, httpx.Invalid(map[string]string{"projectId": "ไม่พบโครงการนี้หรือโครงการปิดแล้ว"})
			}
			docNo, err := db.NextDocNo(ctx, tx, "SF")
			if err != nil {
				return in.ID, err
			}
			_, err = tx.Exec(ctx, `
				INSERT INTO site.safety_reports (id, doc_no, project_id, report_date, location, risk_level, finding, action_taken, device_captured_at, monotonic_elapsed_ms, last_server_offset_ms, last_server_sync_at, delayed_sync, clock_suspect, created_by)
				VALUES ($1, $2, $3, $4, $5, $6, $7, nullif($8, ''), $9, $10, $11, $12, $13, $14, $15)`,
				in.ID, docNo, in.ProjectID, in.ReportDate, in.Location, in.RiskLevel, in.Finding, in.Action, in.DeviceCapturedAt, in.MonotonicElapsedMS, in.LastServerOffsetMS, in.LastServerSyncAt, in.DelayedSync, in.Suspect, u.ID)
			if db.Violates(err, "safety_reports_pkey") {
				return in.ID, httpx.NewError(http.StatusConflict, "ALREADY_SYNCED", "รายงานนี้ส่งขึ้นระบบแล้ว")
			}
			if err != nil {
				return in.ID, err
			}
			if in.RiskLevel == "HIGH" {
				if err := notify.ProjectPM(ctx, tx, in.ProjectID, "SAFETY_HIGH_RISK", "พบจุดเสี่ยงสูง: "+in.Finding, "/safety-reports/"+in.ID.String()); err != nil {
					return in.ID, err
				}
			}
			return in.ID, audit.Write(ctx, tx, u.ID, "CREATE", docSafety, in.ID.String(), map[string]any{"doc_no": docNo, "risk": in.RiskLevel})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondSafety(w, r, http.StatusCreated, id)
}

type openReport struct {
	ProjectID, Creator uuid.UUID
	DocNo              string
}

// openSafety ล็อกรายงานที่จุดเสี่ยงยังไม่ถูกปิด
func openSafety(ctx context.Context, tx pgx.Tx, id uuid.UUID) (d openReport, err error) {
	var status string
	err = tx.QueryRow(ctx, `SELECT project_id, created_by, doc_no, status FROM site.safety_reports WHERE id = $1 FOR UPDATE`, id).Scan(&d.ProjectID, &d.Creator, &d.DocNo, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, httpx.ErrNotFound
	}
	if err == nil && status != "OPEN" {
		return d, httpx.ErrConflict
	}
	return d, err
}

func (s *Service) ResolveSafety(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Action string `json:"actionTaken"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	f := valid.Fields{}
	f.Text(&in.Action, "actionTaken", "โปรดระบุการแก้ไข")
	if err := f.Err(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		d, err := openSafety(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE site.safety_reports SET status = 'RESOLVED', action_taken = $2, resolved_by = $3, resolved_at = now() WHERE id = $1`, id, in.Action, u.ID); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "RESOLVE", docSafety, id.String(), map[string]any{"doc_no": d.DocNo, "action": in.Action})
	})
	if err != nil {
		return err
	}
	return s.respondSafety(w, r, http.StatusOK, id)
}
