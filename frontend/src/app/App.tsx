import { Navigate, Route, Routes } from 'react-router'
import { ApiError } from '../api/client'
import { Empty, ErrorNote, Loading } from '../components/ui'
import { AdjustmentFormPage } from '../features/adjustments/AdjustmentFormPage'
import { AdjustmentListPage } from '../features/adjustments/AdjustmentListPage'
import { AdjustmentPage } from '../features/adjustments/AdjustmentPage'
import { ApprovalsPage } from '../features/approvals/ApprovalsPage'
import { AuditLogPage } from '../features/audit/AuditLogPage'
import { SodPage } from '../features/audit/SodPage'
import { BankExportListPage } from '../features/bankExports/BankExportListPage'
import { BankExportPage } from '../features/bankExports/BankExportPage'
import { BoqFormPage } from '../features/boq/BoqFormPage'
import { BoqListPage } from '../features/boq/BoqListPage'
import { BoqPage } from '../features/boq/BoqPage'
import { BudgetTransferFormPage } from '../features/budgetTransfers/BudgetTransferFormPage'
import { BudgetTransferListPage } from '../features/budgetTransfers/BudgetTransferListPage'
import { BudgetTransferPage } from '../features/budgetTransfers/BudgetTransferPage'
import { PeriodListPage } from '../features/closing/PeriodListPage'
import { PeriodPage } from '../features/closing/PeriodPage'
import { ProvisionPage } from '../features/closing/ProvisionPage'
import { ReopenPage } from '../features/closing/ReopenPage'
import { ContractFormPage } from '../features/contracts/ContractFormPage'
import { ContractListPage } from '../features/contracts/ContractListPage'
import { ContractPage } from '../features/contracts/ContractPage'
import { CountListPage } from '../features/counts/CountListPage'
import { CountPage } from '../features/counts/CountPage'
import { DelegationsPage } from '../features/delegations/DelegationsPage'
import { EacFormPage } from '../features/eac/EacFormPage'
import { EacListPage } from '../features/eac/EacListPage'
import { EacPage } from '../features/eac/EacPage'
import { EquipmentPage } from '../features/equipment/EquipmentPage'
import { EquipmentTransferFormPage } from '../features/equipment/EquipmentTransferFormPage'
import { EquipmentTransferListPage } from '../features/equipment/EquipmentTransferListPage'
import { EquipmentTransferPage } from '../features/equipment/EquipmentTransferPage'
import { LossFormPage } from '../features/equipment/LossFormPage'
import { LossListPage } from '../features/equipment/LossListPage'
import { LossPage } from '../features/equipment/LossPage'
import { RentalRateFormPage } from '../features/equipment/RentalRateFormPage'
import { RentalRateListPage } from '../features/equipment/RentalRateListPage'
import { RentalRatePage } from '../features/equipment/RentalRatePage'
import { AccountsPage } from '../features/gl/AccountsPage'
import { BatchListPage } from '../features/gl/BatchListPage'
import { BatchPage } from '../features/gl/BatchPage'
import { HomePage } from '../features/home/HomePage'
import { MyDocumentsPage } from '../features/home/MyDocumentsPage'
import { HQBudgetFormPage } from '../features/hqBudgets/HQBudgetFormPage'
import { HQBudgetListPage } from '../features/hqBudgets/HQBudgetListPage'
import { HQBudgetPage } from '../features/hqBudgets/HQBudgetPage'
import { HQRequisitionFormPage } from '../features/hqRequisitions/HQRequisitionFormPage'
import { HQRequisitionListPage } from '../features/hqRequisitions/HQRequisitionListPage'
import { HQRequisitionPage } from '../features/hqRequisitions/HQRequisitionPage'
import { InspectionFormPage } from '../features/inspections/InspectionFormPage'
import { InspectionListPage } from '../features/inspections/InspectionListPage'
import { InspectionPage } from '../features/inspections/InspectionPage'
import { IntegrationsPage } from '../features/integrations/IntegrationsPage'
import { IpcFormPage } from '../features/ipcs/IpcFormPage'
import { IpcListPage } from '../features/ipcs/IpcListPage'
import { IpcPage } from '../features/ipcs/IpcPage'
import { IssueFormPage } from '../features/issues/IssueFormPage'
import { IssueListPage } from '../features/issues/IssueListPage'
import { ItemFormPage } from '../features/items/ItemFormPage'
import { ItemListPage } from '../features/items/ItemListPage'
import { ItemPage } from '../features/items/ItemPage'
import { MaterialRequisitionFormPage } from '../features/materialRequisitions/MaterialRequisitionFormPage'
import { MaterialRequisitionListPage } from '../features/materialRequisitions/MaterialRequisitionListPage'
import { MaterialRequisitionPage } from '../features/materialRequisitions/MaterialRequisitionPage'
import { NotificationsPage } from '../features/notifications/NotificationsPage'
import { OpeningFormPage } from '../features/openings/OpeningFormPage'
import { OpeningListPage } from '../features/openings/OpeningListPage'
import { OpeningPage } from '../features/openings/OpeningPage'
import { OrderFormPage } from '../features/orders/OrderFormPage'
import { OrderListPage } from '../features/orders/OrderListPage'
import { OrderPage } from '../features/orders/OrderPage'
import { AccessReviewPage } from '../features/oversight/AccessReviewPage'
import { ExceptionListPage } from '../features/oversight/ExceptionListPage'
import { PayableFormPage } from '../features/payables/PayableFormPage'
import { PayableListPage } from '../features/payables/PayableListPage'
import { PayablePage } from '../features/payables/PayablePage'
import { PaymentFormPage } from '../features/payables/PaymentFormPage'
import { PaymentListPage } from '../features/payables/PaymentListPage'
import { PaymentPage } from '../features/payables/PaymentPage'
import { FundsPage } from '../features/pettyCash/FundsPage'
import { VoucherFormPage } from '../features/pettyCash/VoucherFormPage'
import { VoucherListPage } from '../features/pettyCash/VoucherListPage'
import { VoucherPage } from '../features/pettyCash/VoucherPage'
import { ProjectFormPage } from '../features/projects/ProjectFormPage'
import { ProjectPage } from '../features/projects/ProjectPage'
import { ProjectsPage } from '../features/projects/ProjectsPage'
import { ReceiptFormPage } from '../features/receipts/ReceiptFormPage'
import { ReceiptListPage } from '../features/receipts/ReceiptListPage'
import { ReceiptPage } from '../features/receipts/ReceiptPage'
import { AgingPage } from '../features/receivables/AgingPage'
import { BillingFormPage } from '../features/receivables/BillingFormPage'
import { BillingListPage } from '../features/receivables/BillingListPage'
import { BillingPage } from '../features/receivables/BillingPage'
import { GuaranteeListPage } from '../features/receivables/GuaranteeListPage'
import { ReportCatalogPage } from '../features/reporting/ReportCatalogPage'
import { ReportViewPage } from '../features/reporting/ReportViewPage'
import { ReportListPage } from '../features/reports/ReportListPage'
import { ReportPage } from '../features/reports/ReportPage'
import { RequisitionFormPage } from '../features/requisitions/RequisitionFormPage'
import { RequisitionListPage } from '../features/requisitions/RequisitionListPage'
import { RequisitionPage } from '../features/requisitions/RequisitionPage'
import { SafetyFormPage } from '../features/safety/SafetyFormPage'
import { SafetyListPage } from '../features/safety/SafetyListPage'
import { SafetyPage } from '../features/safety/SafetyPage'
import { BaselineFormPage } from '../features/schedule/BaselineFormPage'
import { BaselineListPage } from '../features/schedule/BaselineListPage'
import { BaselinePage } from '../features/schedule/BaselinePage'
import { TimelinePage } from '../features/schedule/TimelinePage'
import { ApproversPage } from '../features/settings/ApproversPage'
import { ParameterChangePage } from '../features/settings/ParameterChangePage'
import { ParametersPage } from '../features/settings/ParametersPage'
import { RolesPage } from '../features/settings/RolesPage'
import { ToaEditPage } from '../features/settings/ToaEditPage'
import { ToaListPage } from '../features/settings/ToaListPage'
import { ToaPage } from '../features/settings/ToaPage'
import { UserListPage } from '../features/settings/UserListPage'
import { UserNewPage } from '../features/settings/UserNewPage'
import { UserPage } from '../features/settings/UserPage'
import { StockAgingPage } from '../features/stock/StockAgingPage'
import { StockMovementsPage } from '../features/stock/StockMovementsPage'
import { StockPage } from '../features/stock/StockPage'
import { ReleasePage } from '../features/subcontracts/ReleasePage'
import { SubcontractFormPage } from '../features/subcontracts/SubcontractFormPage'
import { SubcontractListPage } from '../features/subcontracts/SubcontractListPage'
import { SubcontractPage } from '../features/subcontracts/SubcontractPage'
import { TimesheetFormPage } from '../features/timesheets/TimesheetFormPage'
import { TimesheetListPage } from '../features/timesheets/TimesheetListPage'
import { TimesheetPage } from '../features/timesheets/TimesheetPage'
import { InTransitPage } from '../features/transfers/InTransitPage'
import { TransferFormPage } from '../features/transfers/TransferFormPage'
import { TransferListPage } from '../features/transfers/TransferListPage'
import { TransferPage } from '../features/transfers/TransferPage'
import { VariationFormPage } from '../features/variations/VariationFormPage'
import { VariationListPage } from '../features/variations/VariationListPage'
import { VariationPage } from '../features/variations/VariationPage'
import { VendorFormPage } from '../features/vendors/VendorFormPage'
import { VendorListPage } from '../features/vendors/VendorListPage'
import { VendorPage } from '../features/vendors/VendorPage'
import { WbsPage } from '../features/wbs/WbsPage'
import { MeContext, useMeQuery } from './auth'
import { Login } from './Login'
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
          <Route index element={<HomePage />} />
          <Route path="my-documents" element={<MyDocumentsPage />} />
          <Route path="approvals" element={<ApprovalsPage />} />
          <Route path="notifications" element={<NotificationsPage />} />
          <Route path="delegations" element={<DelegationsPage />} />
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
          <Route path="hq-budgets">
            <Route index element={<HQBudgetListPage />} />
            <Route path="new" element={<HQBudgetFormPage />} />
            <Route path=":id" element={<HQBudgetPage />} />
            <Route path=":id/edit" element={<HQBudgetFormPage />} />
          </Route>
          <Route path="hq-requisitions">
            <Route index element={<HQRequisitionListPage />} />
            <Route path="new" element={<HQRequisitionFormPage />} />
            <Route path=":id" element={<HQRequisitionPage />} />
            <Route path=":id/edit" element={<HQRequisitionFormPage />} />
          </Route>
          <Route path="purchase-orders">
            <Route index element={<OrderListPage />} />
            <Route path="new" element={<OrderFormPage />} />
            <Route path=":id" element={<OrderPage />} />
            <Route path=":id/edit" element={<OrderFormPage />} />
            <Route path=":id/amend" element={<OrderFormPage amend />} />
          </Route>
          <Route path="goods-receipts">
            <Route index element={<ReceiptListPage />} />
            <Route path="new" element={<ReceiptFormPage />} />
            <Route path=":id" element={<ReceiptPage />} />
          </Route>
          <Route path="material-requisitions">
            <Route index element={<MaterialRequisitionListPage />} />
            <Route path="new" element={<MaterialRequisitionFormPage />} />
            <Route path=":id" element={<MaterialRequisitionPage />} />
            <Route path=":id/edit" element={<MaterialRequisitionFormPage />} />
          </Route>
          <Route path="transfers">
            <Route index element={<TransferListPage />} />
            <Route path="in-transit" element={<InTransitPage />} />
            <Route path="new" element={<TransferFormPage />} />
            <Route path=":id" element={<TransferPage />} />
            <Route path=":id/edit" element={<TransferFormPage />} />
          </Route>
          <Route path="material-issues">
            <Route index element={<IssueListPage />} />
            <Route path="new" element={<IssueFormPage />} />
          </Route>
          <Route path="stock-counts">
            <Route index element={<CountListPage />} />
            <Route path=":id" element={<CountPage />} />
          </Route>
          <Route path="stock-adjustments">
            <Route index element={<AdjustmentListPage />} />
            <Route path="new" element={<AdjustmentFormPage />} />
            <Route path=":id" element={<AdjustmentPage />} />
            <Route path=":id/edit" element={<AdjustmentFormPage />} />
          </Route>
          <Route path="stock">
            <Route index element={<StockPage />} />
            <Route path="aging" element={<StockAgingPage />} />
            <Route path=":warehouseId/:itemId" element={<StockMovementsPage />} />
          </Route>
          <Route path="subcontracts">
            <Route index element={<SubcontractListPage />} />
            <Route path="new" element={<SubcontractFormPage />} />
            <Route path=":id" element={<SubcontractPage />} />
            <Route path=":id/edit" element={<SubcontractFormPage />} />
            <Route path=":id/amend" element={<SubcontractFormPage amend />} />
          </Route>
          <Route path="ipcs">
            <Route index element={<IpcListPage />} />
            <Route path="new" element={<IpcFormPage />} />
            <Route path=":id" element={<IpcPage />} />
            <Route path=":id/edit" element={<IpcFormPage />} />
          </Route>
          <Route path="retention-releases/:id" element={<ReleasePage />} />
          <Route path="variation-orders">
            <Route index element={<VariationListPage />} />
            <Route path="new" element={<VariationFormPage />} />
            <Route path=":id" element={<VariationPage />} />
            <Route path=":id/edit" element={<VariationFormPage />} />
          </Route>
          <Route path="inspections">
            <Route index element={<InspectionListPage />} />
            <Route path="new" element={<InspectionFormPage />} />
            <Route path=":id" element={<InspectionPage />} />
            <Route path=":id/edit" element={<InspectionFormPage />} />
          </Route>
          <Route path="safety-reports">
            <Route index element={<SafetyListPage />} />
            <Route path="new" element={<SafetyFormPage />} />
            <Route path=":id" element={<SafetyPage />} />
          </Route>
          <Route path="timesheets">
            <Route index element={<TimesheetListPage />} />
            <Route path="new" element={<TimesheetFormPage />} />
            <Route path=":id" element={<TimesheetPage />} />
            <Route path=":id/edit" element={<TimesheetFormPage />} />
          </Route>
          <Route path="equipment">
            <Route index element={<EquipmentPage />} />
            <Route path="transfers">
              <Route index element={<EquipmentTransferListPage />} />
              <Route path="new" element={<EquipmentTransferFormPage />} />
              <Route path=":id" element={<EquipmentTransferPage />} />
              <Route path=":id/edit" element={<EquipmentTransferFormPage />} />
            </Route>
            <Route path="losses">
              <Route index element={<LossListPage />} />
              <Route path="new" element={<LossFormPage />} />
              <Route path=":id" element={<LossPage />} />
              <Route path=":id/edit" element={<LossFormPage />} />
            </Route>
            <Route path="rates">
              <Route index element={<RentalRateListPage />} />
              <Route path="new" element={<RentalRateFormPage />} />
              <Route path=":id" element={<RentalRatePage />} />
              <Route path=":id/edit" element={<RentalRateFormPage />} />
            </Route>
          </Route>
          <Route path="payables">
            <Route index element={<PayableListPage />} />
            <Route path="new" element={<PayableFormPage />} />
            <Route path=":id" element={<PayablePage />} />
          </Route>
          <Route path="payments">
            <Route index element={<PaymentListPage />} />
            <Route path="new" element={<PaymentFormPage />} />
            <Route path=":id" element={<PaymentPage />} />
            <Route path=":id/edit" element={<PaymentFormPage />} />
          </Route>
          <Route path="billings">
            <Route index element={<BillingListPage />} />
            <Route path="aging" element={<AgingPage />} />
            <Route path="new" element={<BillingFormPage />} />
            <Route path=":id" element={<BillingPage />} />
            <Route path=":id/edit" element={<BillingFormPage />} />
          </Route>
          <Route path="guarantees" element={<GuaranteeListPage />} />
          <Route path="petty-cash">
            <Route index element={<VoucherListPage />} />
            <Route path="funds" element={<FundsPage />} />
            <Route path="new" element={<VoucherFormPage />} />
            <Route path=":id" element={<VoucherPage />} />
            <Route path=":id/edit" element={<VoucherFormPage />} />
          </Route>
          <Route path="opening-balances">
            <Route index element={<OpeningListPage />} />
            <Route path="new" element={<OpeningFormPage />} />
            <Route path=":id" element={<OpeningPage />} />
            <Route path=":id/edit" element={<OpeningFormPage />} />
          </Route>
          <Route path="budget-transfers">
            <Route index element={<BudgetTransferListPage />} />
            <Route path="new" element={<BudgetTransferFormPage />} />
            <Route path=":id" element={<BudgetTransferPage />} />
            <Route path=":id/edit" element={<BudgetTransferFormPage />} />
          </Route>
          <Route path="eac">
            <Route index element={<EacListPage />} />
            <Route path="new" element={<EacFormPage />} />
            <Route path=":id" element={<EacPage />} />
            <Route path=":id/edit" element={<EacFormPage />} />
          </Route>
          <Route path="closing">
            <Route index element={<PeriodListPage />} />
            <Route path="provisions/:id" element={<ProvisionPage />} />
            <Route path="reopens/:id" element={<ReopenPage />} />
            <Route path=":period" element={<PeriodPage />} />
          </Route>
          <Route path="bank-exports">
            <Route index element={<BankExportListPage />} />
            <Route path=":id" element={<BankExportPage />} />
          </Route>
          <Route path="gl">
            <Route index element={<BatchListPage />} />
            <Route path="accounts" element={<AccountsPage />} />
            <Route path=":id" element={<BatchPage />} />
          </Route>
          <Route path="reports">
            <Route index element={<ReportCatalogPage />} />
            <Route path=":code" element={<ReportViewPage />} />
          </Route>
          <Route path="control-exceptions" element={<ExceptionListPage />} />
          <Route path="audit-log" element={<AuditLogPage />} />
          <Route path="sod-rules" element={<SodPage />} />
          <Route path="access-reviews" element={<AccessReviewPage />} />
          <Route path="integrations" element={<IntegrationsPage />} />
          <Route path="settings">
            <Route index element={<Navigate to="users" replace />} />
            <Route path="users" element={<UserListPage />} />
            <Route path="users/new" element={<UserNewPage />} />
            <Route path="users/:id" element={<UserPage />} />
            <Route path="roles" element={<RolesPage />} />
            <Route path="approvers" element={<ApproversPage />} />
            <Route path="toa" element={<ToaListPage />} />
            <Route path="toa/:id" element={<ToaPage />} />
            <Route path="toa/:id/edit" element={<ToaEditPage />} />
            <Route path="parameters" element={<ParametersPage />} />
            <Route path="parameters/changes/:id" element={<ParameterChangePage />} />
          </Route>
          <Route path="*" element={<Empty>ไม่พบหน้านี้</Empty>} />
        </Route>
      </Routes>
    </MeContext>
  )
}
