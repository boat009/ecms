package accounting

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/jobs"
	"ecms/backend/internal/platform/notify"
	"ecms/backend/internal/platform/remote"
	"ecms/backend/internal/platform/valid"
)

const (
	JobETax    = "etax.submit"
	etaxFailed = "FAILED"
	etaxTries  = 5 // เท่ากับ max_attempts ของคิวงาน

	messageTaxID = "เลขประจำตัวผู้เสียภาษีของลูกค้าต้องเป็นตัวเลข 13 หลัก"
)

// ETax คือผลการส่ง e-Tax Invoice ครั้งล่าสุดของบิล
type ETax struct {
	Attempt      int        `json:"attempt"`
	Status       string     `json:"status"`
	ErrorCode    *string    `json:"errorCode"`
	ErrorMessage *string    `json:"errorMessage"`
	Reference    *string    `json:"reference"`
	SubmittedAt  time.Time  `json:"submittedAt"`
	FinishedAt   *time.Time `json:"finishedAt"`
}

func latestETax(ctx context.Context, tx pgx.Tx, billing uuid.UUID) (*ETax, error) {
	found, err := db.List[ETax](ctx, tx, `
		SELECT attempt, status, error_code, error_message, reference, submitted_at, finished_at FROM integration.etax_submissions WHERE billing_id = $1 ORDER BY attempt DESC LIMIT 1`, billing)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	return &found[0], nil
}

type etaxJob struct {
	Submission uuid.UUID `json:"submission"`
}

