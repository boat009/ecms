import 'package:material_ui/material_ui.dart';

import '../data/app_state.dart';
import '../data/draft.dart';
import '../data/models.dart';
import 'approval_panel.dart';
import 'doc_form.dart';
import 'format.dart';
import 'local_doc_row.dart';
import 'widgets.dart';

const _purposes = {
  InspectionDraft.subconWork: 'งานผู้รับเหมาช่วง',
  InspectionDraft.materialSpec: 'วัสดุตรงสเปก',
  'CONSUMABLE_RETURN': 'สภาพวัสดุก่อนคืนคลัง',
  'EQUIPMENT_RETURN': 'สภาพอุปกรณ์ก่อนส่งคืน',
};

class InspectionsTab extends StatelessWidget {
  const InspectionsTab({super.key});

  @override
  Widget build(BuildContext context) {
    final canCreate = AppScope.of(context).me?.can('inspection', 'CREATE') ?? false;
    return DocListTab<InspectionDraft, InspectionSummary>(
      load: (app) => app.inspections(),
      idOf: (i) => i.id,
      page: (i) => InspectionPage(id: i.id),
      empty: canCreate ? 'ยังไม่มีผลตรวจ กดบันทึกผลตรวจเพื่อเริ่ม' : 'ยังไม่มีผลตรวจในโครงการของคุณ',
      newLabel: 'บันทึกผลตรวจ',
      create: canCreate ? (app) async => InspectionFormPage(draftId: app.newInspection().id) : null,
      localRow: (d) => LocalDocRow(
        doc: d,
        title: d.description.trim().isEmpty ? 'ผลตรวจที่ยังไม่ได้ใส่ชื่องาน' : d.description,
        lines: [if (d.projectName.isNotEmpty) d.projectName],
        count: _purposes[d.purpose]!,
        page: (_) => InspectionFormPage(draftId: d.id),
      ),
      row: (i) => DocRow(
        title: i.description,
        tag: StatusTag(i.status),
        detail: i.vendorName ?? i.projectName,
        small: [i.docNo, _purposes[i.purpose] ?? i.purpose, if (i.inspectedAt != null) formatDateTime(i.inspectedAt!)].join(' · '),
      ),
    );
  }
}

class InspectionFormPage extends StatefulWidget {
  const InspectionFormPage({required this.draftId, super.key});
  final String draftId;

  @override
  State<InspectionFormPage> createState() => _InspectionFormPageState();
}

class _InspectionFormPageState extends DocFormState<InspectionFormPage, InspectionDraft> {
  @override
  String get docId => widget.draftId;
  @override
  String get title => 'บันทึกผลตรวจ';
  @override
  String get sendLabel => 'ส่งให้ PM อนุมัติ';
  @override
  String get sentMessage => 'กำลังส่งผลตรวจให้ PM';
  @override
  List<String> problems() => doc.problems();

  Future<void> _pickContract() async {
    final c = await pick('เลือกสัญญา', () async {
      final all = await app.contracts();
      // ใบที่ขึ้นระบบแล้วเปลี่ยนโครงการไม่ได้
      return Loaded(doc.onServer ? all.value.where((c) => c.projectId == doc.projectId).toList() : all.value, fetchedAt: all.fetchedAt);
    }, (c) => (title: c.vendorName, detail: '${c.docNo} · ${c.projectCode}\n${c.scope}${c.openNcr ? '\nมี NCR ที่ยังไม่ปิด' : ''}'));
    if (c == null) return;
    doc
      ..contractId = c.id
      ..contractName = '${c.docNo} ${c.vendorName}'
      ..projectId = c.projectId
      ..projectName = c.projectCode;
    save();
  }

  Future<void> _pickProject() async {
    final p = await pickProject();
    if (p == null || p.id == doc.projectId) return;
    _setProject(p);
    save();
  }

  void _setProject(SiteProject p) => doc
    ..projectId = p.id
    ..projectName = p.name
    ..wbsId = null
    ..wbsName = '';

  Future<void> _pickWbs() async {
    final w = await pick('เลือก WBS', () => app.wbs(doc.projectId!), (w) => (title: w.name, detail: w.code));
    if (w == null) return;
    doc
      ..wbsId = w.id
      ..wbsName = '${w.code} ${w.name}';
    save();
  }

  void _setPurpose(String purpose) {
    if (purpose == doc.purpose) return;
    doc
      ..purpose = purpose
      ..projectId = null
      ..projectName = ''
      ..contractId = null
      ..contractName = ''
      ..wbsId = null
      ..wbsName = '';
    if (purpose == InspectionDraft.materialSpec) preselectProject(_setProject);
  }

