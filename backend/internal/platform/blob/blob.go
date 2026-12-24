// Package blob เก็บไฟล์แนบนอกฐานข้อมูล ใช้โฟลเดอร์บนเครื่องพัฒนา และ object storage แบบ S3 บน UAT และ Production
package blob

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// Store เก็บข้อมูลตาม key ที่ใช้ / คั่น การ Put ซ้ำเขียนทับของเดิม
type Store interface {
	Put(ctx context.Context, key, contentType string, data []byte) error
	Open(ctx context.Context, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, key string) error
}

type Config struct {
	Dir       string
	Endpoint  string // เช่น https://s3.ap-southeast-7.amazonaws.com
	Bucket    string
	Region    string
	AccessKey string // ว่างเมื่อเครื่องได้สิทธิ์จาก IAM role
	SecretKey string
}

func Open(c Config) (Store, error) {
	if c.Bucket == "" {
		if err := os.MkdirAll(c.Dir, 0o700); err != nil {
			return nil, fmt.Errorf("storage directory: %w", err)
		}
		root, err := os.OpenRoot(c.Dir)
		if err != nil {
			return nil, fmt.Errorf("storage directory: %w", err)
		}
		return dir{root}, nil
	}
	u, err := url.Parse(c.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("S3_ENDPOINT: %w", err)
	}
	creds := credentials.NewIAM("")
	if c.AccessKey != "" {
		creds = credentials.NewStaticV4(c.AccessKey, c.SecretKey, "")
	}
	client, err := minio.New(u.Host, &minio.Options{Creds: creds, Secure: u.Scheme == "https", Region: c.Region})
	if err != nil {
		return nil, fmt.Errorf("S3 client: %w", err)
	}
	return bucket{client, c.Bucket}, nil
}

// dir ใช้ os.Root เพื่อให้ key ออกนอกโฟลเดอร์ไม่ได้
type dir struct{ root *os.Root }

func (d dir) Put(_ context.Context, key, _ string, data []byte) error {
	if err := d.root.MkdirAll(filepath.Dir(key), 0o700); err != nil {
		return err
	}
	return d.root.WriteFile(key, data, 0o600)
}

func (d dir) Open(_ context.Context, key string) (io.ReadCloser, error) { return d.root.Open(key) }
func (d dir) Delete(_ context.Context, key string) error                { return d.root.Remove(key) }

type bucket struct {
	client *minio.Client
	name   string
}

func (b bucket) Put(ctx context.Context, key, contentType string, data []byte) error {
	_, err := b.client.PutObject(ctx, b.name, key, bytes.NewReader(data), int64(len(data)), minio.PutObjectOptions{ContentType: contentType})
	return err
}

func (b bucket) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	o, err := b.client.GetObject(ctx, b.name, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, err
	}
	if _, err := o.Stat(); err != nil { // GetObject ยังไม่ติดต่อเซิร์ฟเวอร์จนกว่าจะอ่าน
		o.Close()
		return nil, err
	}
	return o, nil
}

func (b bucket) Delete(ctx context.Context, key string) error {
	return b.client.RemoveObject(ctx, b.name, key, minio.RemoveObjectOptions{})
}
