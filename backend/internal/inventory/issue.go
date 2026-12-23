package inventory

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/auth"
	"ecms/backend/internal/cost"
	"ecms/backend/internal/finance"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/valid"
)

const docIssue = "ISSUE"

type IssueInput struct {
	ProjectID    uuid.UUID `json:"projectId"`
	WBSID        uuid.UUID `json:"wbsId"`
	DocumentDate string    `json:"documentDate"`
	IssuedTo     string    `json:"issuedTo"`
	Lines        []QtyLine `json:"lines"`
}

func (in *IssueInput) validate() error {
	f := valid.Fields{}
	f.Check(in.ProjectID != uuid.Nil, "projectId", "โปรดเลือกโครงการ")
	f.Check(in.WBSID != uuid.Nil, "wbsId", "โปรดเลือก WBS")
	f.Check(valid.Date(in.DocumentDate) && in.DocumentDate <= db.Today(), "documentDate", "ต้องเป็นวันที่ไม่เกินวันนี้")
	f.Text(&in.IssuedTo, "issuedTo", "โปรดระบุผู้รับของไปใช้")
	checkQtyLines(f, in.Lines)
	return f.Err()
}

type IssueLine struct {
	ItemCode string           `json:"itemCode"`
	ItemName string           `json:"itemName"`
	Unit     string           `json:"unit"`
	Qty      decimal.Decimal  `json:"qty"`
	Value    *decimal.Decimal `json:"value"`
}

type Issue struct {
	ID           uuid.UUID        `json:"id"`
	DocNo        string           `json:"docNo"`
	ProjectCode  string           `json:"projectCode"`
	ProjectName  string           `json:"projectName"`
	WBSCode      string           `json:"wbsCode"`
	WBSName      string           `json:"wbsName"`
	DocumentDate string           `json:"documentDate"`
	PostingDate  string           `json:"postingDate"`
	IssuedTo     string           `json:"issuedTo"`
	IssuedBy     string           `json:"issuedBy"`
	Value        *decimal.Decimal `json:"value"`
	CreatedAt    time.Time        `json:"createdAt"`
	Lines        []IssueLine      `json:"lines"`
}

const issueSQL = `
	SELECT m.id, m.doc_no, p.code, p.name, w.code, w.name_th, m.document_date::text, m.posting_date::text, m.issued_to, u.display_name,
	  (SELECT sum(value) FROM inventory.material_issue_lines WHERE issue_id = m.id), m.created_at,
	  (SELECT jsonb_agg(jsonb_build_object('itemCode', i.code, 'itemName', i.name || ' ' || i.spec, 'unit', i.unit, 'qty', trim_scale(l.qty)::text, 'value', l.value::text) ORDER BY i.code)
	   FROM inventory.material_issue_lines l JOIN inventory.items i ON i.id = l.item_id WHERE l.issue_id = m.id)
	FROM inventory.material_issues m JOIN project.projects p ON p.id = m.project_id JOIN project.wbs_codes w ON w.id = m.wbs_id JOIN iam.users u ON u.id = m.issued_by`

func hideIssueCost(u *auth.User, list []Issue) {
	if !u.HidesCost {
		return
	}
	for i := range list {
		list[i].Value = nil
		for j := range list[i].Lines {
			list[i].Lines[j].Value = nil
		}
	}
}

func (s *Service) ListIssues(w http.ResponseWriter, r *http.Request) error {
	u := auth.Current(r.Context())
	var out []Issue
	err := s.db.InTx(r.Context(), u.Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[Issue](r.Context(), tx, issueSQL+` ORDER BY m.created_at DESC, m.id LIMIT 300`)
		return err
	})
	if err != nil {
		return err
	}
	hideIssueCost(u, out)
	return httpx.JSON(w, http.StatusOK, out)
}

