import { formatDate, todayInBangkok } from '../../lib/format'

const WARN_DAYS = 60

/** วันหมดอายุหนังสือค้ำประกัน เตือนล่วงหน้าเพื่อให้มีเวลาต่ออายุกับธนาคาร */
export function ExpiryDate({ value }: { value: string }) {
  const days = Math.round((Date.parse(value) - Date.parse(todayInBangkok())) / 86_400_000)
  return (
    <>
      {formatDate(value)} {days < 0 && <span className="tag bad">หมดอายุแล้ว</span>}
      {days >= 0 && days <= WARN_DAYS && <span className="tag warn">{days === 0 ? 'หมดอายุวันนี้' : `อีก ${days} วัน`}</span>}
    </>
  )
}
