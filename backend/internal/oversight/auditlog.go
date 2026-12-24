package oversight

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/jobs"
	"ecms/backend/internal/platform/valid"
)

const auditPage = 50

// systemEntities คือรายการที่ System Admin ดูได้ เอกสารธุรกิจอยู่นอกหน้าที่ของบทบาทนี้ (SOD-10)
var systemEntities = []string{"USER", "ROLE", "DELEGATION", "CONTROL_PARAMETER", "TOA_VERSION", "ACCESS_REVIEW", "EMPLOYEE", auth.EntityRequest}

type AuditEntry struct {
	Seq        int64           `json:"seq"`
	OccurredAt time.Time       `json:"occurredAt"`
	Actor      string          `json:"actor"`
	Action     string          `json:"action"`
	EntityType string          `json:"entityType"`
	EntityID   string          `json:"entityId"`
	DocNo      *string         `json:"docNo"`
	Detail     json.RawMessage `json:"detail"`
	RequestID  *string         `json:"requestId"`
	PrevHash   string          `json:"prevHash"`
	Hash       string          `json:"hash"`
}

// visibleEntities คืน nil เมื่อดูได้ทุกชนิด
func visibleEntities(u *auth.User) []string {
	if u.HasRole("INTERNAL_AUDIT", "MD", "CFO") {
		return nil
	}
	return systemEntities
}

func (s *Service) ListAuditLog(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	f := valid.Fields{}
	day := func(name string) *time.Time {
		if q.Get(name) == "" {
			return nil
		}
		t, err := time.ParseInLocation(time.DateOnly, q.Get(name), db.Bangkok)
		f.Check(err == nil, name, "วันที่ไม่ถูกต้อง")
		return &t
	}
	from, to := day("from"), day("to")
	if to != nil {
		next := to.AddDate(0, 0, 1)
		to = &next
	}
	var before int64
	if v := q.Get("before"); v != "" {
		var err error
		before, err = strconv.ParseInt(v, 10, 64)
		f.Check(err == nil && before > 0, "before", "ตำแหน่งหน้าไม่ถูกต้อง")
	}
	if err := f.Err(); err != nil {
		return err
	}
	search := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.TrimSpace(q.Get("q")))

	ctx, u := r.Context(), auth.Current(r.Context())
	var out struct {
		Entries []AuditEntry      `json:"entries"`
		Names   map[string]string `json:"names"` // ชื่อผู้ใช้ของทุก id ที่อยู่ใน detail
		Next    *int64            `json:"next"`
	}
	if err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		out.Entries, err = db.List[AuditEntry](ctx, tx, `
			SELECT a.seq, a.occurred_at, u.display_name, a.action, upper(a.entity_type), a.entity_id, a.detail ->> 'doc_no', a.detail - 'doc_no', a.request_id, encode(a.prev_hash, 'hex'), encode(a.hash, 'hex')
			FROM core.audit_log a JOIN iam.users u ON u.id = a.actor_id
			WHERE ($1::timestamptz IS NULL OR a.occurred_at >= $1) AND ($2::timestamptz IS NULL OR a.occurred_at < $2)
			  AND ($3 = '' OR a.action = $3) AND ($4 = '' OR upper(a.entity_type) = $4) AND ($5::text[] IS NULL OR upper(a.entity_type) = ANY ($5))
			  AND ($6 = 0 OR a.seq < $6)
			  AND ($7 = '' OR u.display_name ILIKE '%' || $7 || '%' OR a.detail ->> 'doc_no' ILIKE '%' || $7 || '%' OR a.request_id = $8 OR a.entity_id = $8
			    OR a.entity_id IN (SELECT d.id::text FROM core.documents d WHERE d.doc_no ILIKE '%' || $7 || '%'))
			ORDER BY a.seq DESC LIMIT $9`,
			from, to, q.Get("action"), q.Get("entityType"), visibleEntities(u), before, search, strings.TrimSpace(q.Get("q")), auditPage+1)
		if err != nil {
			return err
		}
		if len(out.Entries) > auditPage {
			out.Entries = out.Entries[:auditPage]
			out.Next = &out.Entries[auditPage-1].Seq
		}
		if err := addDocNumbers(ctx, tx, out.Entries); err != nil {
			return err
		}
		out.Names, err = userNames(ctx, tx, out.Entries)
		return err
	}); err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// addDocNumbers เติมเลขที่เอกสารให้รายการที่ไม่ได้บันทึกเลขไว้ใน detail
