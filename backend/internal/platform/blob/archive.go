package blob

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
)

// Archive เก็บไฟล์แบบเขียนครั้งเดียว (WORM) แก้หรือลบก่อนครบกำหนดไม่ได้
type Archive interface {
	Put(ctx context.Context, key string, data []byte) error
	// List คืน key ทั้งหมดที่ขึ้นต้นด้วย prefix รวมไฟล์ที่ถูกซ่อนด้วยคำสั่งลบ
	List(ctx context.Context, prefix string) ([]string, error)
	// Open คืนเนื้อไฟล์ฉบับแรกที่เขียน
	Open(ctx context.Context, key string) (io.ReadCloser, error)
}

// OpenArchive ใช้ bucket ที่เปิด Object Lock หรือโฟลเดอร์บนเครื่องพัฒนาซึ่งกันได้แค่การเขียนทับ
func OpenArchive(c Config, keepYears int) (Archive, error) {
	s, err := Open(c)
	if err != nil {
		return nil, err
	}
	if b, ok := s.(bucket); ok {
		return lockedBucket{b, keepYears}, nil
	}
	return archiveDir{s.(dir)}, nil
}

type lockedBucket struct {
	bucket
	years int
}

func (b lockedBucket) Put(ctx context.Context, key string, data []byte) error {
	until := time.Now().UTC().AddDate(b.years, 0, 0)
	info, err := b.client.PutObject(ctx, b.name, key, bytes.NewReader(data), int64(len(data)), minio.PutObjectOptions{
		ContentType: "application/gzip", SendContentMd5: true, Mode: minio.Compliance, RetainUntilDate: until})
	if err != nil {
		return err
	}
	// ผู้ให้บริการบางรายรับไฟล์แต่ไม่สนใจคำสั่งล็อก จึงต้องถามกลับว่าล็อกจริง
	mode, locked, err := b.client.GetObjectRetention(ctx, b.name, key, info.VersionID)
	if err != nil {
		return fmt.Errorf("object lock of %s: %w", key, err)
	}
	if mode == nil || *mode != minio.Compliance || locked == nil || locked.Before(until.Add(-time.Hour)) {
		return fmt.Errorf("%s was stored without a compliance lock", key)
	}
	return nil
}

func (b lockedBucket) versions(ctx context.Context, prefix string, visit func(minio.ObjectInfo)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	for o := range b.client.ListObjects(ctx, b.name, minio.ListObjectsOptions{Prefix: prefix, Recursive: true, WithVersions: true}) {
		if o.Err != nil {
			return o.Err
		}
		if !o.IsDeleteMarker {
			visit(o)
		}
	}
	return ctx.Err()
}

func (b lockedBucket) List(ctx context.Context, prefix string) ([]string, error) {
	var keys []string
	seen := map[string]bool{}
	err := b.versions(ctx, prefix, func(o minio.ObjectInfo) {
		if !seen[o.Key] {
			seen[o.Key] = true
			keys = append(keys, o.Key)
		}
	})
	return keys, err
}

func (b lockedBucket) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	var first minio.ObjectInfo
	if err := b.versions(ctx, key, func(o minio.ObjectInfo) {
		if o.Key == key && (first.Key == "" || o.LastModified.Before(first.LastModified)) {
			first = o
		}
	}); err != nil {
		return nil, err
	}
	if first.Key == "" {
		return nil, fs.ErrNotExist
	}
	return b.client.GetObject(ctx, b.name, key, minio.GetObjectOptions{VersionID: first.VersionID})
}

type archiveDir struct{ dir }

func (d archiveDir) Put(_ context.Context, key string, data []byte) error {
	if err := d.root.MkdirAll(filepath.Dir(key), 0o700); err != nil {
		return err
	}
	f, err := d.root.OpenFile(key, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o400)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}

func (d archiveDir) List(_ context.Context, prefix string) ([]string, error) {
	var keys []string
	err := fs.WalkDir(d.root.FS(), ".", func(path string, e fs.DirEntry, err error) error {
		if err == nil && !e.IsDir() && strings.HasPrefix(path, prefix) {
			keys = append(keys, path)
		}
		return err
	})
	return keys, err
}
