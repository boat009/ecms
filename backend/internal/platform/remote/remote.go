// Package remote เรียก REST API ของระบบภายนอกด้วยรูปแบบเดียวกัน: JSON, Bearer token และจำกัดเวลา
package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	timeout     = 30 * time.Second
	maxResponse = 32 << 20
)

// Endpoint คือปลายทางหนึ่งระบบ URL ว่างแปลว่ายังไม่ได้ตั้งค่าการเชื่อมต่อ
type Endpoint struct {
	URL   string
	Token string
}

func (e Endpoint) Configured() bool { return e.URL != "" }

// Rejected คือปลายทางรับคำขอแล้วแต่ปฏิเสธข้อมูล ส่งซ้ำด้วยข้อมูลเดิมจึงไม่มีทางผ่าน
type Rejected struct {
	Status  int    `json:"-"`
	Code    string `json:"errorCode"`
	Message string `json:"message"`
}

func (r *Rejected) Error() string {
	return fmt.Sprintf("rejected with HTTP %d %s: %s", r.Status, r.Code, r.Message)
}

// ปลายทางต้องเป็น URL ที่ตั้งไว้เท่านั้น จึงไม่ตาม redirect เพราะ token และข้อมูลอาจไปถึงที่อื่น
var client = &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// Call ส่ง body เป็น JSON (nil คือไม่มี body) แล้วอ่านคำตอบลง out
// key คือ Idempotency Key ที่ปลายทางใช้กันรายการซ้ำเมื่อส่งใหม่
func (e Endpoint) Call(ctx context.Context, method, key string, body, out any) error {
	var payload io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, e.URL, payload)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	if e.Token != "" {
		req.Header.Set("Authorization", "Bearer "+e.Token)
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxResponse+1))
	if err != nil {
		return err
	}
	if len(raw) > maxResponse {
		return errors.New("response is too large")
	}
	switch {
	case res.StatusCode == http.StatusBadRequest || res.StatusCode == http.StatusUnprocessableEntity:
		r := &Rejected{}
		_ = json.Unmarshal(raw, r) // คำตอบที่ไม่ใช่ JSON ยังถือว่าปฏิเสธ แต่ไม่มีรหัส
		r.Status = res.StatusCode
		return r
	case res.StatusCode < 200 || res.StatusCode > 299:
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	return nil
}
