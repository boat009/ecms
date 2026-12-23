package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/oauth2"

	"ecms/backend/internal/platform/config"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
)

const loginTTL = 10 * time.Minute

// OIDC ทำ Authorization Code Flow + PKCE ที่ฝั่ง API token ของ IdP จึงไม่ไปถึงเบราว์เซอร์
type OIDC struct {
	sessions *Service
	oauth    oauth2.Config
	verifier *oidc.IDTokenVerifier
	homeURL  string
}

func NewOIDC(ctx context.Context, s *Service, c config.OIDC, publicURL string) (*OIDC, error) {
	provider, err := oidc.NewProvider(ctx, c.Issuer)
	if err != nil {
		return nil, err
	}
	return &OIDC{
		sessions: s,
		oauth: oauth2.Config{
			ClientID: c.ClientID, ClientSecret: c.ClientSecret, Endpoint: provider.Endpoint(),
			RedirectURL: publicURL + "/api/v1/auth/callback", Scopes: []string{oidc.ScopeOpenID, "profile", "email"},
		},
		verifier: provider.Verifier(&oidc.Config{ClientID: c.ClientID}),
		homeURL:  publicURL + "/",
	}, nil
}

func (o *OIDC) Login(w http.ResponseWriter, r *http.Request) error {
	state, nonce, pkce := oauth2.GenerateVerifier(), oauth2.GenerateVerifier(), oauth2.GenerateVerifier()
	o.setTemp(w, "ecms_state", state)
	o.setTemp(w, "ecms_nonce", nonce)
	o.setTemp(w, "ecms_pkce", pkce)
	http.Redirect(w, r, o.oauth.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(pkce)), http.StatusFound)
	return nil
}

func (o *OIDC) setTemp(w http.ResponseWriter, name, value string) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/api/v1/auth", MaxAge: int(loginTTL.Seconds()),
		HttpOnly: true, Secure: o.sessions.secureCookie, SameSite: http.SameSiteLaxMode})
}

var errLogin = httpx.NewError(http.StatusUnauthorized, "LOGIN_FAILED", "เข้าสู่ระบบไม่สำเร็จ โปรดลองใหม่")

func (o *OIDC) Callback(w http.ResponseWriter, r *http.Request) error {
	state, err1 := r.Cookie("ecms_state")
	nonce, err2 := r.Cookie("ecms_nonce")
	pkce, err3 := r.Cookie("ecms_pkce")
	if errors.Join(err1, err2, err3) != nil || !same(state.Value, r.URL.Query().Get("state")) {
		return errLogin
	}
	token, err := o.oauth.Exchange(r.Context(), r.URL.Query().Get("code"), oauth2.VerifierOption(pkce.Value))
	if err != nil {
		return errLogin
	}
	raw, ok := token.Extra("id_token").(string)
	if !ok {
		return errLogin
	}
	id, err := o.verifier.Verify(r.Context(), raw)
	if err != nil || !same(id.Nonce, nonce.Value) {
		return errLogin
	}
	var claims struct {
		AMR []string `json:"amr"`
	}
	if err := id.Claims(&claims); err != nil {
		return errLogin
	}

	var userID uuid.UUID
	err = o.sessions.db.InTx(r.Context(), db.Scope{}, func(tx pgx.Tx) error {
		return tx.QueryRow(r.Context(), `SELECT id FROM iam.users WHERE oidc_subject = $1 AND status = 'ACTIVE'`, id.Subject).Scan(&userID)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.NewError(http.StatusForbidden, "NO_ACCOUNT", "บัญชีนี้ยังไม่ได้เปิดใช้งานใน ECMS โปรดติดต่อผู้ดูแลระบบ")
	}
	if err != nil {
		return err
	}
	if err := o.sessions.StartSession(w, r, userID, slices.Contains(claims.AMR, "mfa")); err != nil {
		return err
	}
	http.Redirect(w, r, o.homeURL, http.StatusFound)
	return nil
}

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }
