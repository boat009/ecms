package oversight

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/platform/blob"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/notify"
)

const (
	// JobAudit ตรวจ Hash Chain เทียบกับสำเนา WORM แล้วส่งรายการใหม่ไปเก็บ
	JobAudit = "audit.verify"
	// AuditKeepYears คือระยะเก็บ Audit Log (NFR-3.1)
	AuditKeepYears = 10

	archivePrefix = "audit-log/"
	archiveChunk  = 20_000
)

// ปัญหาที่ตรวจพบ เรียงจากร้ายแรงที่สุด
const (
	chainBroken  = "CHAIN_BROKEN"
	copyMismatch = "COPY_MISMATCH"
	copyFailed   = "COPY_FAILED"
)

// archivedEntry คือหนึ่งบรรทัดในสำเนา hash = sha256(prevHash + payload) จึงตรวจซ้ำได้โดยไม่ต้องใช้ฐานข้อมูล
type archivedEntry struct {
	Seq      int64  `json:"seq"`
	Payload  string `json:"payload"`
	PrevHash string `json:"prevHash"`
	Hash     string `json:"hash"`
}

// archivedFile อ่านช่วงรายการและ hash สุดท้ายได้จากชื่อไฟล์ การตรวจประจำวันจึงไม่ต้องเปิดไฟล์
type archivedFile struct {
	key      string
	from, to int64
	hash     string
}

func (f archivedFile) name() string {
	return fmt.Sprintf("%s%012d-%012d-%s.ndjson.gz", archivePrefix, f.from, f.to, f.hash)
}

func parseArchived(key string) (archivedFile, bool) {
	f := archivedFile{key: key}
	name, ok := strings.CutSuffix(strings.TrimPrefix(key, archivePrefix), ".ndjson.gz")
	if !ok {
		return f, false
	}
	if n, err := fmt.Sscanf(name, "%d-%d-%s", &f.from, &f.to, &f.hash); n != 3 || err != nil {
		return f, false
	}
	return f, f.name() == key
}

// CheckAudit ตรวจ Audit Log และส่งสำเนา แจ้งเตือนครั้งเดียวต่อปัญหา คืน error เมื่อที่เก็บสำเนาใช้ไม่ได้ เพื่อให้คิวลองใหม่
//
// Hash Chain จับการแก้ทีละแถวได้ แต่ผู้ที่คุมฐานข้อมูลคำนวณ chain ใหม่ทั้งเส้นหรือตัดท้ายทิ้งได้ จึงต้องเทียบกับสำเนาที่แก้ไม่ได้ด้วย
func (s *Service) CheckAudit(ctx context.Context, store blob.Archive) error {
	var copyErr error
	err := s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('audit.archive'))`); err != nil {
			return err
		}
		var broken *int64
		var entries int64
		if err := tx.QueryRow(ctx, `SELECT core.verify_audit_chain(), coalesce(max(seq), 0) FROM core.audit_log`).Scan(&broken, &entries); err != nil {
			return err
		}
		problem := ""
		if broken != nil {
			problem = chainBroken
		}
		var different *int64
		var copied int64
		// savepoint ทำให้บันทึกผลตรวจได้แม้การส่งสำเนาล้มเหลว
		copyErr = pgx.BeginFunc(ctx, tx, func(tx pgx.Tx) (err error) {
			different, copied, err = archive(ctx, tx, store)
			return err
		})
		if different != nil && problem == "" {
			problem, broken = copyMismatch, different
		}
		if copyErr != nil && problem == "" {
			problem = copyFailed
		}
		return recordCheck(ctx, tx, problem, broken, entries, copied, copyErr)
	})
	return errors.Join(err, copyErr)
}

func recordCheck(ctx context.Context, tx pgx.Tx, problem string, broken *int64, entries, copied int64, copyErr error) error {
	var lastProblem *string
	var lastSeq *int64
	if err := tx.QueryRow(ctx, `SELECT problem, broken_seq FROM core.audit_checks ORDER BY id DESC LIMIT 1`).Scan(&lastProblem, &lastSeq); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	detail := ""
	if copyErr != nil {
		detail = copyErr.Error()
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO core.audit_checks (entries, problem, broken_seq, detail, copied_to, copied_at)
		SELECT $1, nullif($2, ''), $3, nullif($4, ''), greatest($5, CASE WHEN $6 THEN l.copied_to END), CASE WHEN $6 THEN l.copied_at ELSE now() END
		FROM (SELECT 1) one LEFT JOIN (SELECT copied_to, copied_at FROM core.audit_checks ORDER BY id DESC LIMIT 1) l ON true`,
		entries, problem, broken, detail, copied, copyErr != nil); err != nil {
		return err
	}
	if problem == "" {
		return nil
	}
	seq := int64(0)
	if broken != nil {
		seq = *broken
	}
	slog.Error("audit log check found a problem", "problem", problem, "seq", seq, "error", copyErr)
	if lastProblem != nil && *lastProblem == problem && (lastSeq == nil) == (broken == nil) && (broken == nil || *lastSeq == *broken) {
		return nil
	}
	title := map[string]string{
		chainBroken:  fmt.Sprintf("Audit Log ถูกแก้ไขหรือหาย พบครั้งแรกที่รายการ %d", seq),
		copyMismatch: fmt.Sprintf("Audit Log ไม่ตรงกับสำเนาที่แก้ไม่ได้ พบครั้งแรกที่รายการ %d", seq),
		copyFailed:   "ส่งสำเนา Audit Log ไม่สำเร็จ ระบบจะลองใหม่เอง",
	}[problem]
	receivers := []string{"INTERNAL_AUDIT", "MD", "SYSTEM_ADMIN"}
	if problem == copyFailed {
		receivers = []string{"SYSTEM_ADMIN", "INTERNAL_AUDIT"}
	}
	for _, role := range receivers {
		if err := notify.Role(ctx, tx, role, "AUDIT_LOG", title, "/audit-log"); err != nil {
			return err
		}
	}
	return nil
}

