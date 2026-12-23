import type { ReactNode } from 'react'
import type { Schemas } from '../api/client'
import { formatDateTime } from '../lib/format'
import { SyncTags } from './SyncTags'

/** รูปที่ถ่ายจากแอปมือถือ base คือ path ของเอกสารใน API */
export function Photos<T extends Schemas['SitePhoto']>({ base, photos, caption, empty }: { base: string; photos: T[]; caption: (photo: T) => string; empty: ReactNode }) {
  return (
    <section className="card">
      <h2>รูปถ่าย {photos.length} รูป</h2>
      {photos.length === 0 && <p className="muted">{empty}</p>}
      <div className="photos">
        {photos.map((p) => {
          const src = `/api/v1/${base}/photos/${p.id}`
          return (
            <figure key={p.id}>
              <a href={src} target="_blank" rel="noreferrer"><img src={src} alt={`${caption(p)} ถ่ายเมื่อ ${formatDateTime(p.deviceCapturedAt)}`} loading="lazy" /></a>
              <figcaption>
                {caption(p)}
                <div className="muted">{formatDateTime(p.deviceCapturedAt)}</div>
                {p.latitude !== null && p.longitude !== null && <div className="muted">พิกัด {p.latitude.toFixed(5)}, {p.longitude.toFixed(5)}</div>}
                <SyncTags {...p} />
              </figcaption>
            </figure>
          )
        })}
      </div>
    </section>
  )
}
