// Package schedule ดูแลแผนหลักของโครงการ การปรับแผน และความคืบหน้าหน้างาน (SRS Module 2)
package schedule

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/blob"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
)

const (
	docBaseline = "REBASELINE"
	docReport   = "DAILY_REPORT"
)

var hundred = decimal.NewFromInt(100)

type Service struct {
	db        *db.DB
	approvals *approval.Service
	photos    blob.Store
}

func NewService(d *db.DB, a *approval.Service, photos blob.Store) *Service {
	s := &Service{db: d, approvals: a, photos: photos}
	a.Handle(docBaseline, s.onBaselineDecided)
	a.Handle(docReport, s.onReportDecided)
	return s
}

// วันส่งมอบตามสัญญาที่อนุมัติแล้ว ถ้ายังไม่มีสัญญาใช้วันสิ้นสุดโครงการ
const deliverySQL = `coalesce((SELECT c.delivery_date FROM project.client_contracts c WHERE c.project_id = p.id AND c.status = 'APPROVED_LOCKED'), p.end_date)`

// Work คืองานหนึ่งบรรทัดในแผนพร้อมความคืบหน้าที่อนุมัติแล้ว ลำดับ field ตรงกับ workColumns
type Work struct {
	ID            uuid.UUID       `json:"id"`
	Seq           int             `json:"seq"`
	WBSCode       string          `json:"wbsCode"`
	Name          string          `json:"name"`
	WeightPct     decimal.Decimal `json:"weightPct"`
	PlannedStart  string          `json:"plannedStart"`
	PlannedFinish string          `json:"plannedFinish"`
	IsCritical    bool            `json:"isCritical"`
	PhysicalPct   decimal.Decimal `json:"physicalPct"`
	ActualStart   *string         `json:"actualStart"`
	ActualFinish  *string         `json:"actualFinish"`
}

const workColumns = `t.id, bt.seq, w.code, bt.name, bt.weight_pct, bt.planned_start::text, bt.planned_finish::text, bt.is_critical, t.physical_pct, t.actual_start::text, t.actual_finish::text`
const workTables = `project.baseline_tasks bt JOIN project.schedule_tasks t ON t.id = bt.task_id JOIN project.wbs_codes w ON w.id = bt.wbs_id`

type TimelineTask struct {
	Work
	PlannedPct decimal.Decimal `json:"plannedPct"`
	IsLate     bool            `json:"isLate"`
}

type TimelineProject struct {
	ID            uuid.UUID       `json:"id"`
	Code          string          `json:"code"`
	Name          string          `json:"name"`
	Status        string          `json:"status"`
	PMID          *uuid.UUID      `json:"pmId"`
	PM            *string         `json:"pm"`
	StartDate     *string         `json:"startDate"`
	EndDate       *string         `json:"endDate"`
	DeliveryDate  *string         `json:"deliveryDate"`
	BaselineID    *uuid.UUID      `json:"baselineId"`
	Revision      *int            `json:"revision"`
	PlannedStart  *string         `json:"plannedStart"`
	PlannedFinish *string         `json:"plannedFinish"`
	PlannedPct    decimal.Decimal `json:"plannedPct"`
	PhysicalPct   decimal.Decimal `json:"physicalPct"`
	LateTasks     int             `json:"lateTasks"`
	Tasks         []TimelineTask  `json:"tasks"`
}

// plannedPct คือความคืบหน้าตามแผน ณ สิ้นวัน today โดยถือว่างานเดินเท่ากันทุกวัน
func plannedPct(start, finish string, today int) decimal.Decimal {
	first, end := dayNumber(start), dayNumber(finish)+1
	switch {
	case today < first:
		return decimal.Zero
	case today+1 >= end:
		return hundred
	}
	return decimal.NewFromInt(int64(today+1-first)).Mul(hundred).DivRound(decimal.NewFromInt(int64(end-first)), 2)
}

func (p *TimelineProject) add(t TimelineTask, today int) {
	t.PlannedPct = plannedPct(t.PlannedStart, t.PlannedFinish, today)
	t.IsLate = dayNumber(t.PlannedFinish) < today && t.PhysicalPct.LessThan(hundred)
	if t.IsLate {
		p.LateTasks++
	}
	if p.PlannedStart == nil || t.PlannedStart < *p.PlannedStart {
		p.PlannedStart = &t.PlannedStart
	}
	if p.PlannedFinish == nil || t.PlannedFinish > *p.PlannedFinish {
		p.PlannedFinish = &t.PlannedFinish
	}
	p.PlannedPct = p.PlannedPct.Add(t.PlannedPct.Mul(t.WeightPct))
	p.PhysicalPct = p.PhysicalPct.Add(t.PhysicalPct.Mul(t.WeightPct))
	p.Tasks = append(p.Tasks, t)
}

