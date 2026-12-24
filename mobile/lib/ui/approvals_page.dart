import 'package:material_ui/material_ui.dart';

import '../data/app_state.dart';
import '../data/models.dart';
import 'approval_panel.dart';
import 'format.dart';
import 'inspection_pages.dart';
import 'reports_page.dart';
import 'timesheet_pages.dart';
import 'widgets.dart';

/// เอกสารที่แอปแสดงรายละเอียดได้ ชนิดอื่นต้องเปิดบนเว็บ เพราะไม่ควรอนุมัติโดยไม่เห็นเนื้อหา
Widget? _detailPage(InboxItem i) => switch (i.docType) {
  'DAILY_REPORT' => ReportPage(reportId: i.docId),
  'SITE_PR' => RequisitionPage(id: i.docId),
  'INSPECTION' => InspectionPage(id: i.docId),
  'TIMESHEET' => TimesheetPage(id: i.docId),
  _ => null,
};

class ApprovalsTab extends StatelessWidget {
  const ApprovalsTab({super.key});

  @override
  Widget build(BuildContext context) {
    final app = AppScope.read(context);
    final small = Theme.of(context).textTheme.bodySmall;
    return LoadedView(
      load: () => app.load('/api/v1/approvals', (j) => listOf(j, InboxItem.fromJson)),
      builder: (context, items, reload) => [
        if (items.isEmpty) const EmptyText('ไม่มีเอกสารรอคุณอนุมัติ'),
        if (items.isNotEmpty)
          Panel(
            divided: true,
            children: [
              for (final i in items)
                InkWell(
                  onTap: _detailPage(i) == null
                      ? null
                      : () async {
                          await Navigator.push(context, MaterialPageRoute<void>(builder: (_) => _detailPage(i)!));
                          await reload();
                        },
                  child: Padding(
                    padding: const EdgeInsets.fromLTRB(16, 12, 16, 12),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(i.title, style: const TextStyle(fontWeight: FontWeight.w600)),
                        Text(i.project ?? 'สำนักงานใหญ่'),
                        Text([i.docNo, i.requester, if (i.onBehalfOf != null) 'อนุมัติแทน ${i.onBehalfOf}'].join(' · '), style: small),
                        Text(
                          ['รอตั้งแต่ ${formatDateTime(i.waitingFrom)}', if (i.amount != null && double.parse(i.amount!) != 0) '${formatBaht(i.amount!)} บาท'].join(' · '),
                          style: small,
                        ),
                        if (i.tags.isNotEmpty)
                          Padding(
                            padding: const EdgeInsets.only(top: 6),
                            child: Wrap(spacing: 8, runSpacing: 4, children: flagTags(i.tags)),
                          ),
                        if (_detailPage(i) == null) const Padding(padding: EdgeInsets.only(top: 6), child: Tag('อนุมัติบนเว็บ')),
                      ],
                    ),
                  ),
                ),
            ],
          ),
      ],
    );
  }
}

class RequisitionPage extends StatelessWidget {
  const RequisitionPage({required this.id, super.key});
  final String id;

  @override
  Widget build(BuildContext context) {
    final app = AppScope.read(context);
    return Scaffold(
      appBar: AppBar(title: const Text('ใบขอซื้อหน้างาน')),
      body: LoadedView(
        load: () => app.load('/api/v1/purchase-requisitions/$id', (j) => Requisition.fromJson(j as Json)),
        builder: (context, r, reload) => [
          Text(r.purpose, style: Theme.of(context).textTheme.headlineSmall),
          Text(r.docNo, style: Theme.of(context).textTheme.bodySmall),
          const SizedBox(height: 8),
          Wrap(spacing: 8, runSpacing: 6, children: [StatusTag(r.status), ...flagTags(r.route?.tags ?? const [])]),
          const SizedBox(height: 16),
          Panel(
            children: [
              const SizedBox(height: 8),
              Fact('โครงการ', r.projectCode),
              Fact('WBS', '${r.wbsCode} ${r.wbsName}'),
              Fact('ต้องการใช้', formatDate(r.neededBy)),
              Fact('ผู้ขอ', r.createdBy),
              if (r.total != null) Fact('รวม ไม่รวม VAT', '${formatBaht(r.total!)} บาท'),
              const SizedBox(height: 8),
            ],
          ),
          const SizedBox(height: 16),
          Panel(
            title: 'รายการ',
            divided: true,
            children: [
              for (final l in r.lines)
                Padding(
                  padding: const EdgeInsets.fromLTRB(16, 10, 16, 12),
                  child: Row(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text(l.itemName),
                            Text(l.itemCode, style: Theme.of(context).textTheme.bodySmall),
                          ],
                        ),
                      ),
                      const SizedBox(width: 12),
                      Column(
                        crossAxisAlignment: CrossAxisAlignment.end,
                        children: [
                          Text('${formatQty(l.qty)} ${l.unit}', style: const TextStyle(fontWeight: FontWeight.w600)),
                          if (l.amount != null) Text('${formatBaht(l.amount!)} บาท', style: Theme.of(context).textTheme.bodySmall),
                        ],
                      ),
                    ],
                  ),
                ),
            ],
          ),
          const SizedBox(height: 16),
          if (r.route != null) ApprovalPanel(route: r.route!, onDecided: reload),
        ],
      ),
    );
  }
}
