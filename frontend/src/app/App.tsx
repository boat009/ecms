import { Navigate, Route, Routes } from 'react-router'
import { ApiError } from '../api/client'
import { Empty, ErrorNote, Loading, PageHeader } from '../components/ui'
import { ApprovalsPage } from '../features/approvals/ApprovalsPage'
import { ProjectsPage } from '../features/projects/ProjectsPage'
import { RequisitionFormPage } from '../features/requisitions/RequisitionFormPage'
import { RequisitionListPage } from '../features/requisitions/RequisitionListPage'
import { RequisitionPage } from '../features/requisitions/RequisitionPage'
import { MeContext, useMeQuery } from './auth'
import { Login } from './Login'
import { MENU, type MenuItem } from './menu'
import { Shell } from './Shell'

export function App() {
  const me = useMeQuery()
  if (me.isPending) return <Loading />
  if (me.error instanceof ApiError && me.error.status === 401) return <Login />
  if (me.error) return <ErrorNote error={me.error} />

  return (
    <MeContext value={me.data}>
      <Routes>
        <Route element={<Shell />}>
          <Route index element={<Navigate to="/approvals" replace />} />
          <Route path="approvals" element={<ApprovalsPage />} />
          <Route path="projects" element={<ProjectsPage />} />
          <Route path="requisitions">
            <Route index element={<RequisitionListPage />} />
            <Route path="new" element={<RequisitionFormPage />} />
            <Route path=":id" element={<RequisitionPage />} />
            <Route path=":id/edit" element={<RequisitionFormPage />} />
          </Route>
          {MENU.flatMap((g) => g.items).filter((i) => i.planned).map((i) => <Route key={i.path} path={i.path} element={<PlannedPage item={i} />} />)}
          <Route path="*" element={<Empty>ไม่พบหน้านี้</Empty>} />
        </Route>
      </Routes>
    </MeContext>
  )
}

const PlannedPage = ({ item }: { item: MenuItem }) => (
  <>
    <PageHeader title={item.label} />
    <Empty>หน้านี้ยังไม่พัฒนา ข้อกำหนดอยู่ใน SRS {item.planned}</Empty>
  </>
)
