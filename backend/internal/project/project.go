// Package project ดูแลโครงการ ทีมงาน สัญญาลูกค้า และรหัสต้นทุนที่โมดูลอื่นใช้
package project

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/valid"
)

type Service struct {
	db        *db.DB
	approvals *approval.Service
}

func NewService(d *db.DB, a *approval.Service) *Service {
	s := &Service{db: d, approvals: a}
	a.Handle(docContract, s.onContractDecided)
	return s
}

type Project struct {
	ID         uuid.UUID  `json:"id"`
	Code       string     `json:"code"`
	Name       string     `json:"name"`
	ClientName string     `json:"clientName"`
	Status     string     `json:"status"`
	StartDate  *string    `json:"startDate"`
	EndDate    *string    `json:"endDate"`
	PMID       *uuid.UUID `json:"pmId"`
	PM         *string    `json:"pm"`
	SeniorPMID *uuid.UUID `json:"seniorPmId"`
	SeniorPM   *string    `json:"seniorPm"`
	Version    int        `json:"version"`
}

const projectSQL = `
	SELECT p.id, p.code, p.name, p.client_name, p.status, p.start_date::text, p.end_date::text, p.pm_id, u.display_name, p.senior_pm_id, s.display_name, p.version
	FROM project.projects p LEFT JOIN iam.users u ON u.id = p.pm_id LEFT JOIN iam.users s ON s.id = p.senior_pm_id`

