import { useMutation, useQuery } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { NavLink, Outlet } from 'react-router'
import { api, unwrap } from '../api/client'
import { useMe } from './auth'
import { menuFor } from './menu'

export function Shell() {
  const me = useMe()
  const [open, setOpen] = useState(false)
  const inbox = useQuery({ queryKey: ['approvals'], queryFn: () => unwrap(api.GET('/api/v1/approvals')) })
  const logout = useMutation({
    mutationFn: () => unwrap(api.POST('/api/v1/auth/logout')),
    onSettled: () => window.location.assign('/'),
  })

  // เมนูยาวกว่าจอ เปิดหน้าโดยตรงแล้วต้องเห็นว่าอยู่เมนูใด
  const nav = useRef<HTMLElement>(null)
  useEffect(() => { nav.current?.querySelector('a.active')?.scrollIntoView({ block: 'nearest' }) }, [])

  return (
    <div className="shell">
      <a className="skip" href="#main">ข้ามไปเนื้อหา</a>
      <nav ref={nav} aria-label="เมนูหลัก" className={open ? 'open' : ''} onClick={() => setOpen(false)}>
        <strong className="brand">ECMS</strong>
        {menuFor(me).map((g) => (
          <section key={g.group}>
            <h2>{g.group}</h2>
            {g.items.map((i) => (
              <NavLink key={i.path} to={i.path} className={i.planned ? 'planned' : ''}>
                {i.label}
                {i.path === '/approvals' && !!inbox.data?.length && <span className="count">{inbox.data.length}</span>}
              </NavLink>
            ))}
          </section>
        ))}
      </nav>
      <div className="content">
        <div className="topbar">
          <button type="button" className="menu-button" aria-expanded={open} onClick={() => setOpen(!open)}>เมนู</button>
          <div className="who">
            <b>{me.name}</b>
            <span>{me.roles.map((r) => r.name).join(', ')}</span>
          </div>
          <button type="button" onClick={() => logout.mutate()} disabled={logout.isPending}>ออกจากระบบ</button>
        </div>
        <main id="main" tabIndex={-1}>
          <Outlet />
        </main>
      </div>
    </div>
  )
}
