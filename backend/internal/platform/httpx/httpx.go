// Package httpx รวมรูปแบบ error, JSON และ middleware ที่ทุกโมดูลใช้ร่วมกัน
package httpx

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/google/uuid"

	"ecms/backend/internal/platform/audit"
)

const maxBody = 1 << 20

// Error คือข้อผิดพลาดที่ส่งให้ผู้ใช้ได้ error ชนิดอื่นถือเป็นข้อผิดพลาดภายในและไม่ส่งรายละเอียดออกไป
type Error struct {
	Status  int               `json:"-"`
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func NewError(status int, code, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

func Invalid(fields map[string]string) *Error {
	return &Error{Status: http.StatusUnprocessableEntity, Code: "INVALID_INPUT", Message: "ข้อมูลไม่ครบหรือไม่ถูกต้อง", Fields: fields}
}

var (
	ErrNotFound  = NewError(http.StatusNotFound, "NOT_FOUND", "ไม่พบข้อมูล หรือคุณไม่มีสิทธิ์ดู")
	ErrForbidden = NewError(http.StatusForbidden, "FORBIDDEN", "คุณไม่มีสิทธิ์ทำรายการนี้")
	ErrConflict  = NewError(http.StatusConflict, "CHANGED", "เอกสารถูกแก้ไขไปแล้ว โปรดโหลดหน้าใหม่")
)

type HandlerFunc func(http.ResponseWriter, *http.Request) error

func (h HandlerFunc) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := h(w, r); err != nil {
		WriteError(w, r, err)
	}
}

func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	var e *Error
	if !errors.As(err, &e) {
		slog.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "request_id", w.Header().Get("X-Request-ID"), "error", err)
		e = NewError(http.StatusInternalServerError, "INTERNAL", "ระบบขัดข้อง โปรดลองใหม่ หากยังไม่ได้ให้แจ้งรหัส "+w.Header().Get("X-Request-ID"))
	}
	writeJSON(w, e.Status, e)
}

func JSON(w http.ResponseWriter, status int, v any) error {
	writeJSON(w, status, v)
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Warn("write response", "error", err)
	}
}

func Decode(w http.ResponseWriter, r *http.Request, v any) error {
	return DecodeUpTo(w, r, maxBody, v)
}

// DecodeUpTo ใช้กับเอกสารที่มีหลายพันบรรทัด เช่น BOQ
func DecodeUpTo(w http.ResponseWriter, r *http.Request, limit int64, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return NewError(http.StatusBadRequest, "BAD_JSON", "รูปแบบข้อมูลไม่ถูกต้อง")
	}
	return nil
}

func PathID(r *http.Request, name string) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue(name))
	if err != nil {
		return uuid.Nil, ErrNotFound
	}
	return id, nil
}

// VersionedID อ่าน id จาก path และ version จาก body ของคำสั่งที่ไม่มีข้อมูลอื่น เช่น ส่งอนุมัติ
func VersionedID(w http.ResponseWriter, r *http.Request) (uuid.UUID, int, error) {
	var in struct {
		Version int `json:"version"`
	}
	id, err := PathID(r, "id")
	if err == nil {
		err = Decode(w, r, &in)
	}
	return id, in.Version, err
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

// Middleware ใส่ request id, header ความปลอดภัย, log และกันไม่ให้ panic ทำให้ process ล้ม
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		start := time.Now()
		w := &statusWriter{ResponseWriter: rw, status: http.StatusOK}
		requestID := uuid.NewString()
		w.Header().Set("X-Request-ID", requestID)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		r = r.WithContext(audit.WithRequestID(r.Context(), requestID))

		defer func() {
			if p := recover(); p != nil {
				slog.Error("panic", "request_id", requestID, "panic", p, "stack", string(debug.Stack()))
				WriteError(w, r, errors.New("panic"))
			}
			slog.Info("request", "method", r.Method, "path", r.URL.Path, "status", w.status, "ms", time.Since(start).Milliseconds(), "request_id", requestID)
		}()
		next.ServeHTTP(w, r)
	})
}

type gzipWriter struct {
	http.ResponseWriter
	zip *gzip.Writer
}

func (w gzipWriter) Write(b []byte) (int, error) { return w.zip.Write(b) }

// Gzip บีบอัดคำตอบขนาดใหญ่ เช่น แผนงานทุกโครงการ
func Gzip(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", "Accept-Encoding")
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Encoding", "gzip")
		zip, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
		defer zip.Close()
		next.ServeHTTP(gzipWriter{w, zip}, r)
	})
}
