package blob

import (
	"context"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
)

func TestStores(t *testing.T) {
	backend := s3mem.New()
	if err := backend.CreateBucket("photos"); err != nil {
		t.Fatal(err)
	}
	s3 := httptest.NewServer(gofakes3.New(backend).Server())
	defer s3.Close()

	for name, c := range map[string]Config{
		"directory": {Dir: t.TempDir()},
		"s3":        {Endpoint: s3.URL, Bucket: "photos", Region: "us-east-1", AccessKey: "key", SecretKey: "secret"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			store, err := Open(c)
			if err != nil {
				t.Fatal(err)
			}
			for _, content := range []string{"first", "second"} { // เขียนทับได้
				if err := store.Put(ctx, "a/b/photo.jpg", "image/jpeg", []byte(content)); err != nil {
					t.Fatal(err)
				}
			}
			r, err := store.Open(ctx, "a/b/photo.jpg")
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(r)
			r.Close()
			if err != nil || string(got) != "second" {
				t.Fatalf("read %q, %v", got, err)
			}
			if err := store.Delete(ctx, "a/b/photo.jpg"); err != nil {
				t.Fatal(err)
			}
			if _, err := store.Open(ctx, "a/b/photo.jpg"); err == nil {
				t.Error("deleted object is still readable")
			}
		})
	}

	store, err := Open(Config{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Put(context.Background(), "../outside.jpg", "image/jpeg", nil); err == nil {
		t.Error("key must not escape the storage directory")
	}
}
