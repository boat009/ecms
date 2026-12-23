package procurement

import (
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
)

type BOQItem struct {
	WBSID     uuid.UUID       `json:"wbsId"`
	ItemID    uuid.UUID       `json:"itemId"`
	BOQQty    decimal.Decimal `json:"boqQty"`
	Requested decimal.Decimal `json:"requestedQty"`
	Remaining decimal.Decimal `json:"remainingQty"`
}

// ListBOQItems คืนปริมาณคงเหลือใน BOQ ต่อ WBS และสินค้า ไม่มีราคา ผู้ใช้หน้างานจึงเรียกได้ (SRS 2.2)
func (s *Service) ListBOQItems(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	u := auth.Current(r.Context())
	var out []BOQItem
	err = s.db.InTx(r.Context(), u.Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[BOQItem](r.Context(), tx, `
			SELECT b.wbs_id, b.item_id, b.qty, coalesce(p.qty, 0), b.qty - coalesce(p.qty, 0)
			FROM (SELECT l.wbs_id, l.item_id, sum(l.qty) AS qty FROM cost.boq_lines l JOIN cost.boqs q ON q.id = l.boq_id
			      WHERE q.project_id = $1 AND q.status = 'APPROVED_LOCKED' AND l.item_id IS NOT NULL GROUP BY 1, 2) b
			LEFT JOIN (SELECT r.wbs_id, l.item_id, sum(l.qty) AS qty FROM procurement.pr_lines l JOIN procurement.purchase_requisitions r ON r.id = l.pr_id
			      WHERE r.project_id = $1 AND r.status IN ('PENDING_APPROVAL','APPROVED','ORDERED') GROUP BY 1, 2) p USING (wbs_id, item_id)
			ORDER BY 1, 2`, id)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}
