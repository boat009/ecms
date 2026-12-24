// Package auth ยืนยันตัวตน เก็บ session และตรวจสิทธิ์ตาม RBAC Matrix
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
)

const (
	webIdle         = 15 * time.Minute // NFR-2.2
	mobileIdle      = 30 * time.Minute // NFR-2.2
	sessionLifetime = 12 * time.Hour
)

type Role struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// User คือผู้ใช้ที่ล็อกอินอยู่ อ่านใหม่จากฐานข้อมูลทุก request การระงับสิทธิ์จึงมีผลทันที
type User struct {
	ID          uuid.UUID           `json:"id"`
	Name        string              `json:"name"`
	Roles       []Role              `json:"roles"`
	Permissions map[string][]string `json:"permissions"`
	HidesCost   bool                `json:"hidesCost"`
	MFA         bool                `json:"mfa"`
	Scope       db.Scope            `json:"-"`
}

func (u *User) Can(resource, action string) bool {
	return slices.Contains(u.Permissions[resource], action)
}

// HasRole ใช้กับกฎที่ SRS ระบุเป็นชื่อบทบาท เช่น ผู้รับของแทนใน SOD-02 กฎทั่วไปให้ใช้ Can
func (u *User) HasRole(codes ...string) bool {
	return slices.ContainsFunc(u.Roles, func(r Role) bool { return slices.Contains(codes, r.Code) })
}

type userKey struct{}

func Current(ctx context.Context) *User {
	return ctx.Value(userKey{}).(*User)
}

type Service struct {
	db           *db.DB
	secureCookie bool
}

func NewService(d *db.DB, secureCookie bool) *Service {
	return &Service{db: d, secureCookie: secureCookie}
}

func (s *Service) cookieName() string {
	if s.secureCookie {
		return "__Host-ecms_session"
	}
	return "ecms_session"
}

// Require ครอบ handler ที่ต้องล็อกอินก่อน
func (s *Service) Require(h httpx.HandlerFunc) http.Handler {
	return httpx.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		token, client := s.credential(r)
		u, err := s.authenticate(r.Context(), token, client)
		if err != nil {
			return err
		}
		err = h(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u)))
		s.logDenied(r, u, err)
		return err
	})
}

// EntityRequest คือชนิดของ audit entry ที่บันทึกคำขอซึ่งระบบไม่ยอมให้ทำ
const EntityRequest = "REQUEST"

// logDenied บันทึกความพยายามทำรายการที่ผิดสิทธิ์หรือผิดกฎ SoD ไม่รวมการเปิดดู เพราะหน้าเว็บอาจขอข้อมูลที่ผู้ใช้ไม่มีสิทธิ์เห็นเอง
func (s *Service) logDenied(r *http.Request, u *User, err error) {
	var e *httpx.Error
	if r.Method == http.MethodGet || r.Method == http.MethodHead || !errors.As(err, &e) || e.Status != http.StatusForbidden && !strings.HasPrefix(e.Code, "SOD_") {
		return
	}
	// ผู้ใช้อาจปิดหน้าไปแล้ว บันทึกนี้ต้องเขียนให้ได้อยู่ดี
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	if err := s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) error {
		return audit.Write(ctx, tx, u.ID, "DENIED", EntityRequest, r.URL.Path, map[string]any{"method": r.Method, "code": e.Code, "message": e.Message})
	}); err != nil {
		slog.ErrorContext(ctx, "record denied request", "path", r.URL.Path, "error", err)
	}
}

func bearer(r *http.Request) string {
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return token
}

// credential อ่าน token ของคำขอ เว็บใช้ cookie เท่านั้นและแอปมือถือใช้ header เท่านั้น จึงสลับช่องทางกันไม่ได้
func (s *Service) credential(r *http.Request) (token, client string) {
	if token = bearer(r); token != "" {
		return token, "MOBILE"
	}
	if c, err := r.Cookie(s.cookieName()); err == nil {
		return c.Value, "WEB"
	}
	return "", "WEB"
}

// RequirePermission ตรวจสิทธิ์ตาม RBAC เพิ่มจากการล็อกอิน
func (s *Service) RequirePermission(resource, action string, h httpx.HandlerFunc) http.Handler {
	return s.Require(func(w http.ResponseWriter, r *http.Request) error {
		if !Current(r.Context()).Can(resource, action) {
			return httpx.ErrForbidden
		}
		return h(w, r)
	})
}