// startETax เปิดการส่งครั้งใหม่ บิลที่ไม่มี VAT ไม่ต้องออกใบกำกับภาษี และไม่ทำอะไรเมื่อยังไม่ได้เชื่อมผู้ให้บริการ
func (s *Service) startETax(ctx context.Context, tx pgx.Tx, billing uuid.UUID) error {
	if !s.etax.Configured() {
		return nil
	}
	var id uuid.UUID
	var hasTaxID bool
	err := tx.QueryRow(ctx, `
		INSERT INTO integration.etax_submissions (billing_id, attempt, status)
		SELECT b.id, 1 + coalesce((SELECT max(attempt) FROM integration.etax_submissions WHERE billing_id = b.id), 0), 'SENT' FROM finance.ar_billings b WHERE b.id = $1 AND b.vat_amount > 0
		RETURNING id, (SELECT c.client_tax_id IS NOT NULL FROM finance.ar_billings b JOIN project.client_contracts c ON c.id = b.contract_id WHERE b.id = $1)`, billing).Scan(&id, &hasTaxID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !hasTaxID { // ตาราง contracts รับเฉพาะค่าว่างหรือ 13 หลัก
		return failETax(ctx, tx, id, billing, "INVALID_TAX_ID", messageTaxID)
	}
	return jobs.Enqueue(ctx, tx, JobETax, "", etaxJob{id})
}

func failETax(ctx context.Context, tx pgx.Tx, id, billing uuid.UUID, code, message string) error {
	if _, err := tx.Exec(ctx, `UPDATE integration.etax_submissions SET status = 'FAILED', error_code = $2, error_message = $3, finished_at = now() WHERE id = $1`, id, code, message); err != nil {
		return err
	}
	if err := settle(ctx, tx, billing); err != nil {
		return err
	}
	var docNo string
	if err := tx.QueryRow(ctx, `SELECT doc_no FROM finance.ar_billings WHERE id = $1`, billing).Scan(&docNo); err != nil {
		return err
	}
	if err := notify.Role(ctx, tx, "SENIOR_ACCOUNTANT", "ETAX_FAILED", "ส่ง e-Tax ของ "+docNo+" ไม่สำเร็จ ("+code+")", "/billings/"+billing.String()); err != nil {
		return err
	}
	return audit.Write(ctx, tx, audit.SystemUser, "ETAX_FAILED", docBilling, billing.String(), map[string]any{"doc_no": docNo, "code": code, "message": message})
}

type etaxRequest struct {
	DocumentNo   string          `json:"documentNo"`
	DocumentDate string          `json:"documentDate"`
	BuyerName    string          `json:"buyerName"`
	BuyerTaxID   string          `json:"buyerTaxId"`
	Description  string          `json:"description"`
	Net          decimal.Decimal `json:"netAmount"`
	VATRate      decimal.Decimal `json:"vatRate"`
	VAT          decimal.Decimal `json:"vatAmount"`
	Total        decimal.Decimal `json:"totalAmount"`
}

type etaxResponse struct {
	Reference string `json:"reference"`
	PDF       []byte `json:"signedPdf"` // base64
	XML       []byte `json:"signedXml"`
}

// SubmitETax ส่งบิลให้ผู้ให้บริการ e-Tax หนึ่งครั้ง (FR-7.4) คิวงานเรียกซ้ำเมื่อคืน error
// เงินประกันที่ลูกค้าหักไว้ไม่ลดฐานภาษี ยอดในใบกำกับจึงเป็นมูลค่างานหักเงินล่วงหน้า
func (s *Service) SubmitETax(ctx context.Context, id uuid.UUID) error {
	var failure error
	err := s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		var billing uuid.UUID
		var status string
		var tries int
		var in etaxRequest
		if err := tx.QueryRow(ctx, `SELECT billing_id FROM integration.etax_submissions WHERE id = $1`, id).Scan(&billing); err != nil {
			return err
		}
		if _, err := lockBilling(ctx, tx, billing); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `
			SELECT e.status, e.tries + 1, b.doc_no, b.document_date::text, p.client_name, c.client_tax_id, b.description, b.gross_amount - b.advance_deduct, b.vat_rate, b.vat_amount, b.gross_amount - b.advance_deduct + b.vat_amount
			FROM integration.etax_submissions e JOIN finance.ar_billings b ON b.id = e.billing_id JOIN project.client_contracts c ON c.id = b.contract_id JOIN project.projects p ON p.id = b.project_id WHERE e.id = $1`, id).
			Scan(&status, &tries, &in.DocumentNo, &in.DocumentDate, &in.BuyerName, &in.BuyerTaxID, &in.Description, &in.Net, &in.VATRate, &in.VAT, &in.Total); err != nil {
			return err
		}
		if status != "SENT" {
			return nil
		}
		var out etaxResponse
		failure = s.etax.Call(ctx, http.MethodPost, id.String(), in, &out)
		if failure == nil && (len(out.PDF) == 0 || len(out.XML) == 0) {
			failure = errors.New("response has no signed PDF or XML")
		}
		if failure == nil {
			return s.finishETax(ctx, tx, id, billing, in.DocumentNo, out)
		}
		if rejected := new(remote.Rejected); errors.As(failure, &rejected) {
			failure = nil
			code := rejected.Code
			if code == "" {
				code = fmt.Sprintf("HTTP_%d", rejected.Status)
			}
			return failETax(ctx, tx, id, billing, code, rejected.Message)
		}
		if _, err := tx.Exec(ctx, `UPDATE integration.etax_submissions SET tries = $2, error_message = $3 WHERE id = $1`, id, tries, failure.Error()); err != nil || tries < etaxTries {
			return err
		}
		return failETax(ctx, tx, id, billing, "GATEWAY_UNAVAILABLE", failure.Error())
	})
	return errors.Join(err, failure)
}

