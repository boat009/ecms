// Package attach รับรูปถ่ายหน้างานตาม SRS 7.1 เก็บไฟล์ใน blob และเก็บหลักฐานเวลา พิกัด และ hash ใน core.attachments
// ผู้เรียกต้องตรวจสิทธิ์และขอบเขตโครงการของเอกสารเจ้าของก่อนเสมอ
package attach

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/platform/blob"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/valid"
)

const (
	maxPhoto     = 5 << 20 // แอปบีบอัดเหลือราว 500 KB (NFR-4.1)
	delayedAfter = 24 * time.Hour
	clockSlack   = 5 * time.Minute
)

var extensions = map[string]string{"image/jpeg": ".jpg", "image/png": ".png"}

// Capture คือเวลาจากเครื่องที่ส่งคู่กับเวลาเซิร์ฟเวอร์ (NFR-1.2)
type Capture struct {
	DeviceCapturedAt     *time.Time `json:"deviceCapturedAt"`
	MonotonicElapsedMS   *int64     `json:"monotonicElapsedMs"`
	LastServerOffsetMS   *int64     `json:"lastServerOffsetMs"`
	LastServerSyncAt     *time.Time `json:"lastServerSyncAt"`
	DelayedSync, Suspect bool       `json:"-"`
}

// Check บังคับให้ส่งครบทุกค่า แล้วติดป้าย sync ช้าและนาฬิกาผิดปกติ โดยไม่ปฏิเสธ เพื่อไม่ให้ข้อมูลหน้างานหาย
func (c *Capture) Check(f valid.Fields, now time.Time) {
	f.Check(c.DeviceCapturedAt != nil, "deviceCapturedAt", "ต้องส่งเวลาที่บันทึกบนเครื่อง")
	f.Check(c.MonotonicElapsedMS != nil && *c.MonotonicElapsedMS >= 0, "monotonicElapsedMs", "ต้องส่งเวลาที่ผ่านไปนับจากการ sync ล่าสุด")
	f.Check(c.LastServerOffsetMS != nil, "lastServerOffsetMs", "ต้องส่งส่วนต่างเวลาจากเซิร์ฟเวอร์")
	f.Check(c.LastServerSyncAt != nil, "lastServerSyncAt", "ต้องส่งเวลาเซิร์ฟเวอร์ตอน sync ล่าสุด")
	if c.DeviceCapturedAt == nil || c.MonotonicElapsedMS == nil || c.LastServerOffsetMS == nil || c.LastServerSyncAt == nil {
		return
	}
	captured := c.DeviceCapturedAt.Add(time.Duration(*c.LastServerOffsetMS) * time.Millisecond)
	c.DelayedSync = now.Sub(captured) > delayedAfter
	// ผู้ใช้ปรับนาฬิกาเครื่องได้ แต่ปรับ monotonic clock ไม่ได้ สองค่านี้จึงต้องตรงกัน
	elapsed := c.LastServerSyncAt.Add(time.Duration(*c.MonotonicElapsedMS) * time.Millisecond)
	c.Suspect = captured.Sub(now) > clockSlack || captured.Sub(elapsed).Abs() > clockSlack
}

// Photo คือรูปที่ผ่านการตรวจแล้ว
type Photo struct {
	Meta
	Data        []byte
	ContentType string
	hash        [32]byte
}

type Meta struct {
	Capture
	TaskID       *uuid.UUID `json:"taskId"`
	Source       string     `json:"source"`
	MockLocation *bool      `json:"mockLocation"`
	Latitude     *float64   `json:"latitude"`
	Longitude    *float64   `json:"longitude"`
}

var (
	errMultipart = httpx.NewError(http.StatusBadRequest, "BAD_MULTIPART", "ต้องส่ง multipart/form-data ที่มีส่วน meta และ file")
	errTooBig    = httpx.NewError(http.StatusRequestEntityTooLarge, "PHOTO_TOO_LARGE", "รูปใหญ่เกิน 5 MB")
	errMock      = httpx.NewError(http.StatusUnprocessableEntity, "MOCK_LOCATION", "ตรวจพบการจำลองตำแหน่ง (Mock Location) โปรดปิดแล้วถ่ายรูปใหม่")
	errSource    = httpx.NewError(http.StatusUnprocessableEntity, "CAMERA_ONLY", "รูปหน้างานต้องถ่ายจากกล้องในแอป")
	errType      = httpx.NewError(http.StatusUnprocessableEntity, "PHOTO_TYPE", "รองรับเฉพาะรูป JPEG หรือ PNG")
	errDifferent = httpx.NewError(http.StatusConflict, "PHOTO_EXISTS", "id นี้ใช้กับรูปอื่นไปแล้ว")
)

// ReadPhoto อ่านและตรวจรูปจากกล้องในแอป (NFR-1.3)
func ReadPhoto(w http.ResponseWriter, r *http.Request) (*Photo, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxPhoto+64<<10)
	parts, err := r.MultipartReader()
	if err != nil {
		return nil, errMultipart
	}
	p := &Photo{}
	seen := map[string]bool{}
	for {
		part, err := parts.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err == nil {
			err = p.readPart(part)
		}
		if tooBig := new(http.MaxBytesError); errors.As(err, &tooBig) {
			return nil, errTooBig
		}
		if err != nil {
			return nil, errMultipart
		}
		seen[part.FormName()] = true
	}
	if !seen["meta"] || !seen["file"] {
		return nil, errMultipart
	}
	if len(p.Data) > maxPhoto {
		return nil, errTooBig
	}
	f := valid.Fields{}
	p.Check(f, time.Now())
	f.Check(p.MockLocation != nil, "mockLocation", "ต้องส่งผลตรวจ Mock Location")
	f.Check((p.Latitude == nil) == (p.Longitude == nil), "latitude", "ต้องส่งละติจูดและลองจิจูดคู่กัน")
	if p.Latitude != nil && p.Longitude != nil {
		f.Check(*p.Latitude >= -90 && *p.Latitude <= 90 && *p.Longitude >= -180 && *p.Longitude <= 180, "latitude", "พิกัดไม่ถูกต้อง")
	}
	if err := f.Err(); err != nil {
		return nil, err
	}
	if p.Source != "IN_APP_CAMERA" {
		return nil, errSource
	}
	if *p.MockLocation {
		return nil, errMock
	}
	p.ContentType = http.DetectContentType(p.Data) // ดูจากเนื้อไฟล์ ไม่เชื่อชนิดที่เครื่องส่งมา
	if extensions[p.ContentType] == "" {
		return nil, errType
	}
	p.hash = sha256.Sum256(p.Data)
	return p, nil
}

