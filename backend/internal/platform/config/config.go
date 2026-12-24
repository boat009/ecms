// Package config อ่านค่าตั้งต้นของระบบจาก environment variable
package config

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"ecms/backend/internal/platform/blob"
	"ecms/backend/internal/platform/crypt"
	"ecms/backend/internal/platform/remote"
)

const Development = "development"

type Config struct {
	Env         string
	Addr        string
	DatabaseURL string
	PublicURL   string
	DevLogin    bool
	OIDC        OIDC
	DataKeys    *crypt.Keyring
	Storage     blob.Config
	AuditStore  blob.Config // สำเนา WORM ของ Audit Log ใช้เฉพาะ worker
	External    External
}

// External คือระบบภายนอกตาม SRS โมดูล 7 ระบบที่ไม่ได้ตั้งค่าจะไม่ถูกเรียก และงานของระบบนั้นรอให้คนทำด้วยไฟล์
type External struct {
	ERP             remote.Endpoint
	ETax            remote.Endpoint
	HR              remote.Endpoint // รายชื่อพนักงานรายวัน
	HRWebhookSecret string          // ว่างคือปิดรับ webhook
}

type OIDC struct {
	Issuer       string
	ClientID     string
	ClientSecret string
}

func Load() (Config, error) {
	c := Config{
		Env:         os.Getenv("APP_ENV"),
		Addr:        os.Getenv("HTTP_ADDR"),
		DatabaseURL: os.Getenv("DATABASE_URL"),
		PublicURL:   os.Getenv("PUBLIC_URL"),
		DevLogin:    os.Getenv("DEV_LOGIN") == "true",
		OIDC: OIDC{
			Issuer:       os.Getenv("OIDC_ISSUER"),
			ClientID:     os.Getenv("OIDC_CLIENT_ID"),
			ClientSecret: os.Getenv("OIDC_CLIENT_SECRET"),
		},
		Storage: blob.Config{
			Dir:       os.Getenv("STORAGE_DIR"),
			Endpoint:  os.Getenv("S3_ENDPOINT"),
			Bucket:    os.Getenv("S3_BUCKET"),
			Region:    os.Getenv("S3_REGION"),
			AccessKey: os.Getenv("S3_ACCESS_KEY"),
			SecretKey: os.Getenv("S3_SECRET_KEY"),
		},
		AuditStore: blob.Config{
			Dir:       os.Getenv("AUDIT_STORAGE_DIR"),
			Endpoint:  os.Getenv("AUDIT_S3_ENDPOINT"),
			Bucket:    os.Getenv("AUDIT_S3_BUCKET"),
			Region:    os.Getenv("AUDIT_S3_REGION"),
			AccessKey: os.Getenv("AUDIT_S3_ACCESS_KEY"),
			SecretKey: os.Getenv("AUDIT_S3_SECRET_KEY"),
		},
		External: External{
			ERP:             remote.Endpoint{URL: os.Getenv("ERP_URL"), Token: os.Getenv("ERP_TOKEN")},
			ETax:            remote.Endpoint{URL: os.Getenv("ETAX_URL"), Token: os.Getenv("ETAX_TOKEN")},
			HR:              remote.Endpoint{URL: os.Getenv("HR_URL"), Token: os.Getenv("HR_TOKEN")},
			HRWebhookSecret: os.Getenv("HR_WEBHOOK_SECRET"),
		},
	}
	if c.Addr == "" {
		c.Addr = ":8080"
	}

	var errs []error
	switch c.Env {
	case Development, "uat", "production":
	default:
		errs = append(errs, fmt.Errorf("APP_ENV must be development, uat or production, got %q", c.Env))
	}
	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	if c.PublicURL == "" {
		errs = append(errs, errors.New("PUBLIC_URL is required"))
	}
	if c.DevLogin && c.Env != Development {
		errs = append(errs, errors.New("DEV_LOGIN is allowed only with APP_ENV=development"))
	}
	if !c.DevLogin && (c.OIDC.Issuer == "" || c.OIDC.ClientID == "" || c.OIDC.ClientSecret == "") {
		errs = append(errs, errors.New("OIDC_ISSUER, OIDC_CLIENT_ID and OIDC_CLIENT_SECRET are required unless DEV_LOGIN=true"))
	}
	if c.Env == Development {
		if c.Storage.Bucket == "" && c.Storage.Dir == "" {
			errs = append(errs, errors.New("STORAGE_DIR or S3_BUCKET is required"))
		}
	} else if c.Storage.Bucket == "" || !strings.HasPrefix(c.Storage.Endpoint, "https://") {
		errs = append(errs, errors.New("S3_BUCKET and an https S3_ENDPOINT are required outside development"))
	}
	for name, e := range map[string]remote.Endpoint{"ERP_URL": c.External.ERP, "ETAX_URL": c.External.ETax, "HR_URL": c.External.HR} {
		if c.Env != Development && e.Configured() && !strings.HasPrefix(e.URL, "https://") {
			errs = append(errs, fmt.Errorf("%s must use https outside development", name))
		}
	}
	if secret := c.External.HRWebhookSecret; secret != "" && len(secret) < 32 {
		errs = append(errs, errors.New("HR_WEBHOOK_SECRET must be at least 32 characters"))
	}
	var err error
	if c.DataKeys, err = crypt.ParseKeys(os.Getenv("DATA_KEYS")); err != nil {
		errs = append(errs, fmt.Errorf("DATA_KEYS: %w", err))
	}
	return c, errors.Join(errs...)
}

// CheckAuditStore เรียกจาก worker เท่านั้น API ไม่ควรถือกุญแจของที่เก็บสำเนา เพื่อให้ผู้ที่เจาะ API ได้แตะสำเนาไม่ได้
func (c Config) CheckAuditStore() error {
	a := c.AuditStore
	if c.Env == Development {
		if a.Bucket == "" && a.Dir == "" {
			return errors.New("AUDIT_STORAGE_DIR or AUDIT_S3_BUCKET is required")
		}
		return nil
	}
	if a.Bucket == "" || !strings.HasPrefix(a.Endpoint, "https://") {
		return errors.New("AUDIT_S3_BUCKET and an https AUDIT_S3_ENDPOINT are required outside development")
	}
	if a.Bucket == c.Storage.Bucket && a.Endpoint == c.Storage.Endpoint {
		return errors.New("AUDIT_S3_BUCKET must not be the bucket that holds attachments")
	}
	return nil
}
