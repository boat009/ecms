package cost

import (
	"context"
	"errors"
	"net/http"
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

const docTransfer = "BUDGET_TRANSFER"

// TransferSide คือ WBS ฝั่งหนึ่งของการโอนงบ
type TransferSide struct {
	ProjectID   uuid.UUID `json:"projectId"`
	ProjectCode string    `json:"projectCode"`
	WBSID       uuid.UUID `json:"wbsId"`
	WBSCode     string    `json:"wbsCode"`
	WBSName     string    `json:"wbsName"`
}

type TransferSummary struct {
	ID        uuid.UUID       `json:"id"`
	DocNo     string          `json:"docNo"`
	From      TransferSide    `json:"from"`
	To        TransferSide    `json:"to"`
	Amount    decimal.Decimal `json:"amount"`
	Reason    string          `json:"reason"`
	Status    string          `json:"status"`
	CreatedBy string          `json:"createdBy"`
	CreatedAt time.Time       `json:"createdAt"`
	CreatorID uuid.UUID       `json:"-"`
	Version   int             `json:"version"`
}

// งบโอนข้ามโครงการได้ จึงอ่านด้วย SystemScope แล้วกรองด้วย canSee แทน RLS
const transferSQL = `
	SELECT t.id, t.doc_no, fp.id, fp.code, fw.id, fw.code, fw.name_th, tp.id, tp.code, tw.id, tw.code, tw.name_th, t.amount, t.reason, t.status, u.display_name, t.created_at, t.created_by, t.version
	FROM cost.budget_transfers t JOIN project.projects fp ON fp.id = t.from_project_id JOIN project.wbs_codes fw ON fw.id = t.from_wbs_id
	JOIN project.projects tp ON tp.id = t.to_project_id JOIN project.wbs_codes tw ON tw.id = t.to_wbs_id JOIN iam.users u ON u.id = t.created_by`

func scanTransfers(ctx context.Context, tx pgx.Tx, where string, args ...any) ([]TransferSummary, error) {
	rows, err := tx.Query(ctx, transferSQL+where, args...)
	if err != nil {
		return nil, err
	}
	return pgx.AppendRows([]TransferSummary{}, rows, func(row pgx.CollectableRow) (t TransferSummary, err error) {
		err = row.Scan(&t.ID, &t.DocNo, &t.From.ProjectID, &t.From.ProjectCode, &t.From.WBSID, &t.From.WBSCode, &t.From.WBSName,
			&t.To.ProjectID, &t.To.ProjectCode, &t.To.WBSID, &t.To.WBSCode, &t.To.WBSName, &t.Amount, &t.Reason, &t.Status, &t.CreatedBy, &t.CreatedAt, &t.CreatorID, &t.Version)
		return t, err
	})
}

// canSee ผู้ยื่นคำร้องที่ไม่มีสิทธิ์อ่านทั้งทะเบียนเห็นเฉพาะใบของตนเอง
func (t TransferSummary) canSee(u *auth.User) bool {
	return t.CreatorID == u.ID || u.Can("budget_transfer", "READ") && (u.Scope.Includes(t.From.ProjectID) || u.Scope.Includes(t.To.ProjectID))
}

func (s *Service) ListTransfers(w http.ResponseWriter, r *http.Request) error {
	u := auth.Current(r.Context())
	out := []TransferSummary{}
	err := s.db.InTx(r.Context(), db.SystemScope, func(tx pgx.Tx) error {
		all, err := scanTransfers(r.Context(), tx, ` ORDER BY t.created_at DESC, t.id LIMIT 500`)
		for _, t := range all {
			if t.canSee(u) {
				out = append(out, t)
			}
		}
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

type Transfer struct {
	TransferSummary
	FromRemaining *decimal.Decimal    `json:"fromRemaining"`
	ToRemaining   *decimal.Decimal    `json:"toRemaining"`
	CanEdit       bool                `json:"canEdit"`
	Route         *approval.RouteView `json:"route"`
}

func (s *Service) GetTransfer(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondTransfer(w, r, http.StatusOK, id)
}

func (s *Service) respondTransfer(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var d Transfer
	err := s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		list, err := scanTransfers(ctx, tx, ` WHERE t.id = $1`, id)
		if err != nil {
			return err
		}
		if len(list) == 0 || !list[0].canSee(u) {
			return httpx.ErrNotFound
		}
		d.TransferSummary = list[0]
		remaining := func(side TransferSide) (left *decimal.Decimal, err error) {
			if u.HidesCost {
				return nil, nil
			}
			err = tx.QueryRow(ctx, `SELECT (SELECT control_budget - committed - uninstalled - actual FROM cost.project_budgets WHERE project_id = $1 AND wbs_id = $2)`, side.ProjectID, side.WBSID).Scan(&left)
			return left, err
		}
		if d.FromRemaining, err = remaining(d.From); err != nil {
			return err
		}
		if d.ToRemaining, err = remaining(d.To); err != nil {
			return err
		}
		d.CanEdit = d.CreatorID == u.ID && (d.Status == "DRAFT" || d.Status == "RETURNED")
		d.Route, err = approval.LatestRoute(ctx, tx, docTransfer, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, status, d)
}

type TransferInput struct {
	FromProjectID uuid.UUID       `json:"fromProjectId"`
	FromWBSID     uuid.UUID       `json:"fromWbsId"`
	ToProjectID   uuid.UUID       `json:"toProjectId"`
	ToWBSID       uuid.UUID       `json:"toWbsId"`
	Amount        decimal.Decimal `json:"amount"`
	Reason        string          `json:"reason"`
	Version       int             `json:"version"`
}

func readTransfer(w http.ResponseWriter, r *http.Request) (in TransferInput, err error) {
	if err = httpx.Decode(w, r, &in); err != nil {
		return in, err
	}
	u := auth.Current(r.Context())
	f := valid.Fields{}
	f.Text(&in.Reason, "reason", "โปรดระบุเหตุผลที่โอนงบ")
	f.Check(in.Amount.Sign() > 0 && valid.Decimal(in.Amount, 2), "amount", "จำนวนเงินต้องมากกว่า 0 และมีทศนิยมไม่เกิน 2 ตำแหน่ง")
	f.Check(u.Scope.Includes(in.FromProjectID), "fromProjectId", "โปรดเลือกโครงการที่คุณดูแล")
	f.Check(u.Scope.Includes(in.ToProjectID), "toProjectId", "โปรดเลือกโครงการที่คุณดูแล")
	f.Check(in.FromProjectID != in.ToProjectID || in.FromWBSID != in.ToWBSID, "toWbsId", "ต้นทางและปลายทางต้องไม่ใช่ WBS เดียวกัน")
	return in, f.Err()
}

// checkTransfer ล็อกงบต้นทางและตรวจว่าโอนได้ WBS ปลายทางที่ยังไม่มีงบจะเปิดงบ 0 ให้เมื่ออนุมัติ
func checkTransfer(ctx context.Context, tx pgx.Tx, in TransferInput) error {
	from, err := Lock(ctx, tx, in.FromProjectID, in.FromWBSID)
	if invalid := new(httpx.Error); errors.As(err, &invalid) {
		return httpx.Invalid(map[string]string{"fromWbsId": "WBS นี้ยังไม่มี Control Budget ในโครงการ"})
	}
	if err != nil {
		return err
	}
	if left := from.Remaining(); in.Amount.GreaterThan(left) {
		return httpx.Invalid(map[string]string{"amount": "งบต้นทางคงเหลือ " + left.StringFixed(2) + " บาท โอนเกินไม่ได้"})
	}
	var ok bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM project.wbs_codes WHERE id = $2 AND is_active) AND EXISTS (SELECT 1 FROM cost.project_budgets WHERE project_id = $1)`, in.ToProjectID, in.ToWBSID).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return httpx.Invalid(map[string]string{"toWbsId": "WBS ถูกปิดใช้ หรือโครงการปลายทางยังไม่มี BOQ ที่อนุมัติ"})
	}
	return nil
}

func (s *Service) CreateTransfer(w http.ResponseWriter, r *http.Request) error {
	in, err := readTransfer(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	var id uuid.UUID
	err = s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, in, func() (id uuid.UUID, err error) {
			if err := checkTransfer(ctx, tx, in); err != nil {
				return id, err
			}
			docNo, err := db.NextDocNo(ctx, tx, "BT")
			if err != nil {
				return id, err
			}
			if err := tx.QueryRow(ctx, `
				INSERT INTO cost.budget_transfers (doc_no, from_project_id, from_wbs_id, to_project_id, to_wbs_id, amount, reason, created_by) VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`,
				docNo, in.FromProjectID, in.FromWBSID, in.ToProjectID, in.ToWBSID, in.Amount, in.Reason, u.ID).Scan(&id); err != nil {
				return id, err
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", docTransfer, id.String(), map[string]any{"doc_no": docNo, "amount": in.Amount})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondTransfer(w, r, http.StatusCreated, id)
}

func lockTransfer(ctx context.Context, tx pgx.Tx, id uuid.UUID) (TransferSummary, error) {
	list, err := scanTransfers(ctx, tx, ` WHERE t.id = $1 FOR UPDATE OF t`, id)
	if err != nil {
		return TransferSummary{}, err
	}
	if len(list) == 0 {
		return TransferSummary{}, httpx.ErrNotFound
	}
	return list[0], nil
}

func draftTransfer(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID, version int) (TransferSummary, error) {
	t, err := lockTransfer(ctx, tx, id)
	switch {
	case err != nil:
		return t, err
	case !t.canSee(u):
		return t, httpx.ErrNotFound
	case t.CreatorID != u.ID:
		return t, httpx.ErrForbidden
	case t.Version != version || t.Status != "DRAFT" && t.Status != "RETURNED":
		return t, httpx.ErrConflict
	}
	return t, nil
}

func (s *Service) UpdateTransfer(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	in, err := readTransfer(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		t, err := draftTransfer(ctx, tx, u, id, in.Version)
		if err != nil {
			return err
		}
		if err := checkTransfer(ctx, tx, in); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE cost.budget_transfers SET from_project_id = $2, from_wbs_id = $3, to_project_id = $4, to_wbs_id = $5, amount = $6, reason = $7, version = version + 1 WHERE id = $1`,
			id, in.FromProjectID, in.FromWBSID, in.ToProjectID, in.ToWBSID, in.Amount, in.Reason); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docTransfer, id.String(), map[string]any{"doc_no": t.DocNo, "amount": in.Amount})
	})
	if err != nil {
		return err
	}
	return s.respondTransfer(w, r, http.StatusOK, id)
}

