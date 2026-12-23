# แอปหน้างาน ECMS

Flutter 3.50.4 สำหรับ Android และ iOS ใช้ API เดียวกับหน้าเว็บ

```sh
flutter pub get
flutter run --dart-define=API_URL=http://10.0.2.2:8080 --dart-define=DEV_LOGIN=true   # Android emulator กับ make api
flutter build apk --dart-define=API_URL=https://ecms.example.com                       # ใช้จริง เข้าผ่าน SSO
```

`API_URL` ต้องเป็น `https` ในฉบับ release ส่วน `DEV_LOGIN` ใช้ผู้ใช้ตัวอย่างแทน SSO และเซิร์ฟเวอร์ยอมเฉพาะเครื่องพัฒนา
ผู้ให้บริการ SSO ต้องอนุญาต redirect ของเซิร์ฟเวอร์ (`PUBLIC_URL`) เท่านั้น แอปรับผลต่อผ่าน `th.ecms.mobile:/login`

## โครงสร้าง

| ที่อยู่ | เนื้อหา |
| :--- | :--- |
| `lib/device` | กล้อง GPS นาฬิกา biometric และที่เก็บกุญแจ แยกเป็น interface เพื่อให้เทสต์แทนได้ |
| `lib/data` | เรียก API ฐานข้อมูล SQLCipher และคิวซิงค์ ไม่มีหน้าจอ |
| `lib/ui` | หน้าจอ |

ชนิดข้อมูลใน `lib/data/models.dart` เขียนเอง `test/contract_test.dart` ตรวจว่ายังตรงกับ `api/openapi.yaml`

## กฎที่ต้องรักษา

- ข้อมูลในเครื่องแยกไฟล์และกุญแจตามผู้ใช้ รูปอยู่ในฐานข้อมูลเดียวกันจึงถูกเข้ารหัสด้วย ห้ามเขียนรูปลงโฟลเดอร์อื่น
- ออฟไลน์ทำได้เฉพาะรายงานประจำวัน ถ่ายรูป และร่างรับของ การอนุมัติต้องออนไลน์ (NFR-1.1)
- ทุกคำขอที่ซิงค์ส่งต้องส่งซ้ำได้ เทสต์ตัดสัญญาณทีละคำขอทั้งก่อนและหลังถึงเซิร์ฟเวอร์
- ใบรับของที่เริ่มส่งแล้วแก้ไม่ได้จนกว่าเซิร์ฟเวอร์จะตอบ เพราะของอาจเข้าสต็อกไปแล้ว
- รูปที่ไม่มีสัญญาณ GPS ถ่ายได้แต่ไม่มีพิกัด รูปที่ตำแหน่งถูกจำลองถ่ายไม่ได้

## เทสต์

```sh
flutter analyze
TEST_API_URL=http://localhost:8080 flutter test -j 1   # ต้องเปิด make api ไว้ ไม่ตั้ง TEST_API_URL จะข้ามเทสต์ที่ใช้ API
```

ตั้ง `SCREENSHOT_DIR` ให้ `test/app_test.dart` เก็บภาพทุกหน้าทั้งธีมสว่างและมืด กล้อง GPS biometric และ Keystore จริงต้องทดสอบบนเครื่อง

## ก่อนแจกจ่าย

ฉบับ release ยังเซ็นด้วยกุญแจ debug ต้องสร้างกุญแจเซ็นของบริษัทและตั้งใน `android/app/build.gradle.kts` ส่วน iOS ต้องมีบัญชี Apple Developer
