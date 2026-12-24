// Package sheet อ่านตารางจากไฟล์ .xlsx หรือ .csv ที่ผู้ใช้อัปโหลด
package sheet

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io"
	"net/http"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
	"golang.org/x/text/encoding/charmap"

	"ecms/backend/internal/platform/httpx"
)

const maxFile = 5 << 20

// FileError ชี้แถวในไฟล์ที่ผิด นับแถวแรกเป็น 1 เหมือนที่ Excel แสดง
type FileError struct {
	Row     int    `json:"row"`
	Message string `json:"message"`
}

func BadFile(message string) error {
	return httpx.NewError(http.StatusUnprocessableEntity, "BAD_FILE", message)
}

// Read อ่านทุกแถวของแผ่นงานแรกจาก body ของคำขอ
func Read(w http.ResponseWriter, r *http.Request) ([][]string, error) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxFile))
	if err != nil {
		if tooBig := new(http.MaxBytesError); errors.As(err, &tooBig) {
			return nil, BadFile("ไฟล์ใหญ่เกิน 5 MB")
		}
		return nil, err
	}
	return readRows(raw)
}

func readRows(raw []byte) ([][]string, error) {
	if bytes.HasPrefix(raw, []byte("PK")) {
		f, err := excelize.OpenReader(bytes.NewReader(raw), excelize.Options{RawCellValue: true, UnzipSizeLimit: 100 << 20, UnzipXMLSizeLimit: 16 << 20})
		if err != nil {
			return nil, BadFile("เปิดไฟล์ Excel ไม่ได้ โปรดบันทึกเป็น .xlsx ใหม่")
		}
		defer f.Close()
		rows, err := f.GetRows(f.GetSheetName(0))
		if err != nil {
			return nil, BadFile("อ่านแผ่นงานแรกของไฟล์ไม่ได้")
		}
		return rows, nil
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(raw) { // Excel ภาษาไทยบันทึก CSV เป็น Windows-874
		decoded, err := charmap.Windows874.NewDecoder().Bytes(raw)
		if err != nil {
			return nil, BadFile("อ่านตัวอักษรในไฟล์ไม่ได้ โปรดบันทึกเป็น CSV UTF-8 หรือ .xlsx")
		}
		raw = decoded
	}
	reader := csv.NewReader(bytes.NewReader(raw))
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	var rows [][]string
	for {
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			return rows, nil
		}
		if err != nil {
			return nil, BadFile("รูปแบบ CSV ไม่ถูกต้อง")
		}
		// csv ข้ามบรรทัดว่าง จึงเติมให้เลขแถวตรงกับที่ผู้ใช้เห็นในไฟล์
		for line, _ := reader.FieldPos(0); len(rows) < line-1; {
			rows = append(rows, nil)
		}
		rows = append(rows, row)
	}
}