func (t TransferSummary) input() TransferInput {
	return TransferInput{FromProjectID: t.From.ProjectID, FromWBSID: t.From.WBSID, ToProjectID: t.To.ProjectID, ToWBSID: t.To.WBSID, Amount: t.Amount}
}

func (s *Service) SubmitTransfer(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		t, err := draftTransfer(ctx, tx, u, id, version)
		if err != nil {
			return err
		}
		if err := checkTransfer(ctx, tx, t.input()); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE cost.budget_transfers SET status = 'PENDING_APPROVAL', version = version + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		variant := "SAME_PROJECT"
		if t.From.ProjectID != t.To.ProjectID {
			variant = "CROSS_PROJECT"
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{DocType: docTransfer, DocID: id, DocNo: t.DocNo, Variant: variant,
			Title:     strings.Join([]string{"โอนงบ", t.From.ProjectCode, t.From.WBSCode, "ไป", t.To.ProjectCode, t.To.WBSCode}, " "),
			ProjectID: &t.From.ProjectID, Amount: t.Amount, RoutedAmount: t.Amount, CreatedBy: u.ID})
	})
	if err != nil {
		return err
	}
	return s.respondTransfer(w, r, http.StatusOK, id)
}

func (s *Service) CancelTransfer(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		t, err := draftTransfer(ctx, tx, u, id, version)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE cost.budget_transfers SET status = 'CANCELLED', version = version + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "CANCEL", docTransfer, id.String(), map[string]any{"doc_no": t.DocNo})
	})
	if err != nil {
		return err
	}
	return s.respondTransfer(w, r, http.StatusOK, id)
}

