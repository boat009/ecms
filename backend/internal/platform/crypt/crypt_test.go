package crypt

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestKeyRotationAndOwnerBinding(t *testing.T) {
	key := func(id, b string) string {
		return id + ":" + base64.StdEncoding.EncodeToString([]byte(strings.Repeat(b, 32)))
	}
	old, err := ParseKeys(key("v1", "a"))
	if err != nil {
		t.Fatal(err)
	}
	sealed, id := old.Seal("1234567890", "vendor-a")
	rotated, err := ParseKeys(key("v2", "b") + "," + key("v1", "a"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := rotated.Open(sealed, id, "vendor-a"); err != nil || got != "1234567890" {
		t.Errorf("open after rotation = %q, %v", got, err)
	}
	if _, id := rotated.Seal("x", "y"); id != "v2" {
		t.Errorf("new data uses key %s, want v2", id)
	}
	if _, err := rotated.Open(sealed, id, "vendor-b"); err == nil {
		t.Error("data moved to another vendor was accepted")
	}
	for _, bad := range []string{"", "v1", "v1:abc", key("v1", "a") + "," + key("v1", "b")} {
		if _, err := ParseKeys(bad); err == nil {
			t.Errorf("ParseKeys(%q) accepted", bad)
		}
	}
}
