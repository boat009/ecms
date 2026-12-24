package blob

import (
	"context"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// lockServer จำลองเฉพาะคำสั่งที่ Put ใช้ ignoresLock คือผู้ให้บริการที่รับไฟล์แต่ไม่ล็อก
func lockServer(t *testing.T, ignoresLock bool) (Config, *http.Header) {
	put := http.Header{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut:
			_, _ = io.Copy(io.Discard, r.Body)
			put = r.Header.Clone()
			w.Header().Set("ETag", `"x"`)
			w.Header().Set("X-Amz-Version-Id", "v1")
		case r.URL.Query().Has("retention") && ignoresLock:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`<Error><Code>NoSuchObjectLockConfiguration</Code></Error>`))
		case r.URL.Query().Has("retention"):
			_ = xml.NewEncoder(w).Encode(struct {
				XMLName               xml.Name `xml:"Retention"`
				Mode, RetainUntilDate string
			}{Mode: put.Get("X-Amz-Object-Lock-Mode"), RetainUntilDate: put.Get("X-Amz-Object-Lock-Retain-Until-Date")})
		default:
			w.WriteHeader(http.StatusNotImplemented)
		}
	}))
	t.Cleanup(srv.Close)
	return Config{Endpoint: srv.URL, Bucket: "audit", Region: "us-east-1", AccessKey: "key", SecretKey: "secret"}, &put
}

func TestArchiveLocksObjects(t *testing.T) {
	c, put := lockServer(t, false)
	a, err := OpenArchive(c, 10)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Put(context.Background(), "audit-log/1", []byte("x")); err != nil {
		t.Fatal(err)
	}
	until, err := time.Parse(time.RFC3339, put.Get("X-Amz-Object-Lock-Retain-Until-Date"))
	if put.Get("X-Amz-Object-Lock-Mode") != "COMPLIANCE" || err != nil || until.Before(time.Now().AddDate(10, 0, 0).Add(-time.Hour)) {
		t.Errorf("lock headers = %v", *put)
	}

	c, _ = lockServer(t, true)
	if a, err = OpenArchive(c, 10); err != nil {
		t.Fatal(err)
	}
	if err := a.Put(context.Background(), "audit-log/1", []byte("x")); err == nil {
		t.Error("an object stored without a lock must be an error")
	}
}

func TestArchiveDirectoryNeverOverwrites(t *testing.T) {
	ctx := context.Background()
	a, err := OpenArchive(Config{Dir: t.TempDir()}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Put(ctx, "audit-log/1", []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := a.Put(ctx, "audit-log/1", []byte("second")); err == nil {
		t.Error("overwrote an archived file")
	}
	if keys, err := a.List(ctx, "audit-log/"); err != nil || len(keys) != 1 || keys[0] != "audit-log/1" {
		t.Errorf("keys = %v, %v", keys, err)
	}
}

// TestArchiveOnRealServer ใช้ตอนเตรียม bucket จริง ตั้ง AUDIT_TEST_S3_* ให้ชี้ไปที่ bucket ทดลองซึ่งเปิด Object Lock
// ไฟล์ที่เขียนถูกล็อก 1 ปีและลบไม่ได้ จึงห้ามใช้ bucket ของ Production
func TestArchiveOnRealServer(t *testing.T) {
	c := Config{Endpoint: os.Getenv("AUDIT_TEST_S3_ENDPOINT"), Bucket: os.Getenv("AUDIT_TEST_S3_BUCKET"), Region: os.Getenv("AUDIT_TEST_S3_REGION"),
		AccessKey: os.Getenv("AUDIT_TEST_S3_ACCESS_KEY"), SecretKey: os.Getenv("AUDIT_TEST_S3_SECRET_KEY")}
	if c.Bucket == "" {
		t.Skip("AUDIT_TEST_S3_BUCKET is not set")
	}
	ctx := context.Background()
	a, err := OpenArchive(c, 1)
	if err != nil {
		t.Fatal(err)
	}
	key := "lock-test/" + time.Now().UTC().Format("20060102T150405.000000000")
	if err := a.Put(ctx, key, []byte("first")); err != nil {
		t.Fatal(err)
	}
	scheme, host, _ := strings.Cut(c.Endpoint, "://")
	client, err := minio.New(host, &minio.Options{Creds: credentials.NewStaticV4(c.AccessKey, c.SecretKey, ""), Secure: scheme == "https", Region: c.Region})
	if err != nil {
		t.Fatal(err)
	}
	info, err := client.StatObject(ctx, c.Bucket, key, minio.StatObjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.RemoveObject(ctx, c.Bucket, key, minio.RemoveObjectOptions{VersionID: info.VersionID}); err == nil {
		t.Error("deleted a locked version")
	}
	if err := client.RemoveObject(ctx, c.Bucket, key, minio.RemoveObjectOptions{VersionID: info.VersionID, GovernanceBypass: true}); err == nil {
		t.Error("deleted a locked version with bypass")
	}
	_ = client.RemoveObject(ctx, c.Bucket, key, minio.RemoveObjectOptions{}) // ซ่อนด้วย delete marker ได้ แต่สำเนายังอยู่
	if keys, err := a.List(ctx, key); err != nil || len(keys) != 1 {
		t.Errorf("hidden object is not listed: %v, %v", keys, err)
	}
	r, err := a.Open(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if got, err := io.ReadAll(r); err != nil || string(got) != "first" {
		t.Errorf("read %q, %v", got, err)
	}
}
