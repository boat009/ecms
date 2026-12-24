import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../data/app_state.dart';
import '../data/draft.dart';
import '../data/models.dart';
import 'doc_form.dart';
import 'format.dart';
import 'local_doc_row.dart';
import 'widgets.dart';

const _risks = <String, (String, Tone)>{'HIGH': ('เสี่ยงสูง', Tone.bad), 'MEDIUM': ('เสี่ยงปานกลาง', Tone.warn), 'LOW': ('เสี่ยงต่ำ', Tone.plain)};

Widget _riskTag(String level) {
  final (label, tone) = _risks[level] ?? (level, Tone.plain);
  return Tag(label, tone: tone);
}

class SafetyTab extends StatelessWidget {
  const SafetyTab({super.key});

  @override
  Widget build(BuildContext context) {
    final canCreate = AppScope.of(context).me?.can('safety', 'CREATE') ?? false;
    return DocListTab<SafetyDraft, SafetySummary>(
      load: (app) => app.safetyReports(),
      idOf: (s) => s.id,
      page: (s) => SafetyPage(id: s.id),
      empty: canCreate ? 'ยังไม่มีจุดเสี่ยง กดบันทึกจุดเสี่ยงเมื่อพบ' : 'ยังไม่มีจุดเสี่ยงในโครงการของคุณ',
      newLabel: 'บันทึกจุดเสี่ยง',
      create: canCreate ? (app) async => SafetyFormPage(draftId: (await app.newSafety()).id) : null,
      localRow: (d) => LocalDocRow(
        doc: d,
        title: d.finding.trim().isEmpty ? 'จุดเสี่ยงที่ยังไม่ได้ใส่รายละเอียด' : d.finding,
        lines: [if (d.location.isNotEmpty) d.location, if (d.posted) 'รายงานขึ้นระบบแล้ว เหลือส่งรูป'],
        count: formatDate(d.reportDate),
        page: (_) => SafetyFormPage(draftId: d.id),
      ),
      row: (s) => DocRow(
        title: s.finding,
        tag: s.status == 'OPEN' ? _riskTag(s.riskLevel) : StatusTag(s.status),
        detail: s.location,
        small: '${s.docNo} · ${s.projectName} · ${formatDate(s.reportDate)} · ${s.photoCount} รูป',
      ),
    );
  }
}

class SafetyFormPage extends StatefulWidget {
  const SafetyFormPage({required this.draftId, super.key});
  final String draftId;

  @override
  State<SafetyFormPage> createState() => _SafetyFormPageState();
}

class _SafetyFormPageState extends DocFormState<SafetyFormPage, SafetyDraft> {
  @override
  String get docId => widget.draftId;
  @override
  String get title => 'บันทึกจุดเสี่ยง';
  @override
  String get sendLabel => 'ส่งรายงาน';
  @override
  String get sentMessage => 'กำลังส่งรายงานจุดเสี่ยง';
  @override
  List<String> problems() => doc.problems();

  @override
  void initState() {
    super.initState();
    if (doc.projectId == null) unawaited(preselectProject(_setProject));
  }

  void _setProject(SiteProject p) => doc
    ..projectId = p.id
    ..projectName = p.name;

  Future<void> _pickProject() async {
    final p = await pickProject();
    if (p == null) return;
    _setProject(p);
    save();
  }

  @override
  List<Widget> fields(BuildContext context) => [
    heading('ระดับความเสี่ยง'),
    choices([for (final MapEntry(:key, :value) in _risks.entries) (key, value.$1)], doc.riskLevel, (v) => doc.riskLevel = v),
    if (doc.riskLevel == 'HIGH') ...[const Note('ระบบจะแจ้ง PM ทันทีที่ส่ง'), const SizedBox(height: 16)],
    text('สิ่งที่พบ', doc.finding, (v) => doc.finding = v, lines: 3),
    text('จุดที่พบ', doc.location, (v) => doc.location = v),
    heading('รูปถ่าย'),
    photos('จุดเสี่ยง'),
    const SizedBox(height: 20),
    text('การแก้ไขที่ทำแล้ว (ถ้ามี)', doc.actionTaken, (v) => doc.actionTaken = v, lines: 2),
    picker('โครงการ', doc.projectId == null ? null : doc.projectName, _pickProject),
    date('วันที่พบ', doc.reportDate, (v) => doc.reportDate = v),
    Text('ส่งแล้วแก้เนื้อหาไม่ได้', style: Theme.of(context).textTheme.bodySmall),
  ];
}

class SafetyPage extends StatelessWidget {
  const SafetyPage({required this.id, super.key});
  final String id;

  @override
  Widget build(BuildContext context) {
    final app = AppScope.read(context);
    final path = '${SafetyDraft.api}/$id';
    return Scaffold(
      appBar: AppBar(title: const Text('จุดเสี่ยง')),
      body: LoadedView(
        load: () => app.load(path, (j) => SafetyReport.fromJson(j as Json)),
        builder: (context, s, reload) => [
          DocHeader(title: s.finding, small: '${s.docNo} · ${formatDate(s.reportDate)}', tags: [_riskTag(s.riskLevel), StatusTag(s.status)]),
          Panel(
            children: [
              const SizedBox(height: 8),
              Fact('จุดที่พบ', s.location),
              Fact('โครงการ', s.projectName),
              Fact('ผู้รายงาน', s.createdBy),
              Fact('การแก้ไข', s.actionTaken ?? 'ยังไม่ได้แก้ไข'),
              if (s.resolvedAt != null) Fact('ปิดโดย', '${s.resolvedBy ?? '-'} ${formatDateTime(s.resolvedAt!)}'),
              const SizedBox(height: 8),
            ],
          ),
          if (s.canResolve) ...[
            const SizedBox(height: 16),
            ActionPanel(
              label: 'การแก้ไขที่ทำเสร็จแล้ว',
              action: 'ปิดจุดเสี่ยง',
              done: 'ปิดจุดเสี่ยงแล้ว',
              onSubmit: (text) async {
                await app.api.post('$path/resolve', {'actionTaken': text});
                await reload();
              },
            ),
          ],
          ...evidencePhotos(context, path, s.photos, s.finding),
        ],
      ),
    );
  }
}
