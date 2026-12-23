import 'package:material_ui/material_ui.dart';

import '../data/app_state.dart';
import '../data/draft.dart';
import '../data/models.dart';
import '../data/sync.dart';
import 'approval_panel.dart';
import 'draft_page.dart';
import 'format.dart';
import 'photos.dart';
import 'theme.dart';
import 'widgets.dart';

class ReportsTab extends StatelessWidget {
  const ReportsTab({super.key});

  @override
  Widget build(BuildContext context) {
    final app = AppScope.of(context);
    if (!app.me!.can('timeline', 'READ')) return const EmptyText('บทบาทของคุณไม่มีสิทธิ์ดูรายงานประจำวัน');
    final drafts = app.phase == Phase.active ? app.store.drafts().reversed.toList() : const <Draft>[];
    return LoadedView(
      // คิวส่งสำเร็จหนึ่งฉบับ รายการบนเซิร์ฟเวอร์ก็เปลี่ยน
      key: ValueKey(drafts.length),
      load: app.reports,
      builder: (context, reports, reload) {
        final local = {for (final d in drafts) d.id};
        final others = reports.where((r) => !local.contains(r.id)).toList();
        return [
          if (drafts.isNotEmpty) ...[
            Panel(title: 'อยู่ในเครื่องนี้', divided: true, children: [for (final d in drafts) _DraftRow(d)]),
            const SizedBox(height: 16),
          ],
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

class _DraftRow extends StatelessWidget {
  const _DraftRow(this.draft);
  final Draft draft;

  @override
  Widget build(BuildContext context) {
    final app = AppScope.read(context);
    final d = draft;
    final sending = app.sync.activeDraft == d.id;
    final (label, tone) = switch (d.state) {
      _ when sending => ('กำลังส่ง', Tone.warn),
      DraftState.queued => ('รอส่ง', Tone.warn),
      DraftState.editing when d.problem != null => ('ต้องแก้ไข', Tone.bad),
      DraftState.editing => ('กำลังเขียน', Tone.plain),
    };
    return InkWell(
      onTap: sending
          ? null
          : () async {
              if (d.state == DraftState.queued) {
                if (!await confirm(context, title: 'รายงานนี้รอส่งอยู่', detail: 'ถ้าแก้ไข ต้องกดส่งอีกครั้ง', action: 'แก้ไข')) return;
                final fresh = app.store.draft(d.id);
                if (!context.mounted) return;
                if (fresh == null || !app.reopenDraft(fresh)) {
                  ScaffoldMessenger.of(context).showSnackBar(const SnackBar(content: Text('รายงานนี้ส่งขึ้นระบบแล้วหรือกำลังส่งอยู่')));
                  return;
                }
              }
              if (context.mounted) await Navigator.push(context, MaterialPageRoute<void>(builder: (_) => DraftPage(draftId: d.id)));
            },
      child: Padding(
        padding: const EdgeInsets.fromLTRB(16, 12, 16, 12),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Expanded(
                  child: Text(formatDate(d.reportDate), style: const TextStyle(fontWeight: FontWeight.w600)),
                ),
                Tag(label, tone: tone),
              ],
            ),
            Text(d.projectName),
            Text('${d.entries.length} งาน · ${app.store.photos(d.id, withBytes: false).length} รูป', style: Theme.of(context).textTheme.bodySmall),
            if (d.problem != null)
              Padding(
                padding: const EdgeInsets.only(top: 4),
                child: Text(d.problem!, style: TextStyle(color: Tones.of(context).bad)),
              ),
          ],
        ),
      ),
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
            for (final p in r.photos)
              Padding(
                key: ValueKey(p.id),
                padding: const EdgeInsets.only(bottom: 16),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    AspectRatio(
                      aspectRatio: 4 / 3,
                      child: SitePhoto(reportId: r.id, photoId: p.id, label: names[p.taskId] ?? 'ภาพรวมหน้างาน'),
                    ),
                    const SizedBox(height: 6),
                    Text(names[p.taskId] ?? 'ภาพรวมหน้างาน'),
                    Text(
                      [formatDateTime(p.deviceCapturedAt), if (p.latitude != null) 'พิกัด ${p.latitude!.toStringAsFixed(5)}, ${p.longitude!.toStringAsFixed(5)}'].join(' · '),
                      style: small,
                    ),
                    Wrap(
                      spacing: 8,
                      children: syncTags(delayedSync: p.delayedSync, clockSuspect: p.clockSuspect),
                    ),
                  ],
                ),
              ),
            if (r.route != null) ApprovalPanel(route: r.route!, onDecided: reload),
          ];
        },
      ),
    );
  }
}
