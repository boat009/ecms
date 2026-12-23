package project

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
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/valid"
)

const docContract = "CLIENT_CONTRACT"

var (
	errContractLocked = httpx.NewError(http.StatusConflict, "CONTRACT_LOCKED", "สัญญาอนุมัติและล็อกแล้ว การเปลี่ยนมูลค่าต้องสร้างใบงานเพิ่ม-ลด (VO)")
	hundred           = decimal.NewFromInt(100)
	guaranteeKinds    = []string{"ADVANCE", "PERFORMANCE", "RETENTION", "BID"}
)

type ContractSummary struct {
	ID              uuid.UUID       `json:"id"`
	ContractNo      string          `json:"contractNo"`
	ProjectID       uuid.UUID       `json:"projectId"`
	ProjectCode     string          `json:"projectCode"`
	ProjectName     string          `json:"projectName"`
	ClientName      string          `json:"clientName"`
	OriginalValue   decimal.Decimal `json:"originalValue"`
	ApprovedVOValue decimal.Decimal `json:"approvedVoValue"`
	DeliveryDate    string          `json:"deliveryDate"`
	NextGuarantee   *string         `json:"nextGuaranteeExpiry"`
	Status          string          `json:"status"`
	CreatedBy       string          `json:"createdBy"`
	CreatedAt       time.Time       `json:"createdAt"`
}

type Milestone struct {
	Description string          `json:"description"`
	Pct         decimal.Decimal `json:"pct"`
	DueDate     *string         `json:"dueDate"`
}

type Guarantee struct {
	Kind        string          `json:"kind"`
	BankName    string          `json:"bankName"`
	ReferenceNo string          `json:"referenceNo"`
	Amount      decimal.Decimal `json:"amount"`
	ExpiresOn   string          `json:"expiresOn"`
}

type Contract struct {
	ContractSummary
	ClientTaxID  *string             `json:"clientTaxId"`
	AdvancePct   decimal.Decimal     `json:"advancePct"`
	RetentionPct decimal.Decimal     `json:"retentionPct"`
	Version      int                 `json:"version"`
	CanEdit      bool                `json:"canEdit"`
	Milestones   []Milestone         `json:"milestones"`
	Guarantees   []Guarantee         `json:"guarantees"`
	Route        *approval.RouteView `json:"route"`
}

const contractSQL = `
	SELECT c.id, c.contract_no, p.id, p.code, p.name, p.client_name, c.original_value, c.approved_vo_value, c.delivery_date::text,
	  (SELECT min(g.expires_on)::text FROM project.guarantees g WHERE g.contract_id = c.id AND g.released_on IS NULL), c.status, u.display_name, c.created_at
	FROM project.client_contracts c JOIN project.projects p ON p.id = c.project_id JOIN iam.users u ON u.id = c.created_by`

func (s *Service) ListContracts(w http.ResponseWriter, r *http.Request) error {
	return list[ContractSummary](s, w, r, contractSQL+` ORDER BY p.code`)
}

func (s *Service) GetContract(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondContract(w, r, http.StatusOK, id)
}