func list[T any](s *Service, w http.ResponseWriter, r *http.Request, sql string, args ...any) error {
	var out []T
	err := s.db.InTx(r.Context(), auth.Current(r.Context()).Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[T](r.Context(), tx, sql, args...)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// List คืนเฉพาะโครงการในขอบเขตของผู้ใช้ โดย Row-Level Security เป็นผู้กรอง
func (s *Service) List(w http.ResponseWriter, r *http.Request) error {
	return list[Project](s, w, r, projectSQL+` ORDER BY p.code`)
}

func (s *Service) Get(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respond(w, r, http.StatusOK, id)
}

func (s *Service) respond(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	var found []Project
	err := s.db.InTx(r.Context(), auth.Current(r.Context()).Scope, func(tx pgx.Tx) (err error) {
		found, err = db.List[Project](r.Context(), tx, projectSQL+` WHERE p.id = $1`, id)
		return err
	})
	if err != nil {
		return err
	}
	if len(found) == 0 {
		return httpx.ErrNotFound
	}
	return httpx.JSON(w, status, found[0])
}

type Input struct {
	Code       string    `json:"code"`
	Name       string    `json:"name"`
	ClientName string    `json:"clientName"`
	StartDate  string    `json:"startDate"`
	EndDate    string    `json:"endDate"`
	SeniorPMID uuid.UUID `json:"seniorPmId"`
	Version    int       `json:"version"`
}

var projectCode = regexp.MustCompile(`^[A-Z0-9][A-Z0-9-]{1,19}$`)

func (in *Input) validate() error {
	f := valid.Fields{}
	in.Code = strings.ToUpper(strings.TrimSpace(in.Code))
	f.Check(projectCode.MatchString(in.Code), "code", "ใช้ A-Z, 0-9 และ - ความยาว 2 ถึง 20 ตัวอักษร")
	f.Text(&in.Name, "name", "โปรดระบุชื่อโครงการ")
	f.Text(&in.ClientName, "clientName", "โปรดระบุชื่อลูกค้า")
	f.Check(valid.Date(in.StartDate), "startDate", "โปรดระบุวันเริ่มงาน")
	f.Check(valid.Date(in.EndDate), "endDate", "โปรดระบุวันสิ้นสุด")
	f.Check(in.EndDate >= in.StartDate, "endDate", "วันสิ้นสุดต้องไม่ก่อนวันเริ่มงาน")
	f.Check(in.SeniorPMID != uuid.Nil, "seniorPmId", "โปรดเลือก Senior PM")
	return f.Err()
}

// requireRole ปฏิเสธผู้ใช้ที่ไม่มีบทบาทหรือไม่ได้ใช้งานอยู่ (FR-1.1)
func requireRole(ctx context.Context, tx pgx.Tx, user uuid.UUID, role, field string) error {
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM iam.users u JOIN iam.user_roles r ON r.user_id = u.id WHERE u.id = $1 AND r.role_code = $2 AND u.status = 'ACTIVE')`,
		user, role).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return httpx.Invalid(map[string]string{field: "ผู้ใช้นี้ไม่มีบทบาทที่ต้องใช้ หรือบัญชีไม่ได้เปิดใช้งาน"})
	}
	return nil
}

// Create เปิดโครงการในสถานะรอมอบหมาย PM
func (s *Service) Create(w http.ResponseWriter, r *http.Request) error {
	var in Input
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
			if err := requireRole(ctx, tx, in.SeniorPMID, "SENIOR_PM", "seniorPmId"); err != nil {
				return id, err
			}
			err = tx.QueryRow(ctx, `
				INSERT INTO project.projects (code, name, client_name, status, senior_pm_id, start_date, end_date, created_by)
				VALUES ($1, $2, $3, 'READY_TO_ASSIGN', $4, $5, $6, $7) RETURNING id`,
				in.Code, in.Name, in.ClientName, in.SeniorPMID, in.StartDate, in.EndDate, u.ID).Scan(&id)
			if db.Violates(err, "projects_code_key") {
				return id, httpx.Invalid(map[string]string{"code": "รหัสโครงการนี้มีอยู่แล้ว"})
			}
			if err != nil {
				return id, err
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", "PROJECT", id.String(), map[string]any{"code": in.Code, "name": in.Name})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respond(w, r, http.StatusCreated, id)
}

type lockedProject struct {
	Code, Name, Status string
	PM, SeniorPM       *uuid.UUID
}

func lockProject(ctx context.Context, tx pgx.Tx, id uuid.UUID, version int) (lockedProject, error) {
	var p lockedProject
	var current int
	err := tx.QueryRow(ctx, `SELECT code, name, status, pm_id, senior_pm_id, version FROM project.projects WHERE id = $1 FOR UPDATE`, id).
		Scan(&p.Code, &p.Name, &p.Status, &p.PM, &p.SeniorPM, &current)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return p, httpx.ErrNotFound
	case err != nil:
		return p, err
	case current != version || p.Status == "CLOSED":
		return p, httpx.ErrConflict
	}
	return p, nil
}

func (s *Service) Update(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in Input
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		p, err := lockProject(ctx, tx, id, in.Version)
		if err != nil {
			return err
		}
		if in.Code != p.Code {
			return httpx.Invalid(map[string]string{"code": "เปลี่ยนรหัสโครงการไม่ได้"})
		}
		if p.SeniorPM == nil || *p.SeniorPM != in.SeniorPMID {
			if err := requireRole(ctx, tx, in.SeniorPMID, "SENIOR_PM", "seniorPmId"); err != nil {
				return err
			}
			if p.SeniorPM != nil {
				if err := approval.Reassign(ctx, tx, id, "SENIOR_PM", *p.SeniorPM, in.SeniorPMID); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE project.projects SET name = $2, client_name = $3, start_date = $4, end_date = $5, senior_pm_id = $6, version = version + 1 WHERE id = $1`,
			id, in.Name, in.ClientName, in.StartDate, in.EndDate, in.SeniorPMID); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", "PROJECT", id.String(),
			map[string]any{"name": in.Name, "client_name": in.ClientName, "start_date": in.StartDate, "end_date": in.EndDate, "old_senior_pm": p.SeniorPM, "senior_pm": in.SeniorPMID})
	})
	if err != nil {
		return err
	}
	return s.respond(w, r, http.StatusOK, id)
}