func addDocNumbers(ctx context.Context, tx pgx.Tx, entries []AuditEntry) error {
	var ids []uuid.UUID
	for _, e := range entries {
		if id, err := uuid.Parse(e.EntityID); err == nil && e.DocNo == nil {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `
		SELECT id::text, doc_no FROM core.documents WHERE id = ANY ($1)
		UNION ALL SELECT id::text, code FROM project.projects WHERE id = ANY ($1)
		UNION ALL SELECT id::text, display_name FROM iam.users WHERE id = ANY ($1)`, ids)
	if err != nil {
		return err
	}
	numbers := map[string]string{}
	var id, no string
	if _, err := pgx.ForEachRow(rows, []any{&id, &no}, func() error { numbers[id] = no; return nil }); err != nil {
		return err
	}
	for i := range entries {
		if no, ok := numbers[entries[i].EntityID]; ok && entries[i].DocNo == nil {
			entries[i].DocNo = &no
		}
	}
	return nil
}

func userNames(ctx context.Context, tx pgx.Tx, entries []AuditEntry) (map[string]string, error) {
	var ids []uuid.UUID
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case string:
			if id, err := uuid.Parse(v); err == nil && len(v) == 36 {
				ids = append(ids, id)
			}
		case []any:
			for _, x := range v {
				walk(x)
			}
		case map[string]any:
			for _, x := range v {
				walk(x)
			}
		}
	}
	for _, e := range entries {
		var detail any
		if err := json.Unmarshal(e.Detail, &detail); err != nil {
			return nil, err
		}
		walk(detail)
	}
	names := map[string]string{}
	rows, err := tx.Query(ctx, `SELECT id::text, display_name FROM iam.users WHERE id = ANY ($1)`, ids)
	if err != nil {
		return nil, err
	}
	var id, name string
	_, err = pgx.ForEachRow(rows, []any{&id, &name}, func() error { names[id] = name; return nil })
	return names, err
}

type AuditFilters struct {
	Actions     []string `json:"actions"`
	EntityTypes []string `json:"entityTypes"`
}

// AuditStatus คือผลตรวจล่าสุด Problem ว่างเมื่อ Hash Chain ครบและตรงกับสำเนา
type AuditStatus struct {
	Entries   int64        `json:"entries"`
	CheckedAt *time.Time   `json:"checkedAt"`
	Problem   *string      `json:"problem"`
	BrokenSeq *int64       `json:"brokenSeq"`
	CopiedTo  int64        `json:"copiedTo"`
	CopiedAt  *time.Time   `json:"copiedAt"`
	Checking  bool         `json:"checking"`
	Filters   AuditFilters `json:"filters"`
}

func auditStatus(ctx context.Context, tx pgx.Tx) (AuditStatus, error) {
	var a AuditStatus
	if err := tx.QueryRow(ctx, `SELECT coalesce(max(seq), 0), EXISTS (SELECT 1 FROM core.jobs WHERE kind = $1 AND status = 'READY' AND attempts = 0) FROM core.audit_log`, JobAudit).Scan(&a.Entries, &a.Checking); err != nil {
		return a, err
	}
	err := tx.QueryRow(ctx, `SELECT checked_at, problem, broken_seq, copied_to, copied_at FROM core.audit_checks ORDER BY id DESC LIMIT 1`).
		Scan(&a.CheckedAt, &a.Problem, &a.BrokenSeq, &a.CopiedTo, &a.CopiedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, nil
	}
	return a, err
}

func (s *Service) GetAuditStatus(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var out AuditStatus
	if err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		if out, err = auditStatus(ctx, tx); err != nil {
			return err
		}
		pairs, err := db.List[struct{ Action, EntityType string }](ctx, tx, `
			SELECT DISTINCT action, upper(entity_type) FROM core.audit_log WHERE $1::text[] IS NULL OR upper(entity_type) = ANY ($1)`, visibleEntities(u))
		out.Filters = AuditFilters{Actions: []string{}, EntityTypes: []string{}}
		for _, p := range pairs {
			out.Filters.Actions, out.Filters.EntityTypes = append(out.Filters.Actions, p.Action), append(out.Filters.EntityTypes, p.EntityType)
		}
		for _, list := range []*[]string{&out.Filters.Actions, &out.Filters.EntityTypes} {
			slices.Sort(*list)
			*list = slices.Compact(*list)
		}
		return err
	}); err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// VerifyAuditLog สั่งให้ worker ตรวจทันที กดซ้ำในห้านาทีเดียวกันได้งานเดียว
func (s *Service) VerifyAuditLog(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	if err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		return jobs.Enqueue(ctx, tx, JobAudit, JobAudit+":asked:"+time.Now().UTC().Truncate(5*time.Minute).Format(time.RFC3339), nil)
	}); err != nil {
		return err
	}
	w.WriteHeader(http.StatusAccepted)
	return nil
}

// ---- กฎแบ่งแยกหน้าที่

// SoDCount นับ 90 วันล่าสุด Rule อยู่ในรูป SOD-02
type SoDCount struct {
	Rule       string     `json:"rule"`
	Denied     int        `json:"denied"`
	Exceptions int        `json:"exceptions"`
	LastAt     *time.Time `json:"lastAt"`
}

func (s *Service) SoDCounts(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var out []SoDCount
	if err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[SoDCount](ctx, tx, `
			SELECT rule, sum(denied)::int, sum(excepted)::int, max(at) FROM (
			  SELECT replace(detail ->> 'code', '_', '-') AS rule, 1 AS denied, 0 AS excepted, occurred_at AS at
			  FROM core.audit_log WHERE action = 'DENIED' AND occurred_at > now() - interval '90 days' AND detail ->> 'code' LIKE 'SOD\_%'
			  UNION ALL SELECT 'SOD-02', 0, 1, raised_at FROM core.control_exceptions WHERE exception_type = 'SUBSTITUTE_RECEIVER' AND raised_at > now() - interval '90 days') x
			GROUP BY rule ORDER BY rule`)
		return err
	}); err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}
