package auth

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
)

const (
	mobileCodeTTL  = 2 * time.Minute
	mobileRedirect = "th.ecms.mobile:/login"
)

// MobileSession คือสิ่งที่แอปเก็บใน Keystore หรือ Keychain
// Token ใช้ได้จนกว่าจะไม่ใช้งานเกิน 30 นาที หลังจากนั้นต้องส่ง UnlockKey ซึ่งแอปอ่านเมื่อผู้ใช้ผ่าน biometric (NFR-2.2)
type MobileSession struct {
	Token     string    `json:"token"`
	UnlockKey string    `json:"unlockKey"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func startMobileSession(r *http.Request, tx pgx.Tx, userID uuid.UUID, mfa bool) (MobileSession, error) {
	m := MobileSession{Token: newToken(), UnlockKey: newToken()}
	if err := tx.QueryRow(r.Context(), `
		INSERT INTO iam.sessions (token_hash, unlock_hash, user_id, client, mfa, expires_at) VALUES ($1, $2, $3, 'MOBILE', $4, now() + $5::interval) RETURNING expires_at`,
		hashToken(m.Token), hashToken(m.UnlockKey), userID, mfa, sessionLifetime).Scan(&m.ExpiresAt); err != nil {
		return m, err
	}
	return m, audit.Write(r.Context(), tx, userID, "LOGIN", "USER", userID.String(), map[string]any{"mfa": mfa, "client": "MOBILE"})
}

// issueMobileCode ออกรหัสใช้ครั้งเดียวให้เบราว์เซอร์พากลับไปที่แอป token จริงจึงไม่ผ่าน URL
func (s *Service) issueMobileCode(r *http.Request, userID uuid.UUID, mfa bool, challenge string) (string, error) {
	code := newToken()
	return code, s.db.InTx(r.Context(), db.Scope{}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `DELETE FROM iam.mobile_login_codes WHERE expires_at < now()`); err != nil {
			return err
		}
		_, err := tx.Exec(r.Context(), `INSERT INTO iam.mobile_login_codes (code_hash, challenge, user_id, mfa, expires_at) VALUES ($1, $2, $3, $4, now() + $5::interval)`,
			hashToken(code), challenge, userID, mfa, mobileCodeTTL)
		return err
	})
}

// MobileToken แลกรหัสเป็น session รหัสถูกลบทันทีที่ใช้ แม้ verifier ไม่ตรง
func (s *Service) MobileToken(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Code     string `json:"code"`
		Verifier string `json:"verifier"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(in.Verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	var m MobileSession
	valid := false
	err := s.db.InTx(r.Context(), db.Scope{}, func(tx pgx.Tx) error {
		var want string
		var userID uuid.UUID
		var mfa bool
		err := tx.QueryRow(r.Context(), `DELETE FROM iam.mobile_login_codes WHERE code_hash = $1 AND expires_at > now() RETURNING challenge, user_id, mfa`, hashToken(in.Code)).
			Scan(&want, &userID, &mfa)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if valid = same(want, challenge); !valid {
			return nil
		}
		m, err = startMobileSession(r, tx, userID, mfa)
		return err
	})
	if err != nil {
		return err
	}
	if !valid {
		return errLogin
	}
	return httpx.JSON(w, http.StatusOK, m)
}

// MobileUnlock ปลุก session ที่ไม่ใช้งานเกินกำหนด เรียกซ้ำได้ แต่ไม่ต่ออายุรวมของ session
func (s *Service) MobileUnlock(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		UnlockKey string `json:"unlockKey"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	return s.db.InTx(r.Context(), db.Scope{}, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `
			UPDATE iam.sessions s SET last_seen_at = now() FROM iam.users u
			WHERE s.token_hash = $1 AND s.unlock_hash = $2 AND u.id = s.user_id AND u.status = 'ACTIVE' AND s.revoked_at IS NULL AND s.expires_at > now()`,
			hashToken(bearer(r)), hashToken(in.UnlockKey))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errUnauthenticated
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	})
}