// Timeline คืนแผนที่ใช้งานอยู่ของทุกโครงการในขอบเขต Row-Level Security กรองโครงการของ PM คนอื่นออก (FR-2.1)
// โครงการที่ปิดแล้วดูได้เมื่อระบุ projectId แอปมือถือใช้ projectId เพื่อเลือกงานที่จะรายงาน
func (s *Service) Timeline(w http.ResponseWriter, r *http.Request) error {
	var project *uuid.UUID
	if v := r.URL.Query().Get("projectId"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			return httpx.ErrNotFound
		}
		project = &id
	}
	out := []*TimelineProject{}
	byBaseline := map[uuid.UUID]*TimelineProject{}
	today := dayNumber(db.Today())
	err := s.db.InTx(r.Context(), auth.Current(r.Context()).Scope, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT p.id, p.code, p.name, p.status, p.pm_id, u.display_name, p.start_date::text, p.end_date::text, `+deliverySQL+`::text, b.id, b.revision
			FROM project.projects p LEFT JOIN iam.users u ON u.id = p.pm_id LEFT JOIN project.schedule_baselines b ON b.project_id = p.id AND b.status = 'ACTIVE'
			WHERE CASE WHEN $1::uuid IS NULL THEN p.status <> 'CLOSED' ELSE p.id = $1 END ORDER BY p.code`, project)
		if err != nil {
			return err
		}
		for rows.Next() {
			p := &TimelineProject{Tasks: []TimelineTask{}}
			if err := rows.Scan(&p.ID, &p.Code, &p.Name, &p.Status, &p.PMID, &p.PM, &p.StartDate, &p.EndDate, &p.DeliveryDate, &p.BaselineID, &p.Revision); err != nil {
				return err
			}
			out = append(out, p)
			if p.BaselineID != nil {
				byBaseline[*p.BaselineID] = p
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		ids := make([]uuid.UUID, 0, len(byBaseline))
		for id := range byBaseline {
			ids = append(ids, id)
		}
		if rows, err = tx.Query(r.Context(), `SELECT bt.baseline_id, `+workColumns+` FROM `+workTables+` WHERE bt.baseline_id = ANY ($1) ORDER BY bt.baseline_id, bt.seq`, ids); err != nil {
			return err
		}
		for rows.Next() {
			var baseline uuid.UUID
			var t TimelineTask
			if err := rows.Scan(&baseline, &t.ID, &t.Seq, &t.WBSCode, &t.Name, &t.WeightPct, &t.PlannedStart, &t.PlannedFinish, &t.IsCritical, &t.PhysicalPct, &t.ActualStart, &t.ActualFinish); err != nil {
				return err
			}
			byBaseline[baseline].add(t, today)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	for _, p := range out { // น้ำหนักรวม 100 จึงหารด้วย 100
		p.PlannedPct, p.PhysicalPct = p.PlannedPct.DivRound(hundred, 2), p.PhysicalPct.DivRound(hundred, 2)
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// requirePM: แผนหลักเป็นหน้าที่ของ PM ที่ได้รับมอบหมาย โครงการนอกขอบเขตตอบ 403
func requirePM(ctx context.Context, tx pgx.Tx, project, user uuid.UUID) error {
	var ok bool
	err := tx.QueryRow(ctx, `SELECT pm_id IS NOT DISTINCT FROM $2 AND status <> 'CLOSED' FROM project.projects WHERE id = $1 FOR SHARE`, project, user).Scan(&ok)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !ok {
		return httpx.ErrForbidden
	}
	return err
}

// lockProject กันการอนุมัติแผนกับการอนุมัติความคืบหน้าของโครงการเดียวกันทำพร้อมกัน
func lockProject(ctx context.Context, tx pgx.Tx, project uuid.UUID) error {
	_, err := tx.Exec(ctx, `SELECT 1 FROM project.projects WHERE id = $1 FOR UPDATE`, project)
	return err
}