var errUnauthenticated = httpx.NewError(http.StatusUnauthorized, "UNAUTHENTICATED", "โปรดเข้าสู่ระบบ")

func hashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

func newToken() string {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw) // crypto/rand.Read ไม่คืน error ตั้งแต่ Go 1.24
	return base64.RawURLEncoding.EncodeToString(raw)
}

func (s *Service) authenticate(ctx context.Context, token, client string) (*User, error) {
	u := &User{Permissions: map[string][]string{}}
	err := s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			UPDATE iam.sessions s SET last_seen_at = now()
			FROM iam.users u
			WHERE s.token_hash = $1 AND s.client = $4 AND u.id = s.user_id AND u.status = 'ACTIVE' AND s.revoked_at IS NULL AND s.expires_at > now()
			  AND s.last_seen_at > now() - CASE s.client WHEN 'WEB' THEN $2::interval ELSE $3::interval END
			RETURNING u.id, u.display_name, s.mfa`, hashToken(token), webIdle, mobileIdle, client).Scan(&u.ID, &u.Name, &u.MFA)
		if err != nil {
			return err
		}
		return loadAccess(ctx, tx, u)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errUnauthenticated
	}
	return u, err
}

func loadAccess(ctx context.Context, tx pgx.Tx, u *User) error {
	rows, err := tx.Query(ctx, `
		SELECT r.code, r.name_th, r.all_projects, r.hides_cost
		FROM iam.user_roles ur JOIN iam.roles r ON r.code = ur.role_code WHERE ur.user_id = $1 ORDER BY r.code`, u.ID)
	if err != nil {
		return err
	}
	var role Role
	var all, hides bool
	u.HidesCost = true
	if _, err := pgx.ForEachRow(rows, []any{&role.Code, &role.Name, &all, &hides}, func() error {
		u.Roles = append(u.Roles, role)
		u.Scope.AllProjects = u.Scope.AllProjects || all
		u.HidesCost = u.HidesCost && hides
		return nil
	}); err != nil {
		return err
	}

	rows, err = tx.Query(ctx, `
		SELECT DISTINCT p.resource, p.action FROM iam.role_permissions p
		JOIN iam.user_roles ur ON ur.role_code = p.role_code WHERE ur.user_id = $1 ORDER BY 1, 2`, u.ID)
	if err != nil {
		return err
	}
	var resource, action string
	if _, err := pgx.ForEachRow(rows, []any{&resource, &action}, func() error {
		u.Permissions[resource] = append(u.Permissions[resource], action)
		return nil
	}); err != nil {
		return err
	}

	rows, err = tx.Query(ctx, `SELECT project_id FROM iam.assigned_projects($1)`, u.ID)
	if err != nil {
		return err
	}
	u.Scope.ProjectIDs, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	return err
}

// StartSession สร้าง session ของเว็บและตั้ง cookie ฐานข้อมูลเก็บเฉพาะ hash ของ token
func (s *Service) StartSession(w http.ResponseWriter, r *http.Request, userID uuid.UUID, mfa bool) error {
	token := newToken()
	err := s.db.InTx(r.Context(), db.Scope{}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `
			INSERT INTO iam.sessions (token_hash, user_id, client, mfa, expires_at) VALUES ($1, $2, 'WEB', $3, now() + $4::interval)`,
			hashToken(token), userID, mfa, sessionLifetime); err != nil {
			return err
		}
		return audit.Write(r.Context(), tx, userID, "LOGIN", "USER", userID.String(), map[string]any{"mfa": mfa})
	})
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: s.cookieName(), Value: token, Path: "/", HttpOnly: true, Secure: s.secureCookie, SameSite: http.SameSiteLaxMode})
	return nil
}

func (s *Service) Me(w http.ResponseWriter, r *http.Request) error {
	return httpx.JSON(w, http.StatusOK, Current(r.Context()))
}

func (s *Service) Logout(w http.ResponseWriter, r *http.Request) error {
	token, _ := s.credential(r)
	u := Current(r.Context())
	if err := s.db.InTx(r.Context(), db.Scope{}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `UPDATE iam.sessions SET revoked_at = now() WHERE token_hash = $1`, hashToken(token)); err != nil {
			return err
		}
		return audit.Write(r.Context(), tx, u.ID, "LOGOUT", "USER", u.ID.String(), nil)
	}); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: s.cookieName(), Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.secureCookie, SameSite: http.SameSiteLaxMode})
	w.WriteHeader(http.StatusNoContent)
	return nil
}
