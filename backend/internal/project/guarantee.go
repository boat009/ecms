package project

import (
	"context"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/notify"
	"ecms/backend/internal/platform/valid"
)

// GuaranteeRow คือหนังสือค้ำประกันหนึ่งฉบับในทะเบียนติดตามวันหมดอายุ (FR-5.4)
type GuaranteeRow struct {
	ID          uuid.UUID       `json:"id"`
	ContractID  uuid.UUID       `json:"contractId"`
	ContractNo  string          `json:"contractNo"`
	ProjectCode string          `json:"projectCode"`
	ProjectName string          `json:"projectName"`
	Kind        string          `json:"kind"`
	BankName    string          `json:"bankName"`
	ReferenceNo string          `json:"referenceNo"`
	Amount      decimal.Decimal `json:"amount"`
	ExpiresOn   string          `json:"expiresOn"`
	ReleasedOn  *string         `json:"releasedOn"`
}

func (s *Service) ListGuarantees(w http.ResponseWriter, r *http.Request) error {
	return list[GuaranteeRow](s, w, r, `
		SELECT g.id, c.id, c.contract_no, p.code, p.name, g.kind, g.bank_name, g.reference_no, g.amount, g.expires_on::text, g.released_on::text
		FROM project.guarantees g JOIN project.client_contracts c ON c.id = g.contract_id AND c.status = 'APPROVED_LOCKED' JOIN project.projects p ON p.id = c.project_id
		ORDER BY g.released_on IS NOT NULL, g.expires_on, g.id`)
}

// UpdateGuarantee ต่ออายุหรือบันทึกวันที่ได้หนังสือค้ำประกันคืน ทำได้หลังสัญญาล็อกแล้วเพราะไม่กระทบมูลค่าสัญญา
func (s *Service) UpdateGuarantee(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		ExpiresOn  string  `json:"expiresOn"`
		ReleasedOn *string `json:"releasedOn"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	f := valid.Fields{}
	f.Check(valid.Date(in.ExpiresOn), "expiresOn", "โปรดระบุวันหมดอายุ")
	f.Check(in.ReleasedOn == nil || valid.Date(*in.ReleasedOn) && *in.ReleasedOn <= db.Today(), "releasedOn", "ต้องเป็นวันที่ไม่เกินวันนี้")
	if err := f.Err(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		type old struct {
			Reference, Expires string
			Released           *string
		}
		// ตาราง guarantees ไม่มี project_id จึงต้อง join สัญญาซึ่งอยู่ใต้ RLS
		found, err := db.List[old](ctx, tx, `
			SELECT g.reference_no, g.expires_on::text, g.released_on::text FROM project.guarantees g JOIN project.client_contracts c ON c.id = g.contract_id AND c.status = 'APPROVED_LOCKED'
			WHERE g.id = $1 FOR UPDATE OF g`, id)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return httpx.ErrNotFound
		}
		if _, err := tx.Exec(ctx, `
			UPDATE project.guarantees SET expires_on = $2, released_on = $3, reminded_days = CASE WHEN expires_on = $2 THEN reminded_days END WHERE id = $1`, id, in.ExpiresOn, in.ReleasedOn); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", "GUARANTEE", id.String(), map[string]any{
			"reference_no": found[0].Reference, "was_expires_on": found[0].Expires, "expires_on": in.ExpiresOn, "was_released_on": found[0].Released, "released_on": in.ReleasedOn})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// RemindGuarantees แจ้ง Senior PM และบัญชีเมื่อหนังสือค้ำประกันเหลืออายุ 60, 30 และ 7 วัน ครั้งละหนึ่งเกณฑ์
func (s *Service) RemindGuarantees(ctx context.Context) (count int, err error) {
	err = s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		type due struct {
			ID                 uuid.UUID
			Reference, Project string
			SeniorPM           *uuid.UUID
			Left, Step         int
		}
		list, err := db.List[due](ctx, tx, `
			SELECT g.id, g.reference_no, p.code, p.senior_pm_id, x.days, x.step
			FROM project.guarantees g JOIN project.client_contracts c ON c.id = g.contract_id AND c.status = 'APPROVED_LOCKED' JOIN project.projects p ON p.id = c.project_id
			CROSS JOIN LATERAL (SELECT g.expires_on - $1::date AS days, CASE WHEN g.expires_on - $1::date <= 7 THEN 7 WHEN g.expires_on - $1::date <= 30 THEN 30 ELSE 60 END AS step) x
			WHERE g.released_on IS NULL AND x.days <= 60 AND (g.reminded_days IS NULL OR g.reminded_days > x.step) FOR UPDATE OF g SKIP LOCKED`, db.Today())
		if err != nil {
			return err
		}
		for _, g := range list {
			title := fmt.Sprintf("หนังสือค้ำประกัน %s ของ %s เหลืออายุ %d วัน", g.Reference, g.Project, g.Left)
			if g.Left < 0 {
				title = fmt.Sprintf("หนังสือค้ำประกัน %s ของ %s หมดอายุแล้ว", g.Reference, g.Project)
			}
			if g.SeniorPM != nil {
				if err := notify.User(ctx, tx, *g.SeniorPM, "GUARANTEE_EXPIRY", title, "/guarantees"); err != nil {
					return err
				}
			}
			if err := notify.Role(ctx, tx, "SENIOR_ACCOUNTANT", "GUARANTEE_EXPIRY", title, "/guarantees"); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE project.guarantees SET reminded_days = $2 WHERE id = $1`, g.ID, g.Step); err != nil {
				return err
			}
		}
		count = len(list)
		return nil
	})
	return count, err
}
