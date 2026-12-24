const baht = new Intl.NumberFormat('th-TH', { minimumFractionDigits: 2, maximumFractionDigits: 2 })
const price = new Intl.NumberFormat('th-TH', { minimumFractionDigits: 2, maximumFractionDigits: 6 })
const quantity = new Intl.NumberFormat('th-TH', { maximumFractionDigits: 4 })
const date = new Intl.DateTimeFormat('th-TH', { dateStyle: 'medium', timeZone: 'Asia/Bangkok' })
const month = new Intl.DateTimeFormat('th-TH', { month: 'long', year: 'numeric', timeZone: 'Asia/Bangkok' })
const dateTime = new Intl.DateTimeFormat('th-TH', { dateStyle: 'medium', timeStyle: 'short', timeZone: 'Asia/Bangkok' })

// Intl รับตัวเลขแบบ string โดยไม่แปลงเป็น float ยอดเงินจึงแสดงตรงกับที่เซิร์ฟเวอร์ส่งมา
const exact = (value: string) => value as `${number}`

export const formatBaht = (value: string) => baht.format(exact(value))
/** ราคาต่อหน่วย ละเอียดได้ถึง 6 ตำแหน่ง */
export const formatPrice = (value: string) => price.format(exact(value))
export const formatQty = (value: string) => quantity.format(exact(value))
export const formatDate = (value: string) => date.format(new Date(value))
/** งวดบัญชี รับวันแรกของเดือน */
export const formatMonth = (value: string) => month.format(new Date(value))
export const formatDateTime = (value: string) => dateTime.format(new Date(value))

/** วันนี้ตามเวลาไทย รูปแบบ YYYY-MM-DD ให้ตรงกับเซิร์ฟเวอร์ไม่ว่าเครื่องผู้ใช้ตั้งเขตเวลาใด */
export const todayInBangkok = () => new Intl.DateTimeFormat('sv-SE', { timeZone: 'Asia/Bangkok' }).format(new Date())