// onTransferDecided ย้าย Control Budget เมื่ออนุมัติครบ ถ้างบต้นทางถูกใช้ไประหว่างรอจนไม่พอ ผู้อนุมัติคนสุดท้ายจะอนุมัติไม่ได้
func (s *Service) onTransferDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, actor uuid.UUID) error {
	t, err := lockTransfer(ctx, tx, id)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE cost.budget_transfers SET status = $2, version = version + 1 WHERE id = $1`, id, outcome); err != nil || outcome != approval.Approved {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO cost.project_budgets (project_id, wbs_id, control_budget) VALUES ($1, $2, 0) ON CONFLICT DO NOTHING`, t.To.ProjectID, t.To.WBSID); err != nil {
		return err
	}
	// ล็อกสองแถวเรียงลำดับเดียวกันเสมอ เพื่อไม่ให้ใบโอนสวนทางกันเกิด deadlock
	if _, err := tx.Exec(ctx, `
		SELECT 1 FROM cost.project_budgets WHERE (project_id, wbs_id) IN (($1::uuid, $2::uuid), ($3::uuid, $4::uuid)) ORDER BY project_id, wbs_id FOR UPDATE`,
		t.From.ProjectID, t.From.WBSID, t.To.ProjectID, t.To.WBSID); err != nil {
		return err
	}
	today := db.Today()
	left, err := Post(ctx, tx, Entry{ProjectID: t.From.ProjectID, WBSID: t.From.WBSID, Event: "TRANSFER_OUT", SourceType: docTransfer, SourceID: id, Control: t.Amount.Neg(), DocumentDate: today, PostingDate: today, By: actor})
	if db.Violates(err, "project_budgets_control_budget_check") || err == nil && left.IsNegative() {
		return httpx.NewError(http.StatusUnprocessableEntity, "OVER_BUDGET", "งบต้นทางถูกใช้ไประหว่างรออนุมัติจนไม่พอโอน โปรดส่งกลับให้ผู้จัดทำแก้จำนวน")
	}
	if err != nil {
		return err
	}
	_, err = Post(ctx, tx, Entry{ProjectID: t.To.ProjectID, WBSID: t.To.WBSID, Event: "TRANSFER_IN", SourceType: docTransfer, SourceID: id, Control: t.Amount, DocumentDate: today, PostingDate: today, By: actor})
	return err
}
