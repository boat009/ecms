// Package crypt เข้ารหัสข้อมูลอ่อนไหว เช่น เลขบัญชีธนาคาร ด้วย AES-256-GCM ก่อนเก็บลงฐานข้อมูล
package crypt

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// Keyring มีกุญแจได้หลายดอก ใช้ดอกแรกเข้ารหัส ดอกที่เหลือไว้อ่านข้อมูลเก่าหลังเปลี่ยนกุญแจ
type Keyring struct {
	current string
	keys    map[string]cipher.AEAD
}

// ParseKeys อ่านรูปแบบ "v2:<base64 32 ไบต์>,v1:<base64 32 ไบต์>"
func ParseKeys(s string) (*Keyring, error) {
	k := &Keyring{keys: map[string]cipher.AEAD{}}
	for part := range strings.SplitSeq(s, ",") {
		id, encoded, ok := strings.Cut(strings.TrimSpace(part), ":")
		raw, err := base64.StdEncoding.DecodeString(encoded)
		if !ok || id == "" || err != nil || len(raw) != 32 {
			return nil, errors.New("each key must be <id>:<base64 of 32 bytes>")
		}
		if _, dup := k.keys[id]; dup {
			return nil, fmt.Errorf("duplicate key id %q", id)
		}
		block, err := aes.NewCipher(raw)
		if err != nil {
			return nil, err
		}
		if k.keys[id], err = cipher.NewGCMWithRandomNonce(block); err != nil {
			return nil, err
		}
		if k.current == "" {
			k.current = id
		}
	}
	return k, nil
}

// NewTestKeyring สร้างกุญแจสุ่มสำหรับการทดสอบ
func NewTestKeyring() *Keyring {
	raw := make([]byte, 32)
	rand.Read(raw)
	k, err := ParseKeys("test:" + base64.StdEncoding.EncodeToString(raw))
	if err != nil {
		panic(err)
	}
	return k
}

// Seal ผูกข้อมูลที่เข้ารหัสกับ owner จึงย้ายไปใส่แถวของคนอื่นแล้วถอดไม่ได้
func (k *Keyring) Seal(plain, owner string) (sealed []byte, keyID string) {
	return k.keys[k.current].Seal(nil, nil, []byte(plain), []byte(owner)), k.current
}

func (k *Keyring) Open(sealed []byte, keyID, owner string) (string, error) {
	aead, ok := k.keys[keyID]
	if !ok {
		return "", fmt.Errorf("encryption key %q is not configured", keyID)
	}
	plain, err := aead.Open(nil, nil, sealed, []byte(owner))
	return string(plain), err
}
