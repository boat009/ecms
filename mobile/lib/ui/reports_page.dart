import 'package:material_ui/material_ui.dart';

import '../data/app_state.dart';
import '../data/draft.dart';
import '../data/models.dart';
import '../data/sync.dart';
import 'approval_panel.dart';
import 'draft_page.dart';
import 'format.dart';
import 'local_doc_row.dart';
import 'photos.dart';
import 'widgets.dart';

class ReportsTab extends StatelessWidget {
  const ReportsTab({super.key});

  @override
  Widget build(BuildContext context) {
    final app = AppScope.of(context);
    final drafts = app.phase == Phase.active ? app.store.drafts().reversed.toList() : const <Draft>[];
    return LoadedView(
      // คิวส่งสำเร็จหนึ่งฉบับ รายการบนเซิร์ฟเวอร์ก็เปลี่ยน
      key: ValueKey(drafts.length),
      load: app.reports,
      top: [
        if (drafts.isNotEmpty) ...[
          Panel(
            title: 'อยู่ในเครื่องนี้',
            divided: true,
            children: [
              for (final d in drafts)
                LocalDocRow(
                  doc: d,
                  title: formatDate(d.reportDate),
                  lines: [d.projectName],
                  count: '${d.entries.length} งาน',
                  page: (_) => DraftPage(draftId: d.id),
                ),
            ],
          ),
          const SizedBox(height: 16),
        ],
      ],
      builder: (context, reports, reload) {
        final local = {for (final d in drafts) d.id};
        final others = reports.where((r) => !local.contains(r.id)).toList();
        return [
          if (others.isEmpty && drafts.isEmpty) EmptyText(app.me!.canReport ? 'ยังไม่มีรายงาน เปิดโครงการแล้วกดเขียนรายงานประจำวัน' : 'ยังไม่มีรายงานใน 30 วันล่าสุด'),
          if (others.isNotEmpty)
            Panel(
              title: 'บนระบบ',
              divided: true,
              children: [
                for (final r in others)
                  InkWell(
                    onTap: () async {
                      await Navigator.push(context, MaterialPageRoute<void>(builder: (_) => ReportPage(reportId: r.id)));
                      await reload();
                    },
                    child: Padding(
                      padding: const EdgeInsets.fromLTRB(16, 12, 16, 12),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Row(
                            children: [
                              Expanded(
                                child: Text(formatDate(r.reportDate), style: const TextStyle(fontWeight: FontWeight.w600)),
                              ),
                              StatusTag(r.status),
                            ],
                          ),
                          Text(r.projectName),
                          Text('${r.docNo} · ${r.createdBy} · ${r.taskCount} งาน · ${r.photoCount} รูป', style: Theme.of(context).textTheme.bodySmall),
                        ],
                      ),
                    ),
                  ),
              ],
            ),
        ];
      },
    );
  }
}

class ReportPage extends StatelessWidget {
  const ReportPage({required this.reportId, super.key});
  final String reportId;

  @override
  Widget build(BuildContext context) {
    final app = AppScope.read(context);
    return Scaffold(
      appBar: AppBar(title: const Text('รายงานประจำวัน')),
      body: LoadedView(
        load: () => app.load('${SyncEngine.reportsPath}/$reportId', (j) => Report.fromJson(j as Json)),
        builder: (context, r, reload) {
          final names = {for (final e in r.entries) e.taskId: e.name};
          final small = Theme.of(context).textTheme.bodySmall;
          return [
            Text(r.projectName, style: Theme.of(context).textTheme.headlineSmall),
            Text('${formatDate(r.reportDate)} · ${r.docNo}', style: small),
            const SizedBox(height: 8),
            Wrap(
              spacing: 8,
              runSpacing: 6,
              children: [
                StatusTag(r.status),
                ...syncTags(delayedSync: r.delayedSync, clockSuspect: r.clockSuspect),
              ],
            ),
            if (r.canEdit) ...[
              const SizedBox(height: 14),
              FilledButton(
                onPressed: () async {
                  final d = app.editReport(r);
                  await Navigator.push(context, MaterialPageRoute<void>(builder: (_) => DraftPage(draftId: d.id)));
                  if (context.mounted) await reload();
                },
                child: const Text('แก้ไขรายงาน'),
              ),
            ],
            const SizedBox(height: 16),
            Panel(
              children: [
                const SizedBox(height: 8),
                Fact('ผู้รายงาน', r.createdBy),
                Fact('สภาพอากาศ', r.weather ?? '-'),
                Fact('แรงงาน', r.manpower == null ? '-' : '${r.manpower} คน'),
                Fact('ปัญหา', r.obstacles ?? '-'),
                Fact('บันทึก', r.note ?? '-'),
                Fact('ขึ้นระบบ', formatDateTime(r.serverSyncedAt)),
                const SizedBox(height: 8),
              ],
            ),
            if (r.entries.isNotEmpty) ...[
              const SizedBox(height: 16),
              Panel(
                title: 'ความคืบหน้า',
                divided: true,
                children: [
                  for (final e in r.entries)
                    Padding(
                      padding: const EdgeInsets.fromLTRB(16, 10, 16, 12),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(e.name, style: const TextStyle(fontWeight: FontWeight.w600)),
                          Text('${e.wbsCode} · ${r.photos.where((p) => p.taskId == e.taskId).length} รูป', style: small),
                          Row(
                            children: [
                              Text('${e.previousPct.text}% เป็น '),
                              Text('${e.newPct.text}%', style: const TextStyle(fontWeight: FontWeight.w600)),
                              if (e.newPct < e.previousPct)
                                const Padding(
                                  padding: EdgeInsets.only(left: 8),
                                  child: Tag('ลดลง', tone: Tone.bad),
                                ),
                            ],
                          ),
                          if (e.reason != null) Text('เหตุผล: ${e.reason}'),
                        ],
                      ),
                    ),
                ],
              ),
            ],
            const SizedBox(height: 20),
            Text('รูปถ่าย ${r.photos.length} รูป', style: Theme.of(context).textTheme.titleMedium),
            const SizedBox(height: 8),
            for (final p in r.photos) EvidencePhotoView(key: ValueKey(p.id), docPath: '${SyncEngine.reportsPath}/${r.id}', photo: p, label: names[p.taskId] ?? 'ภาพรวมหน้างาน'),
            if (r.route != null) ApprovalPanel(route: r.route!, onDecided: reload),
          ];
        },
      ),
    );
  }
}
