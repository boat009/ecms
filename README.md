# ECMS

ระบบบริหารงานก่อสร้าง: backend ภาษา Go (modular monolith), เว็บ React + Vite และ PostgreSQL
การออกแบบทั้งหมดอยู่ใน [docs/sds/SDS-ECMS-001.md](docs/sds/SDS-ECMS-001.md) (มีฉบับ PDF และ Word ในโฟลเดอร์เดียวกัน)

## เริ่มใช้งานบนเครื่องพัฒนา

ต้องมี Go 1.27, Node.js, Docker และ make

```sh
make setup    # เปิดฐานข้อมูล สร้างตาราง ใส่ข้อมูลตัวอย่าง (ครั้งแรก)
make api      # หน้าต่างที่ 1
make web      # หน้าต่างที่ 2 แล้วเปิด http://localhost:5173
make worker   # หน้าต่างที่ 3 ถ้าต้องการลองงานเตือน SLA
```

เครื่องพัฒนาเลือกผู้ใช้ตัวอย่างจากหน้าเข้าสู่ระบบได้เลย ส่วน Production ต้องเข้าผ่าน SSO

ลองเส้นทางหลัก: เข้าเป็นวิศวกรสนาม สร้างใบขอซื้อแล้วส่ง จากนั้นเข้าเป็น PM เพื่ออนุมัติ

## โครงสร้าง

| ที่อยู่ | เนื้อหา |
| :--- | :--- |
| `api/openapi.yaml` | สัญญา API กลาง หน้าเว็บสร้างชนิดข้อมูลจากไฟล์นี้ |
| `backend/cmd` | โปรแกรม `api`, `worker`, `migrate`, `erd` |
| `backend/internal` | หนึ่ง package ต่อหนึ่งโมดูล และ `platform` สำหรับส่วนที่ใช้ร่วมกัน |
| `backend/migrations` | โครงสร้างฐานข้อมูลและกฎ TOA |
| `frontend/src` | หน้าเว็บ |
| `docs/sds` | เอกสารออกแบบระบบ (SDS) |
| `docs/er` | ER Diagram ครบทุกคอลัมน์ (Mermaid) แยกตาม schema |

## สถานะ

ทำงานครบตั้งแต่หน้าเว็บถึงฐานข้อมูล:

- เข้าสู่ระบบ สิทธิ์ตามบทบาท และขอบเขตโครงการ
- ใบขอซื้อหน้างาน: สร้าง ตรวจงบ รวมยอดกันแบ่งซื้อ เลือกเส้นทาง TOA อนุมัติ ส่งกลับ และปฏิเสธ
- กล่องงานรออนุมัติ และหน้างบโครงการ 3 ถัง

มีสูตรคำนวณพร้อมเทสต์ แต่ยังไม่มี API และหน้าจอ: IPC, รับรู้รายได้ POC, สำรองขาดทุน,
3-Way Match, ต้นทุนเฉลี่ย, การรับโอน และค่าเช่าอุปกรณ์

โมดูลอื่นมีเฉพาะตาราง แอปมือถือ รายงาน และการเชื่อมต่อระบบภายนอกยังไม่เริ่ม

## เพิ่มโมดูลใหม่

1. ตารางมีอยู่แล้ว ถ้าต้องแก้ให้เพิ่มไฟล์ migration ใหม่ ห้ามแก้ไฟล์เดิมที่ใช้งานแล้ว
2. เพิ่ม path ใน `api/openapi.yaml`
3. เขียน package ใน `backend/internal` โดยดู `procurement` เป็นตัวอย่าง
4. เอกสารที่ต้องอนุมัติให้ส่งผ่าน `approval` ห้ามเขียนกฎอนุมัติเอง
5. การเปลี่ยนงบให้ผ่าน `cost` ใน transaction เดียวกับเอกสาร
6. ลงทะเบียน route ใน `internal/app` แล้วเพิ่มหน้าใน `frontend/src`

## ตรวจสอบ

```sh
make test
make lint
make erd      # สร้าง docs/er ใหม่หลังแก้ migration
```

เทสต์ที่ใช้ฐานข้อมูลจะถูกข้ามถ้าไม่ได้ตั้ง `TEST_DATABASE_URL` คำสั่ง `make test` ตั้งให้แล้ว

ตรวจแล้วบน PostgreSQL 16 ส่วน PostgreSQL 17, Docker Compose, Dockerfile, คำสั่งใน Makefile และ GitHub Actions
เขียนไว้แล้วแต่ยังไม่เคยรันจริง

## ค่าตั้งของ Production

`APP_ENV`, `HTTP_ADDR`, `PUBLIC_URL`, `DATABASE_URL`, `MIGRATE_DATABASE_URL`,
`OIDC_ISSUER`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET`

`DATABASE_URL` ต้องใช้บัญชีที่เป็นสมาชิกของ `ecms_app` และไม่ใช่เจ้าของตาราง มิฉะนั้น API จะไม่เริ่มทำงาน
ห้ามเปิด `DEV_LOGIN` ใน Production
