import { Navigate, Route, Routes } from 'react-router'
import { ApiError } from '../api/client'
import { Empty, ErrorNote, Loading, PageHeader } from '../components/ui'
import { ApprovalsPage } from '../features/approvals/ApprovalsPage'
import { BoqFormPage } from '../features/boq/BoqFormPage'
import { BoqListPage } from '../features/boq/BoqListPage'
import { BoqPage } from '../features/boq/BoqPage'
import { ContractFormPage } from '../features/contracts/ContractFormPage'
import { ContractListPage } from '../features/contracts/ContractListPage'
import { ContractPage } from '../features/contracts/ContractPage'
import { ItemFormPage } from '../features/items/ItemFormPage'
import { ItemListPage } from '../features/items/ItemListPage'
import { ItemPage } from '../features/items/ItemPage'
import { ProjectFormPage } from '../features/projects/ProjectFormPage'
import { ProjectPage } from '../features/projects/ProjectPage'
import { ProjectsPage } from '../features/projects/ProjectsPage'
import { ReportListPage } from '../features/reports/ReportListPage'
import { ReportPage } from '../features/reports/ReportPage'
import { RequisitionFormPage } from '../features/requisitions/RequisitionFormPage'
import { RequisitionListPage } from '../features/requisitions/RequisitionListPage'
import { RequisitionPage } from '../features/requisitions/RequisitionPage'
import { BaselineFormPage } from '../features/schedule/BaselineFormPage'
import { BaselineListPage } from '../features/schedule/BaselineListPage'
import { BaselinePage } from '../features/schedule/BaselinePage'
import { TimelinePage } from '../features/schedule/TimelinePage'
import { VendorFormPage } from '../features/vendors/VendorFormPage'
import { VendorListPage } from '../features/vendors/VendorListPage'
import { VendorPage } from '../features/vendors/VendorPage'
import { WbsPage } from '../features/wbs/WbsPage'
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
          <Route path="projects">
            <Route index element={<ProjectsPage />} />
            <Route path="new" element={<ProjectFormPage />} />
            <Route path=":id" element={<ProjectPage />} />
            <Route path=":id/edit" element={<ProjectFormPage />} />
          </Route>
          <Route path="contracts">
            <Route index element={<ContractListPage />} />
            <Route path="new" element={<ContractFormPage />} />
            <Route path=":id" element={<ContractPage />} />
            <Route path=":id/edit" element={<ContractFormPage />} />
          </Route>
          <Route path="boq">
            <Route index element={<BoqListPage />} />
            <Route path="new" element={<BoqFormPage />} />
            <Route path=":id" element={<BoqPage />} />
            <Route path=":id/edit" element={<BoqFormPage />} />
          </Route>
          <Route path="timeline">
            <Route index element={<TimelinePage />} />
            <Route path="baselines">
              <Route index element={<BaselineListPage />} />
              <Route path="new" element={<BaselineFormPage />} />
              <Route path=":id" element={<BaselinePage />} />
              <Route path=":id/edit" element={<BaselineFormPage />} />
            </Route>
          </Route>
          <Route path="daily-reports">
            <Route index element={<ReportListPage />} />
            <Route path=":id" element={<ReportPage />} />
          </Route>
          <Route path="wbs" element={<WbsPage />} />
          <Route path="items">
            <Route index element={<ItemListPage />} />
            <Route path="new" element={<ItemFormPage />} />
            <Route path=":id" element={<ItemPage />} />
            <Route path=":id/edit" element={<ItemFormPage />} />
          </Route>
          <Route path="vendors">
            <Route index element={<VendorListPage />} />
            <Route path="new" element={<VendorFormPage />} />
            <Route path=":id" element={<VendorPage />} />
            <Route path=":id/edit" element={<VendorFormPage />} />
          </Route>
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