// AssignPM มอบหมายหรือเปลี่ยน PM โครงการจะเปิดใช้งานและอยู่ในขอบเขตของ PM ทันที (FR-1.1)
func (s *Service) AssignPM(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		PMID    uuid.UUID `json:"pmId"`
		Version int       `json:"version"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		p, err := lockProject(ctx, tx, id, in.Version)
		if err != nil {
			return err
		}
		if err := requireRole(ctx, tx, in.PMID, "PM", "pmId"); err != nil {
			return err
		}
		if p.PM != nil && *p.PM == in.PMID {
			return nil
		}
		if _, err := tx.Exec(ctx, `
			UPDATE project.projects SET pm_id = $2, status = CASE WHEN status IN ('DRAFT','READY_TO_ASSIGN') THEN 'ACTIVE' ELSE status END, version = version + 1 WHERE id = $1`,
			id, in.PMID); err != nil {
			return err
		}
		if p.PM != nil {
			if err := approval.Reassign(ctx, tx, id, "PM", *p.PM, in.PMID); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO core.notifications (user_id, kind, title, link) VALUES ($1, 'PROJECT_ASSIGNED', $2, $3)`,
			in.PMID, "คุณได้รับมอบหมายโครงการ "+p.Code+" "+p.Name, "/projects/"+id.String()); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "ASSIGN_PM", "PROJECT", id.String(), map[string]any{"from": p.PM, "to": in.PMID})
	})
	if err != nil {
		return err
	}
	return s.respond(w, r, http.StatusOK, id)
}

type Lead struct {
	ID               uuid.UUID       `json:"id"`
	Name             string          `json:"name"`
	ProjectCount     int             `json:"projectCount"`
	RemainingValue   decimal.Decimal `json:"remainingValue"`
	DelayedProjects  int             `json:"delayedProjects"`
	UnvaluedProjects int             `json:"unvaluedProjects"`
}

type SeniorPM struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// Leads คืน Senior PM และภาระงานของ PM ทุกคนก่อนมอบหมาย (FR-1.1)
// มูลค่างานคงเหลือ = มูลค่าสัญญาที่อนุมัติแล้ว × (1 − ความคืบหน้าทางกายภาพ)
// ล่าช้า = เลยวันสิ้นสุดโครงการ หรือมีงานใน baseline ที่เลยกำหนดแล้วยังไม่เสร็จ
func (s *Service) Leads(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	var out struct {
		SeniorPMs []SeniorPM `json:"seniorPms"`
		PMs       []Lead     `json:"pms"`
	}
	err := s.db.InTx(ctx, auth.Current(ctx).Scope, func(tx pgx.Tx) (err error) {
		if out.SeniorPMs, err = db.List[SeniorPM](ctx, tx, `
			SELECT u.id, u.display_name FROM iam.users u JOIN iam.user_roles r ON r.user_id = u.id AND r.role_code = 'SENIOR_PM' WHERE u.status = 'ACTIVE' ORDER BY 2`); err != nil {
			return err
		}
		out.PMs, err = db.List[Lead](ctx, tx, `
			WITH work AS (
			  SELECT p.pm_id, c.original_value + c.approved_vo_value AS value,
			    coalesce((SELECT sum(bt.weight_pct * t.physical_pct) / nullif(sum(bt.weight_pct), 0) FROM project.schedule_baselines b
			      JOIN project.baseline_tasks bt ON bt.baseline_id = b.id JOIN project.schedule_tasks t ON t.id = bt.task_id WHERE b.project_id = p.id AND b.status = 'ACTIVE'), 0) AS pct,
			    p.end_date < $1::date OR EXISTS (
			      SELECT 1 FROM project.schedule_baselines b JOIN project.baseline_tasks bt ON bt.baseline_id = b.id JOIN project.schedule_tasks t ON t.id = bt.task_id
			      WHERE b.project_id = p.id AND b.status = 'ACTIVE' AND bt.planned_finish < $1::date AND t.physical_pct < 100) AS delayed
			  FROM project.projects p LEFT JOIN project.client_contracts c ON c.project_id = p.id AND c.status = 'APPROVED_LOCKED'
			  WHERE p.status IN ('ACTIVE','ON_HOLD'))
			SELECT u.id, u.display_name, count(w.pm_id)::int, round(coalesce(sum(w.value * (100 - w.pct) / 100), 0), 2),
			  (count(*) FILTER (WHERE w.delayed))::int, (count(w.pm_id) FILTER (WHERE w.value IS NULL))::int
			FROM iam.users u JOIN iam.user_roles r ON r.user_id = u.id AND r.role_code = 'PM' LEFT JOIN work w ON w.pm_id = u.id
			WHERE u.status = 'ACTIVE' GROUP BY u.id ORDER BY 2`, db.Today())
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}
