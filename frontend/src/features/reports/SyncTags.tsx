/** บอกผู้อนุมัติว่าข้อมูลขึ้นระบบช้า หรือนาฬิกาเครื่องเดินผิดปกติ (NFR-1.2) */
export const SyncTags = ({ delayedSync, clockSuspect }: { delayedSync: boolean; clockSuspect: boolean }) => (
  <>
    {delayedSync && <span className="tag">ส่งขึ้นระบบช้า</span>} {clockSuspect && <span className="tag warn">เวลาเครื่องผิดปกติ</span>}
  </>
)