// CreateIssue เบิกวัสดุไปติดตั้ง ย้ายมูลค่าจาก Uninstalled เป็น Actual ของ WBS เดียวกันทันที (FR-3.5) เบิกเกินยอดไม่ได้
func (s *Service) CreateIssue(w http.ResponseWriter, r *http.Request) error {
	var in IssueInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if !u.HasRole(siteStaff...) {
		return httpx.ErrForbidden
	}
	var out []Issue
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		id, err := idem.Create(ctx, tx, r, u.ID, in, func() (id uuid.UUID, err error) {
			if !u.Scope.Includes(in.ProjectID) {
				return id, httpx.Invalid(map[string]string{"projectId": "ไม่พบโครงการนี้"})
			}
			house, err := siteWarehouse(ctx, tx, in.ProjectID)
			if err != nil {
				return id, err
			}
			posting, err := finance.PostingDate(ctx, tx, in.DocumentDate)
			if err != nil {
				return id, err
			}
			docNo, err := db.NextDocNo(ctx, tx, "MI")
			if err != nil {
				return id, err
			}
			if err := tx.QueryRow(ctx, `
				INSERT INTO inventory.material_issues (doc_no, project_id, warehouse_id, wbs_id, document_date, posting_date, issued_by, issued_to)
				SELECT $1, $2, $3, id, $5, $6, $7, $8 FROM project.wbs_codes WHERE id = $4 RETURNING id`,
				docNo, in.ProjectID, house.ID, in.WBSID, in.DocumentDate, posting, u.ID, in.IssuedTo).Scan(&id); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return id, httpx.Invalid(map[string]string{"wbsId": "ไม่พบ WBS นี้"})
				}
				return id, err
			}
			if _, err := cost.Lock(ctx, tx, in.ProjectID, in.WBSID); err != nil {
				return id, err
			}
			keys := make([]Key, len(in.Lines))
			for i, l := range in.Lines {
				keys[i] = Key{WarehouseID: house.ID, ItemID: l.ItemID, WBSID: &in.WBSID}
			}
			if err := knownItems(ctx, tx, in.Lines); err != nil {
				return id, err
			}
			if err := Lock(ctx, tx, keys...); err != nil {
				return id, err
			}
			doc := Doc{Type: docIssue, ID: id, DocumentDate: in.DocumentDate, PostingDate: posting, By: u.ID}
			f, total := valid.Fields{}, decimal.Zero
			for i, l := range in.Lines {
				value, err := Take(ctx, tx, keys[i], "ISSUE", l.Qty, doc)
				if errors.Is(err, ErrInsufficientStock) {
					b, err := lockBalance(ctx, tx, keys[i])
					if err != nil {
						return id, err
					}
					f.Check(false, fmt.Sprintf("lines.%d.qty", i), "เบิกได้ไม่เกิน "+b.available().String())
					continue
				}
				if err != nil {
					return id, err
				}
				total = total.Add(value)
				if _, err := tx.Exec(ctx, `INSERT INTO inventory.material_issue_lines (issue_id, item_id, qty, value) VALUES ($1, $2, $3, $4)`, id, l.ItemID, l.Qty, value); err != nil {
					return id, err
				}
			}
			if err := f.Err(); err != nil {
				return id, err
			}
			if _, err := cost.Post(ctx, tx, cost.Entry{ProjectID: in.ProjectID, WBSID: in.WBSID, Event: "ISSUE", SourceType: docIssue, SourceID: id, Uninstalled: total.Neg(), Actual: total,
				DocumentDate: in.DocumentDate, PostingDate: posting, By: u.ID}); err != nil {
				return id, err
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", docIssue, id.String(), map[string]any{"doc_no": docNo, "lines": in.Lines, "issued_to": in.IssuedTo})
		})
		if err != nil {
			return err
		}
		out, err = db.List[Issue](ctx, tx, issueSQL+` WHERE m.id = $1`, id)
		return err
	})
	if err != nil {
		return err
	}
	hideIssueCost(u, out)
	return httpx.JSON(w, http.StatusCreated, out[0])
}