// archive เทียบสำเนาทุกไฟล์กับฐานข้อมูล แล้วส่งรายการที่ยังไม่มีสำเนา คืนรายการแรกที่ต่างจากสำเนาและรายการล่าสุดที่มีสำเนาตรงกัน
// ถ้าฐานข้อมูลถูกแก้ สำเนาเดิมยังอยู่ครบ และข้อมูลปัจจุบันถูกเก็บเพิ่มเป็นอีกชุดหนึ่ง
func archive(ctx context.Context, tx pgx.Tx, store blob.Archive) (different *int64, copied int64, err error) {
	keys, err := store.List(ctx, archivePrefix)
	if err != nil {
		return nil, 0, fmt.Errorf("list audit copies: %w", err)
	}
	var files []archivedFile
	var ends []int64
	for _, key := range keys {
		if f, ok := parseArchived(key); ok {
			files, ends = append(files, f), append(ends, f.to)
		}
	}
	slices.SortFunc(files, func(a, b archivedFile) int { return int(a.from - b.from) })
	current, err := hashes(ctx, tx, `seq = ANY ($1)`, ends)
	if err != nil {
		return nil, 0, err
	}
	for _, f := range files {
		if current[f.to] != f.hash {
			seq, err := firstDifference(ctx, tx, store, f)
			if err != nil {
				return different, copied, err
			}
			if different == nil || seq < *different {
				different = &seq
			}
		} else if f.from <= copied+1 {
			copied = max(copied, f.to)
		}
	}
	for {
		var last archivedFile
		data, err := chunk(ctx, tx, copied, &last)
		if err != nil || last.to == 0 {
			return different, copied, err
		}
		if err := store.Put(ctx, last.name(), data); err != nil {
			return different, copied, fmt.Errorf("store audit copy: %w", err)
		}
		copied = last.to
	}
}

func hashes(ctx context.Context, tx pgx.Tx, where string, args ...any) (map[int64]string, error) {
	rows, err := tx.Query(ctx, `SELECT seq, encode(hash, 'hex') FROM core.audit_log WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	out := map[int64]string{}
	var seq int64
	var hash string
	_, err = pgx.ForEachRow(rows, []any{&seq, &hash}, func() error { out[seq] = hash; return nil })
	return out, err
}

func firstDifference(ctx context.Context, tx pgx.Tx, store blob.Archive, f archivedFile) (int64, error) {
	current, err := hashes(ctx, tx, `seq BETWEEN $1 AND $2`, f.from, f.to)
	if err != nil {
		return 0, err
	}
	file, err := store.Open(ctx, f.key)
	if err != nil {
		return 0, fmt.Errorf("open audit copy: %w", err)
	}
	defer file.Close()
	unzip, err := gzip.NewReader(file)
	if err != nil {
		return 0, fmt.Errorf("read audit copy %s: %w", f.key, err)
	}
	for dec := json.NewDecoder(bufio.NewReader(unzip)); dec.More(); {
		var e archivedEntry
		if err := dec.Decode(&e); err != nil {
			return 0, fmt.Errorf("read audit copy %s: %w", f.key, err)
		}
		if current[e.Seq] != e.Hash {
			return e.Seq, nil
		}
	}
	return f.to, nil
}

// chunk รวมรายการถัดจาก after เป็นไฟล์เดียว file.to เป็น 0 เมื่อไม่มีรายการใหม่
func chunk(ctx context.Context, tx pgx.Tx, after int64, file *archivedFile) ([]byte, error) {
	rows, err := tx.Query(ctx, `SELECT a.seq, core.audit_payload(a), a.prev_hash, a.hash FROM core.audit_log a WHERE a.seq > $1 ORDER BY a.seq LIMIT $2`, after, archiveChunk)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	zip := gzip.NewWriter(&out)
	enc := json.NewEncoder(zip)
	var seq int64
	var payload string
	var prev, hash []byte
	if _, err := pgx.ForEachRow(rows, []any{&seq, &payload, &prev, &hash}, func() error {
		// นับช่วงต่อจากไฟล์ก่อนหน้าเสมอ แม้มีรายการกลางถูกลบไปก่อนส่งสำเนา
		file.from, file.to, file.hash = after+1, seq, hex.EncodeToString(hash)
		return enc.Encode(archivedEntry{seq, payload, hex.EncodeToString(prev), file.hash})
	}); err != nil {
		return nil, err
	}
	err = zip.Close() // เขียนส่วนท้ายของไฟล์ก่อนอ่าน out
	return out.Bytes(), err
}