  @override
  List<Widget> fields(BuildContext context) => [
    choices(
      [
        for (final p in const [InspectionDraft.subconWork, InspectionDraft.materialSpec]) (p, _purposes[p]!),
      ],
      doc.purpose,
      doc.onServer ? null : _setPurpose,
    ),
    if (doc.purpose == InspectionDraft.subconWork)
      picker('สัญญาผู้รับเหมาช่วง', doc.contractId == null ? null : doc.contractName, _pickContract)
    else ...[
      picker('โครงการ', doc.projectId == null ? null : doc.projectName, doc.onServer ? null : _pickProject),
      picker('WBS', doc.wbsId == null ? null : doc.wbsName, doc.projectId == null ? null : _pickWbs),
    ],
    text('งานหรือวัสดุที่ตรวจ', doc.description, (v) => doc.description = v, lines: 2),
    heading('ผลตรวจ'),
    choices(const [('PASSED', 'ผ่าน'), ('FAILED', 'ไม่ผ่าน')], doc.result, (v) => doc.result = v),
    if (doc.failed) ...[const Note('เมื่อ PM อนุมัติผลนี้ ระบบจะเปิด NCR'), const SizedBox(height: 16)],
    text(doc.failed ? 'สิ่งที่ต้องแก้ไข' : 'บันทึก (ถ้ามี)', doc.note, (v) => doc.note = v, lines: 3),
    heading('รูปถ่าย'),
    photos(doc.description.trim().isEmpty ? 'ตรวจคุณภาพ' : doc.description.trim()),
  ];
}

class InspectionPage extends StatelessWidget {
  const InspectionPage({required this.id, super.key});
  final String id;

  @override
  Widget build(BuildContext context) {
    final app = AppScope.read(context);
    final path = '${InspectionDraft.api}/$id';
    return Scaffold(
      appBar: AppBar(title: const Text('ผลตรวจคุณภาพ')),
      body: LoadedView(
        load: () => app.load(path, (j) => Inspection.fromJson(j as Json)),
        builder: (context, i, reload) => [
          DocHeader(title: i.description, small: [i.docNo, _purposes[i.purpose] ?? i.purpose].join(' · '), tags: [StatusTag(i.status)]),
          if (i.actions.contains('EDIT')) ...[
            FilledButton(
              onPressed: () async {
                final d = app.editInspection(i);
                await Navigator.push(context, MaterialPageRoute<void>(builder: (_) => InspectionFormPage(draftId: d.id)));
                if (context.mounted) await reload();
              },
              child: const Text('แก้ไขผลตรวจ'),
            ),
            const SizedBox(height: 16),
          ],
          Panel(
            children: [
              const SizedBox(height: 8),
              Fact('ผลตรวจ', switch (i.result) {
                'PASSED' => 'ผ่าน',
                'FAILED' => 'ไม่ผ่าน',
                _ => 'ยังไม่ตรวจ',
              }),
              Fact('โครงการ', i.projectName),
              if (i.contractDocNo != null) Fact('สัญญา', '${i.contractDocNo} ${i.vendorName ?? ''}'),
              if (i.wbsCode != null) Fact('WBS', i.wbsCode!),
              Fact('ผู้ตรวจ', i.inspectedBy ?? '-'),
              if (i.inspectedAt != null) Fact('เวลาตรวจ', formatDateTime(i.inspectedAt!)),
              if (i.note.isNotEmpty) Fact('บันทึก', i.note),
              const SizedBox(height: 8),
            ],
          ),
          if (i.ncr case final ncr?) ...[
            const SizedBox(height: 16),
            Panel(
              title: 'NCR',
              children: [
                Fact('ต้องแก้ไข', ncr.description),
                Fact('เปิดเมื่อ', formatDateTime(ncr.openedAt)),
                if (ncr.closedAt != null) ...[Fact('แก้ไขแล้ว', ncr.correctiveAction ?? '-'), Fact('ปิดโดย', '${ncr.closedBy ?? '-'} ${formatDateTime(ncr.closedAt!)}')],
                if (i.actions.contains('CLOSE_NCR'))
                  Padding(
                    padding: const EdgeInsets.fromLTRB(16, 12, 16, 8),
                    child: ActionPanel(
                      label: 'การแก้ไขที่ตรวจแล้ว',
                      action: 'ปิด NCR',
                      done: 'ปิด NCR แล้ว',
                      onSubmit: (text) async {
                        await app.api.post('$path/close-ncr', {'correctiveAction': text, 'version': i.version});
                        await reload();
                      },
                    ),
                  ),
                const SizedBox(height: 8),
              ],
            ),
          ],
          ...evidencePhotos(context, path, i.photos, i.description),
          const SizedBox(height: 8),
          if (i.route != null) ApprovalPanel(route: i.route!, onDecided: reload),
        ],
      ),
    );
  }
}