func (s *Service) respondContract(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	c := &Contract{}
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		found, err := db.List[ContractSummary](ctx, tx, contractSQL+` WHERE c.id = $1`, id)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return httpx.ErrNotFound
		}
		c.ContractSummary = found[0]
		var creator uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT client_tax_id, advance_pct, retention_pct, version, created_by FROM project.client_contracts WHERE id = $1`, id).
			Scan(&c.ClientTaxID, &c.AdvancePct, &c.RetentionPct, &c.Version, &creator); err != nil {
			return err
		}
		c.CanEdit = creator == u.ID && contractEditable(c.Status)
		if c.Milestones, err = db.List[Milestone](ctx, tx, `SELECT description, pct, due_date::text FROM project.payment_milestones WHERE contract_id = $1 ORDER BY seq`, id); err != nil {
			return err
		}
		if c.Guarantees, err = db.List[Guarantee](ctx, tx, `
			SELECT kind, bank_name, reference_no, amount, expires_on::text FROM project.guarantees WHERE contract_id = $1 ORDER BY expires_on, id`, id); err != nil {
			return err
		}
		c.Route, err = approval.LatestRoute(ctx, tx, docContract, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, status, c)
}

// โครงการมีสัญญาหลักได้ฉบับเดียว ฉบับที่ไม่อนุมัติจึงแก้แล้วส่งใหม่ได้
func contractEditable(status string) bool {
	return slices.Contains([]string{"DRAFT", "RETURNED", "REJECTED"}, status)
}

type ContractInput struct {
	ProjectID     uuid.UUID       `json:"projectId"`
	ContractNo    string          `json:"contractNo"`
	ClientTaxID   string          `json:"clientTaxId"`
	OriginalValue decimal.Decimal `json:"originalValue"`
	AdvancePct    decimal.Decimal `json:"advancePct"`
	RetentionPct  decimal.Decimal `json:"retentionPct"`
	DeliveryDate  string          `json:"deliveryDate"`
	Milestones    []Milestone     `json:"milestones"`
	Guarantees    []Guarantee     `json:"guarantees"`
	Version       int             `json:"version"`
}

func (in *ContractInput) validate() error {
	f := valid.Fields{}
	pct := func(d decimal.Decimal, places int32) bool {
		return valid.Decimal(d, places) && d.LessThanOrEqual(hundred)
	}
	f.Check(in.ProjectID != uuid.Nil, "projectId", "โปรดเลือกโครงการ")
	f.Text(&in.ContractNo, "contractNo", "โปรดระบุเลขที่สัญญา")
	in.ClientTaxID = strings.TrimSpace(in.ClientTaxID)
	f.Check(in.ClientTaxID == "" || valid.TaxID(in.ClientTaxID), "clientTaxId", "ต้องเป็นตัวเลข 13 หลัก")
	f.Check(valid.Decimal(in.OriginalValue, 2) && in.OriginalValue.Sign() > 0, "originalValue", "มูลค่าต้องมากกว่า 0 และมีทศนิยมไม่เกิน 2 ตำแหน่ง")
	f.Check(pct(in.AdvancePct, 2), "advancePct", "ต้องอยู่ระหว่าง 0 ถึง 100")
	f.Check(pct(in.RetentionPct, 2), "retentionPct", "ต้องอยู่ระหว่าง 0 ถึง 100")
	f.Check(valid.Date(in.DeliveryDate), "deliveryDate", "โปรดระบุวันส่งมอบ")

	total, sound := decimal.Zero, true
	for i := range in.Milestones {
		m := &in.Milestones[i]
		f.Text(&m.Description, fmt.Sprintf("milestones.%d.description", i), "โปรดระบุรายละเอียดงวด")
		f.Check(m.DueDate == nil || valid.Date(*m.DueDate), fmt.Sprintf("milestones.%d.dueDate", i), "วันที่ไม่ถูกต้อง")
		if !pct(m.Pct, 4) || m.Pct.Sign() == 0 {
			f[fmt.Sprintf("milestones.%d.pct", i)] = "ต้องมากกว่า 0 ไม่เกิน 100 และมีทศนิยมไม่เกิน 4 ตำแหน่ง"
			sound = false
			continue
		}
		total = total.Add(m.Pct)
	}
	f.Check(len(in.Milestones) <= 200, "milestones", "มีได้ไม่เกิน 200 งวด")
	if sound {
		f.Check(total.Equal(hundred), "milestones", "ผลรวมงวดชำระเงินต้องเท่ากับ 100% ตอนนี้ "+total.String()+"%")
	}
	f.Check(len(in.Guarantees) <= 50, "guarantees", "มีได้ไม่เกิน 50 ฉบับ")
	for i := range in.Guarantees {
		g, key := &in.Guarantees[i], fmt.Sprintf("guarantees.%d.", i)
		f.Check(slices.Contains(guaranteeKinds, g.Kind), key+"kind", "โปรดเลือกประเภท")
		f.Text(&g.BankName, key+"bankName", "โปรดระบุธนาคาร")
		f.Text(&g.ReferenceNo, key+"referenceNo", "โปรดระบุเลขที่")
		f.Check(valid.Decimal(g.Amount, 2) && g.Amount.Sign() > 0, key+"amount", "ต้องมากกว่า 0")
		f.Check(valid.Date(g.ExpiresOn), key+"expiresOn", "โปรดระบุวันหมดอายุ")
	}
	return f.Err()
}

func contractConflict(err error) error {
	switch {
	case db.Violates(err, "client_contracts_project_id_key"):
		return httpx.Invalid(map[string]string{"projectId": "โครงการนี้มีสัญญาหลักแล้ว"})
	case db.Violates(err, "client_contracts_contract_no_key"):
		return httpx.Invalid(map[string]string{"contractNo": "เลขที่สัญญานี้มีอยู่แล้ว"})
	}
	return err
}

func (s *Service) CreateContract(w http.ResponseWriter, r *http.Request) error {
	var in ContractInput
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
			var status string
			err = tx.QueryRow(ctx, `SELECT status FROM project.projects WHERE id = $1`, in.ProjectID).Scan(&status)
			if errors.Is(err, pgx.ErrNoRows) {
				return id, httpx.ErrForbidden
			}
			if err != nil {
				return id, err
			}
			if status == "CLOSED" {
				return id, httpx.Invalid(map[string]string{"projectId": "โครงการนี้ปิดแล้ว"})
			}
			if err := tx.QueryRow(ctx, `
				INSERT INTO project.client_contracts (project_id, contract_no, client_tax_id, original_value, advance_pct, retention_pct, delivery_date, created_by)
				VALUES ($1, $2, nullif($3, ''), $4, $5, $6, $7, $8) RETURNING id`,
				in.ProjectID, in.ContractNo, in.ClientTaxID, in.OriginalValue, in.AdvancePct, in.RetentionPct, in.DeliveryDate, u.ID).Scan(&id); err != nil {
				return id, contractConflict(err)
			}
			if err := saveContractParts(ctx, tx, id, in); err != nil {
				return id, err
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", docContract, id.String(), map[string]any{"contract_no": in.ContractNo, "value": in.OriginalValue})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondContract(w, r, http.StatusCreated, id)
}

func saveContractParts(ctx context.Context, tx pgx.Tx, id uuid.UUID, in ContractInput) error {
	b := &pgx.Batch{}
	b.Queue(`DELETE FROM project.payment_milestones WHERE contract_id = $1`, id)
	b.Queue(`DELETE FROM project.guarantees WHERE contract_id = $1`, id)
	for i, m := range in.Milestones {
		b.Queue(`INSERT INTO project.payment_milestones (contract_id, seq, description, pct, due_date) VALUES ($1, $2, $3, $4, $5)`, id, i+1, m.Description, m.Pct, m.DueDate)
	}
	for _, g := range in.Guarantees {
		b.Queue(`INSERT INTO project.guarantees (contract_id, kind, bank_name, reference_no, amount, expires_on) VALUES ($1, $2, $3, $4, $5, $6)`,
			id, g.Kind, g.BankName, g.ReferenceNo, g.Amount, g.ExpiresOn)
	}
	return tx.SendBatch(ctx, b).Close()
}

type lockedContract struct {
	No        string
	ProjectID uuid.UUID
	Value     decimal.Decimal
}

func lockContract(ctx context.Context, tx pgx.Tx, id, user uuid.UUID, version int) (lockedContract, error) {
	var c lockedContract
	var status string
	var creator uuid.UUID
	var current int
	err := tx.QueryRow(ctx, `SELECT contract_no, project_id, original_value, status, created_by, version FROM project.client_contracts WHERE id = $1 FOR UPDATE`, id).
		Scan(&c.No, &c.ProjectID, &c.Value, &status, &creator, &current)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return c, httpx.ErrNotFound
	case err != nil:
		return c, err
	case status == "APPROVED_LOCKED":
		return c, errContractLocked
	case creator != user:
		return c, httpx.ErrForbidden
	case current != version || !contractEditable(status):
		return c, httpx.ErrConflict
	}
	return c, nil
}

func (s *Service) UpdateContract(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in ContractInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		c, err := lockContract(ctx, tx, id, u.ID, in.Version)
		if err != nil {
			return err
		}
		if in.ProjectID != c.ProjectID {
			return httpx.Invalid(map[string]string{"projectId": "ย้ายสัญญาไปโครงการอื่นไม่ได้"})
		}
		if _, err := tx.Exec(ctx, `
			UPDATE project.client_contracts SET contract_no = $2, client_tax_id = nullif($3, ''), original_value = $4, advance_pct = $5, retention_pct = $6, delivery_date = $7,
			  status = CASE status WHEN 'REJECTED' THEN 'DRAFT' ELSE status END, version = version + 1 WHERE id = $1`,
			id, in.ContractNo, in.ClientTaxID, in.OriginalValue, in.AdvancePct, in.RetentionPct, in.DeliveryDate); err != nil {
			return contractConflict(err)
		}
		if err := saveContractParts(ctx, tx, id, in); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docContract, id.String(), map[string]any{"old_value": c.Value, "value": in.OriginalValue, "delivery_date": in.DeliveryDate})
	})
	if err != nil {
		return err
	}
	return s.respondContract(w, r, http.StatusOK, id)
}

func (s *Service) SubmitContract(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		c, err := lockContract(ctx, tx, id, u.ID, version)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE project.client_contracts SET status = 'PENDING_APPROVAL', version = version + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{DocType: docContract, DocID: id, DocNo: c.No, Title: "สัญญาลูกค้าหลัก", Variant: "ANY",
			ProjectID: &c.ProjectID, Amount: c.Value, RoutedAmount: c.Value, CreatedBy: u.ID})
	})
	if err != nil {
		return err
	}
	return s.respondContract(w, r, http.StatusOK, id)
}

func (s *Service) onContractDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, _ uuid.UUID) error {
	if outcome == approval.Approved {
		outcome = "APPROVED_LOCKED"
	}
	_, err := tx.Exec(ctx, `UPDATE project.client_contracts SET status = $2, version = version + 1 WHERE id = $1`, id, outcome)
	return err
}
