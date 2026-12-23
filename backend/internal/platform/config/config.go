// Package config อ่านค่าตั้งต้นของระบบจาก environment variable
package config

import (
	"errors"
	"fmt"
	"os"

	"ecms/backend/internal/platform/crypt"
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
	var err error
	if c.DataKeys, err = crypt.ParseKeys(os.Getenv("DATA_KEYS")); err != nil {
		errs = append(errs, fmt.Errorf("DATA_KEYS: %w", err))
	}
	return c, errors.Join(errs...)
}
