package app

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"ecms/backend/internal/platform/blob"
	"ecms/backend/internal/platform/config"
)

// fakeIdP จำลอง OIDC provider พอให้ทดสอบ Authorization Code Flow + PKCE ได้ครบเส้นทาง
type fakeIdP struct {
	*httptest.Server
	key       *rsa.PrivateKey
	challenge string
	nonce     string
	amr       []string
	badNonce  bool
}

func newFakeIdP(t *testing.T) *fakeIdP {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	must(t, err)
	p := &fakeIdP{key: key}
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{"issuer": p.URL, "authorization_endpoint": p.URL + "/authorize", "token_endpoint": p.URL + "/token",
			"jwks_uri": p.URL + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: key.Public(), KeyID: "k", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		p.challenge, p.nonce = q.Get("code_challenge"), q.Get("nonce")
		http.Redirect(w, r, q.Get("redirect_uri")+"?code=c&state="+url.QueryEscape(q.Get("state")), http.StatusFound)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		if base64.RawURLEncoding.EncodeToString(sum[:]) != p.challenge {
			http.Error(w, "bad verifier", http.StatusBadRequest)
			return
		}
		nonce := p.nonce
		if p.badNonce {
			nonce = "other"
		}
		signer, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: key, KeyID: "k"}}, nil)
		token, _ := jwt.Signed(signer).Claims(map[string]any{"iss": p.URL, "aud": "ecms", "sub": "sub-1", "nonce": nonce,
			"exp": time.Now().Add(time.Minute).Unix(), "iat": time.Now().Unix(), "amr": p.amr}).Serialize()
		reply(w, map[string]any{"access_token": "a", "token_type": "Bearer", "id_token": token})
	})
	p.Server = httptest.NewServer(mux)
	t.Cleanup(p.Close)
	return p
}

func TestOIDCLogin(t *testing.T) {
	e := setup(t)
	idp := newFakeIdP(t)

	var handler http.Handler
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handler.ServeHTTP(w, r) }))
	t.Cleanup(srv.Close)
	h, err := New(context.Background(), config.Config{Env: config.Development, Storage: blob.Config{Dir: t.TempDir()}, PublicURL: srv.URL,
		OIDC: config.OIDC{Issuer: idp.URL, ClientID: "ecms", ClientSecret: "s"}}, e.db)
	must(t, err)
	handler = h

	login := func() *client {
		jar, _ := cookiejar.New(nil)
		c := &client{env: &env{t: t, url: srv.URL}, http: &http.Client{Jar: jar}}
		res, err := c.http.Get(srv.URL + "/api/v1/auth/login")
		must(t, err)
		res.Body.Close()
		return c
	}

	login().fails("GET", "/api/v1/me", nil, 401, "UNAUTHENTICATED") // มีบัญชี IdP แต่ยังไม่ผูกกับผู้ใช้ ECMS
	exec(t, e, `UPDATE iam.users SET oidc_subject = 'sub-1' WHERE id = $1`, seniorPM)

	var me struct {
		ID  string
		MFA bool
	}
	login().do("GET", "/api/v1/me", nil, 200, &me)
	if me.ID != seniorPM || me.MFA {
		t.Errorf("me = %+v, want Senior PM without MFA", me)
	}
	idp.amr = []string{"pwd", "mfa"}
	login().do("GET", "/api/v1/me", nil, 200, &me)
	if !me.MFA {
		t.Error("amr=mfa must mark the session as MFA")
	}
	idp.badNonce = true
	login().fails("GET", "/api/v1/me", nil, 401, "UNAUTHENTICATED")

	c := login()
	c.fails("GET", "/api/v1/auth/callback?code=c&state=forged", nil, 401, "LOGIN_FAILED")
	c.do("GET", "/api/v1/auth/dev-users", nil, 404, nil)
}
