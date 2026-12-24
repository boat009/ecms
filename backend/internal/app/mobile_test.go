package app

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"ecms/backend/internal/platform/blob"
	"ecms/backend/internal/platform/config"
)

type mobileSession struct{ Token, UnlockKey string }

func (s mobileSession) header() http.Header {
	return http.Header{"Authorization": {"Bearer " + s.Token}, "Idempotency-Key": {"k"}}
}

func (c *client) expect(method, path string, body any, h http.Header, want int) []byte {
	c.env.t.Helper()
	status, raw := c.send(method, path, body, h)
	if status != want {
		c.env.t.Fatalf("%s %s = %d %s, want %d", method, path, status, raw, want)
	}
	return raw
}

func (e *env) mobileLogin(userID string) mobileSession {
	e.t.Helper()
	var s mobileSession
	raw := (&client{env: e, http: &http.Client{}}).expect("POST", "/api/v1/auth/dev-login", m{"userId": userID, "mfa": false, "client": "MOBILE"}, nil, 200)
	must(e.t, json.Unmarshal(raw, &s))
	return s
}

func TestMobileSessionSleepsAndUnlocks(t *testing.T) {
	e := setup(t)
	c := &client{env: e, http: &http.Client{}}
	s := e.mobileLogin(siteEng)
	const me, unlock = "/api/v1/me", "/api/v1/auth/mobile/unlock"
	idle := func(minutes string) {
		exec(t, e, `UPDATE iam.sessions SET last_seen_at = now() - $2::interval WHERE user_id = $1`, siteEng, minutes+" minutes")
	}
	idle("29")
	c.expect("GET", me, nil, s.header(), 200)
	idle("31")
	c.expect("GET", me, nil, s.header(), 401)
	c.expect("POST", unlock, m{"unlockKey": s.Token}, s.header(), 401)
	c.expect("POST", unlock, m{"unlockKey": s.UnlockKey}, nil, 401) // กุญแจอย่างเดียวใช้ไม่ได้
	c.expect("GET", me, nil, s.header(), 401)
	c.expect("POST", unlock, m{"unlockKey": s.UnlockKey}, s.header(), 204)
	c.expect("GET", me, nil, s.header(), 200)

	c.expect("GET", me, nil, http.Header{"Cookie": {"ecms_session=" + s.Token}}, 401) // token มือถือใช้แทน cookie เว็บไม่ได้

	exec(t, e, `UPDATE iam.sessions SET expires_at = now() WHERE user_id = $1`, siteEng)
	c.expect("POST", unlock, m{"unlockKey": s.UnlockKey}, s.header(), 401)

	s = e.mobileLogin(siteEng)
	c.expect("POST", "/api/v1/auth/logout", nil, s.header(), 204)
	c.expect("POST", unlock, m{"unlockKey": s.UnlockKey}, s.header(), 401)

	s = e.mobileLogin(siteEng)
	exec(t, e, `UPDATE iam.users SET status = 'TERMINATED' WHERE id = $1`, siteEng)
	c.expect("POST", unlock, m{"unlockKey": s.UnlockKey}, s.header(), 401)
}

func TestMobileSSO(t *testing.T) {
	e := setup(t)
	idp := newFakeIdP(t)
	var handler http.Handler
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handler.ServeHTTP(w, r) }))
	t.Cleanup(srv.Close)
	h, err := New(context.Background(), config.Config{Env: config.Development, Storage: blob.Config{Dir: t.TempDir()}, PublicURL: srv.URL,
		OIDC: config.OIDC{Issuer: idp.URL, ClientID: "ecms", ClientSecret: "s"}}, e.db)
	must(t, err)
	handler = h
	c := &client{env: &env{t: t, url: srv.URL}, http: &http.Client{}}

	const verifier = "a-verifier-made-by-the-app-0123456789-0123456789"
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	// login คืน query ที่เบราว์เซอร์พากลับไปที่แอป
	login := func() url.Values {
		t.Helper()
		var back *url.URL
		jar, _ := cookiejar.New(nil)
		browser := &http.Client{Jar: jar, CheckRedirect: func(r *http.Request, _ []*http.Request) error {
			if r.URL.Scheme == "th.ecms.mobile" {
				back = r.URL
				return http.ErrUseLastResponse
			}
			if r.URL.Path == "/authorize" && r.URL.Query().Get("prompt") != "login" {
				t.Error("mobile login must ask the user to sign in again")
			}
			return nil
		}}
		res, err := browser.Get(srv.URL + "/api/v1/auth/login?client=mobile&challenge=" + challenge)
		must(t, err)
		res.Body.Close()
		if back == nil {
			t.Fatalf("no redirect to the app, status %d", res.StatusCode)
		}
		if len(res.Header.Values("Set-Cookie")) > 0 {
			t.Error("mobile login must not create a web session")
		}
		return back.Query()
	}
	exchange := func(code, verifier string, want int) (s mobileSession) {
		t.Helper()
		raw := c.expect("POST", "/api/v1/auth/mobile/token", m{"code": code, "verifier": verifier}, nil, want)
		must(t, json.Unmarshal(raw, &s))
		return s
	}

	if q := login(); q.Get("error") != "NO_ACCOUNT" || q.Has("code") {
		t.Errorf("unknown user = %v", q)
	}
	exec(t, e, `UPDATE iam.users SET oidc_subject = 'sub-1' WHERE id = $1`, seniorPM)
	idp.amr = []string{"mfa"}
	code := login().Get("code")
	s := exchange(code, verifier, 200)
	var me struct {
		ID  string
		MFA bool
	}
	must(t, json.Unmarshal(c.expect("GET", "/api/v1/me", nil, s.header(), 200), &me))
	if me.ID != seniorPM || !me.MFA {
		t.Errorf("me = %+v", me)
	}
	exchange(code, verifier, 401) // ใช้ได้ครั้งเดียว

	code = login().Get("code")
	exchange(code, "another-app-that-caught-the-redirect", 401)
	exchange(code, verifier, 401) // เดา verifier ผิดแล้วรหัสใช้ไม่ได้อีก

	code = login().Get("code")
	exec(t, e, `UPDATE iam.mobile_login_codes SET expires_at = now()`)
	exchange(code, verifier, 401)
	c.expect("GET", "/api/v1/auth/login?client=mobile&challenge=short", nil, nil, 400)
}

// TC-MOB-031: เลื่อนนาฬิกาเครื่องย้อนหลังขณะออฟไลน์ต้องถูกจับได้จาก monotonic clock
func TestOfflineClockChangeIsFlagged(t *testing.T) {
	e := setup(t)
	site := e.login(siteEng, false)
	now := time.Now()
	send := func(captured time.Time, elapsed time.Duration) (r report) {
		t.Helper()
		site.do("POST", reports, with(reportBody("2026-12-01"), m{"deviceCapturedAt": captured.Format(time.RFC3339), "lastServerOffsetMs": 0,
			"lastServerSyncAt": now.Add(-10 * time.Hour).Format(time.RFC3339), "monotonicElapsedMs": elapsed.Milliseconds()}), 201, &r)
		return r
	}
	if r := send(now.Add(-time.Hour), 9*time.Hour); r.ClockSuspect || r.DelayedSync {
		t.Errorf("honest clock = %+v", r)
	}
	if r := send(now.Add(-6*time.Hour), 9*time.Hour); !r.ClockSuspect {
		t.Error("a clock turned back by 5 hours must be flagged")
	}
}
