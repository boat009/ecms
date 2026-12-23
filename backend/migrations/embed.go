// Package migrations ฝังไฟล์ SQL ไว้ใน binary เพื่อให้ทุก environment ใช้ schema ชุดเดียวกัน
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