func (s *Service) finishETax(ctx context.Context, tx pgx.Tx, id, billing uuid.UUID, docNo string, out etaxResponse) error {
	var files [2]uuid.UUID
	for i, f := range []struct {
		data      []byte
		ext, kind string
	}{{out.PDF, ".pdf", "application/pdf"}, {out.XML, ".xml", "application/xml"}} {
		files[i] = uuid.New()
		key, sum := "etax/"+files[i].String()+f.ext, sha256.Sum256(f.data)
		if _, err := tx.Exec(ctx, `
			INSERT INTO core.attachments (id, entity_type, entity_id, project_id, object_key, file_name, content_type, size_bytes, sha256, source, is_financial_evidence, uploaded_by)
			SELECT $1, $2, b.id, b.project_id, $4, $5, $6, $7, $8, 'EXTERNAL_SYSTEM', true, $9 FROM finance.ar_billings b WHERE b.id = $3`,
			files[i], docBilling, billing, key, docNo+f.ext, f.kind, len(f.data), sum[:], audit.SystemUser); err != nil {
			return err
		}
		if err := s.files.Put(ctx, key, f.kind, f.data); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE integration.etax_submissions SET status = 'ISSUED', tries = tries + 1, error_message = NULL, reference = $2, signed_pdf = $3, signed_xml = $4, finished_at = now() WHERE id = $1`,
		id, out.Reference, files[0], files[1]); err != nil {
		return err
	}
	if err := settle(ctx, tx, billing); err != nil {
		return err
	}
	return audit.Write(ctx, tx, audit.SystemUser, "ETAX_ISSUED", docBilling, billing.String(), map[string]any{"doc_no": docNo, "reference": out.Reference})
}

// SendETax ส่งใหม่หลังแก้ข้อมูล หรือส่งบิลที่อนุมัติก่อนเชื่อมต่อผู้ให้บริการ
func (s *Service) SendETax(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		ClientTaxID string `json:"clientTaxId"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	in.ClientTaxID = strings.TrimSpace(in.ClientTaxID)
	if !valid.TaxID(in.ClientTaxID) {
		return httpx.Invalid(map[string]string{"clientTaxId": messageTaxID})
	}
	if !s.etax.Configured() {
		return httpx.NewError(http.StatusUnprocessableEntity, "NOT_CONNECTED", "ยังไม่ได้เชื่อมต่อผู้ให้บริการ e-Tax")
	}
	ctx := r.Context()
	return s.change(w, r, s.respondBilling, func(tx pgx.Tx, u *auth.User, id uuid.UUID) error {
		b, err := lockBilling(ctx, tx, id)
		if err != nil {
			return err
		}
		last, err := latestETax(ctx, tx, id)
		if err != nil {
			return err
		}
		if !slices.Contains([]string{"APPROVED", "ETAX_FAILED", "PARTIALLY_PAID", "PAID"}, b.Status) || b.Amounts.VAT.Sign() == 0 || last != nil && last.Status != etaxFailed {
			return httpx.ErrConflict
		}
		tag, err := tx.Exec(ctx, `UPDATE project.client_contracts SET client_tax_id = $2 WHERE id = $1 AND client_tax_id IS DISTINCT FROM $2`, b.Contract, in.ClientTaxID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			if err := audit.Write(ctx, tx, u.ID, "UPDATE_TAX_ID", "CLIENT_CONTRACT", b.Contract.String(), map[string]any{"client_tax_id": in.ClientTaxID, "billing": b.DocNo}); err != nil {
				return err
			}
		}
		if err := s.startETax(ctx, tx, id); err != nil {
			return err
		}
		if err := settle(ctx, tx, id); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "SEND_ETAX", docBilling, id.String(), map[string]any{"doc_no": b.DocNo})
	})
}

// GetETaxFile ส่งใบกำกับภาษีที่ลงลายมือชื่อแล้ว ให้ดาวน์โหลดเท่านั้นเพราะ XML จากภายนอกไม่ควรเปิดในหน้าเว็บของระบบ
func (s *Service) GetETaxFile(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	kind := r.PathValue("kind")
	if kind != "pdf" && kind != "xml" {
		return httpx.ErrNotFound
	}
	ctx := r.Context()
	var key, name, contentType string
	err = s.db.InTx(ctx, auth.Current(ctx).Scope, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT a.object_key, a.file_name, a.content_type FROM finance.ar_billings b JOIN integration.etax_submissions e ON e.billing_id = b.id AND e.status = 'ISSUED'
			JOIN core.attachments a ON a.id = CASE $2 WHEN 'pdf' THEN e.signed_pdf ELSE e.signed_xml END WHERE b.id = $1 ORDER BY e.attempt DESC LIMIT 1`, id, kind).Scan(&key, &name, &contentType)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.ErrNotFound
	}
	if err != nil {
		return err
	}
	file, err := s.files.Open(ctx, key)
	if err != nil {
		return err
	}
	defer file.Close()
	var data bytes.Buffer // อ่านให้ครบก่อนส่ง header เพื่อให้ตอบ error ได้ถ้าไฟล์อ่านไม่ได้
	if _, err := io.Copy(&data, file); err != nil {
		return err
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	_, _ = data.WriteTo(w)
	return nil
}