func (p *Photo) readPart(part *multipart.Part) (err error) {
	switch part.FormName() {
	case "meta":
		dec := json.NewDecoder(part)
		dec.DisallowUnknownFields()
		return dec.Decode(&p.Meta)
	case "file":
		p.Data, err = io.ReadAll(part)
		return err
	}
	return errMultipart
}

// Owner คือเอกสารที่รูปแนบอยู่
type Owner struct {
	Type      string
	ID        uuid.UUID
	ProjectID *uuid.UUID // nil คือคลัง HQ
	Financial bool       // หลักฐานการเงินและการตรวจรับเก็บ 10 ปี รูปความคืบหน้าเก็บ 5 ปีหลังจบโครงการ (NFR-2.3)
}

// Save เก็บรูปตาม id ที่แอปสร้าง คืน false เมื่อเป็นการส่งรูปเดิมซ้ำ
// เขียนไฟล์ก่อน commit ถ้า transaction ล้มเหลว การส่งซ้ำจะเขียนทับ key เดิม
func Save(ctx context.Context, tx pgx.Tx, store blob.Store, id uuid.UUID, o Owner, p *Photo, user uuid.UUID) (bool, error) {
	folder := "hq"
	if o.ProjectID != nil {
		folder = "projects/" + o.ProjectID.String()
	}
	key := folder + "/" + o.ID.String() + "/" + id.String() + extensions[p.ContentType]
	tag, err := tx.Exec(ctx, `
		INSERT INTO core.attachments (id, entity_type, entity_id, project_id, object_key, file_name, content_type, size_bytes, sha256, source, latitude, longitude,
		  device_captured_at, monotonic_elapsed_ms, last_server_offset_ms, delayed_sync, clock_suspect, is_financial_evidence, uploaded_by, last_server_sync_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20) ON CONFLICT (id) DO NOTHING`,
		id, o.Type, o.ID, o.ProjectID, key, id.String()+extensions[p.ContentType], p.ContentType, len(p.Data), p.hash[:], p.Source, p.Latitude, p.Longitude,
		p.DeviceCapturedAt, p.MonotonicElapsedMS, p.LastServerOffsetMS, p.DelayedSync, p.Suspect, o.Financial, user, p.LastServerSyncAt)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		var same bool
		if err := tx.QueryRow(ctx, `SELECT entity_type = $2 AND entity_id = $3 AND sha256 = $4 FROM core.attachments WHERE id = $1`, id, o.Type, o.ID, p.hash[:]).Scan(&same); err != nil {
			return false, err
		}
		if !same {
			return false, errDifferent
		}
		return false, nil
	}
	return true, store.Put(ctx, key, p.ContentType, p.Data)
}

// Serve ส่งไฟล์ของเอกสารเจ้าของที่ผู้เรียกตรวจสิทธิ์แล้ว
func Serve(ctx context.Context, w http.ResponseWriter, tx pgx.Tx, store blob.Store, id uuid.UUID, ownerType string, ownerID uuid.UUID) error {
	var key, contentType string
	var size int64
	err := tx.QueryRow(ctx, `SELECT object_key, content_type, size_bytes FROM core.attachments WHERE id = $1 AND entity_type = $2 AND entity_id = $3`, id, ownerType, ownerID).
		Scan(&key, &contentType, &size)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.ErrNotFound
	}
	if err != nil {
		return err
	}
	file, err := store.Open(ctx, key)
	if err != nil {
		return err
	}
	defer file.Close()
	var data bytes.Buffer // อ่านให้ครบก่อนส่ง header เพื่อให้ตอบ error ได้ถ้าไฟล์อ่านไม่ได้
	if _, err := data.ReadFrom(file); err != nil {
		return err
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.Header().Set("Content-Disposition", "inline")
	_, _ = data.WriteTo(w) // ส่ง header ไปแล้ว ถ้าผู้ใช้ปิดหน้าก่อนก็ตอบ error ไม่ได้
	return nil
}

// ReadUpload อ่านรูปที่เลือกจากไฟล์ในเว็บ เช่นรูปใบเสร็จ รูปแบบนี้ไม่มีเวลาและพิกัดจากกล้อง จึงใช้กับหลักฐานหน้างานไม่ได้
func ReadUpload(w http.ResponseWriter, r *http.Request) (*Photo, error) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPhoto))
	if tooBig := new(http.MaxBytesError); errors.As(err, &tooBig) {
		return nil, errTooBig
	}
	if err != nil {
		return nil, err
	}
	p := &Photo{Meta: Meta{Source: "ATTACHED_FROM_FILE"}, Data: data, ContentType: http.DetectContentType(data), hash: sha256.Sum256(data)}
	if extensions[p.ContentType] == "" {
		return nil, errType
	}
	return p, nil
}
