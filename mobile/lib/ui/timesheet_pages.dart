import 'dart:async';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../data/api.dart';
import '../data/app_state.dart';
import '../data/draft.dart';
import '../data/models.dart';
import '../data/qty.dart';
import 'approval_panel.dart';
import 'doc_form.dart';
import 'format.dart';
import 'local_doc_row.dart';
import 'theme.dart';
import 'widgets.dart';

class TimesheetsTab extends StatelessWidget {
  const TimesheetsTab({super.key});

  @override
  Widget build(BuildContext context) {
    final canCreate = AppScope.of(context).me?.can('timesheet', 'CREATE') ?? false;
    return DocListTab<TimesheetDraft, TimesheetSummary>(
      load: (app) => app.timesheets(),
      idOf: (t) => t.id,
      page: (t) => TimesheetPage(id: t.id),
      empty: canCreate ? 'ยังไม่มีใบลงเวลา กดลงเวลาเพื่อเริ่ม' : 'ยังไม่มีใบลงเวลาในโครงการของคุณ',
      newLabel: 'ลงเวลา',
      create: canCreate ? (app) async => TimesheetFormPage(draftId: app.newTimesheet().id) : null,
      localRow: (d) => LocalDocRow(
        doc: d,
        title: formatDate(d.workDate),
        lines: [if (d.projectName.isNotEmpty) d.projectName],
        count: '${d.lines.length} รายการ · ${formatQty(d.totalHours.text)} ชั่วโมง',
        photos: false,
        page: (_) => TimesheetFormPage(draftId: d.id),
      ),
      row: (t) => DocRow(
        title: formatDate(t.workDate),
        tag: StatusTag(t.status),
        detail: t.projectName,
        small: '${t.docNo} · ${t.createdBy} · ${t.workers} คนหรือเครื่อง · ${formatQty(t.hours)} ชั่วโมง',
      ),
    );
  }
}

class TimesheetFormPage extends StatefulWidget {
  const TimesheetFormPage({required this.draftId, super.key});
  final String draftId;

  @override
  State<TimesheetFormPage> createState() => _TimesheetFormPageState();
}

class _TimesheetFormPageState extends DocFormState<TimesheetFormPage, TimesheetDraft> {
  @override
  String get docId => widget.draftId;
  @override
  String get title => 'ลงเวลา';
  @override
  String get sendLabel => 'ส่งให้ PM อนุมัติ';
  @override
  String get sentMessage => 'กำลังส่งใบลงเวลาให้ PM';
  @override
  List<String> problems() => doc.problems();

  @override
  void initState() {
    super.initState();
    if (doc.projectId == null) unawaited(preselectProject(_setProject));
  }

  void _setProject(SiteProject p) => doc
    ..projectId = p.id
    ..projectName = p.name
    ..lines = []; // WBS เป็นของโครงการเดิม

  Future<void> _pickProject() async {
    final p = await pickProject();
    if (p == null || p.id == doc.projectId || !mounted) return;
    if (doc.lines.isNotEmpty && !await confirm(context, title: 'เปลี่ยนโครงการ', detail: 'รายชื่อและชั่วโมงที่ใส่ไว้จะถูกลบ', action: 'เปลี่ยน')) return;
    _setProject(p);
    save();
  }

  Future<void> _addWbs() async {
    final w = await pick('เลือก WBS', () => app.wbs(doc.projectId!), (w) => (title: w.name, detail: w.code));
    if (w != null) await _addWorkers(w.id, '${w.code} ${w.name}');
  }

  Future<void> _addWorkers(String wbsId, String wbsName) async {
    if (!mounted) return;
    final used = {
      for (final l in doc.lines)
        if (l.wbsId == wbsId) l.workerId,
    };
    final chosen = await showOptions(
      context,
      title: 'เลือกคนหรือเครื่องจักร',
      many: true,
      load: () async {
        final all = await app.workers();
        return Loaded(all.value.where((w) => !used.contains(w.id)).toList(), fetchedAt: all.fetchedAt);
      },
      describe: (w) => (title: w.name, detail: '${w.employeeId} · ${w.isMachine ? 'เครื่องจักร' : 'แรงงาน'}'),
    );
    if (chosen == null) return;
    doc.lines.addAll([for (final w in chosen) TimesheetDraftLine(workerId: w.id, workerName: w.name, wbsId: wbsId, wbsName: wbsName, hours: Qty.parse('8'))]);
    save();
  }

  @override
  List<Widget> fields(BuildContext context) {
    final groups = <String, List<TimesheetDraftLine>>{};
    for (final l in doc.lines) {
      (groups[l.wbsId] ??= []).add(l);
    }
    return [
      picker('โครงการ', doc.projectId == null ? null : doc.projectName, doc.onServer ? null : _pickProject),
      date('วันที่ทำงาน', doc.workDate, (v) => doc.workDate = v),
      heading('ชั่วโมงทำงานแยกตาม WBS'),
      for (final MapEntry(key: wbsId, value: lines) in groups.entries) ...[
        Panel(
          title: lines.first.wbsName,
          divided: true,
          children: [
            for (final l in lines)
              _HoursRow(
                key: ValueKey('$wbsId ${l.workerId}'),
                line: l,
                onChanged: save,
                onRemove: () {
                  doc.lines.remove(l);
                  save();
                },
              ),
            TextButton(onPressed: () => _addWorkers(wbsId, lines.first.wbsName), child: const Text('เพิ่มคนหรือเครื่องจักร')),
          ],
        ),
        const SizedBox(height: 12),
      ],
      OutlinedButton(onPressed: doc.projectId == null ? null : _addWbs, child: Text(groups.isEmpty ? 'เลือก WBS' : 'เพิ่ม WBS')),
      if (groups.isNotEmpty)
        Padding(
          padding: const EdgeInsets.only(top: 12),
          child: Text('รวม ${formatQty(doc.totalHours.text)} ชั่วโมง', style: const TextStyle(fontWeight: FontWeight.w600)),
        ),
      const SizedBox(height: 20),
      text('หมายเหตุ', doc.note, (v) => doc.note = v, lines: 2),
    ];
  }
}

class _HoursRow extends StatefulWidget {
  const _HoursRow({required this.line, required this.onChanged, required this.onRemove, super.key});
  final TimesheetDraftLine line;
  final VoidCallback onChanged;
  final VoidCallback onRemove;

  @override
  State<_HoursRow> createState() => _HoursRowState();
}

class _HoursRowState extends State<_HoursRow> {
  late final _hours = TextEditingController(text: _shown);

  String get _shown => widget.line.hours.units == 0 ? '' : widget.line.hours.text;

  @override
  void dispose() {
    _hours.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.fromLTRB(16, 8, 4, 8),
    child: Row(
      children: [
        Expanded(child: Text(widget.line.workerName)),
        const SizedBox(width: 8),
        SizedBox(
          width: 104,
          child: TextField(
            controller: _hours,
            textAlign: TextAlign.end,
            style: const TextStyle(fontSize: 18, fontWeight: FontWeight.w600),
            keyboardType: const TextInputType.numberWithOptions(decimal: true),
            // รับเฉพาะรูปแบบที่บันทึกได้ จอจึงไม่แสดงเลขที่ไม่ได้ส่ง
            inputFormatters: [TextInputFormatter.withFunction((old, now) => RegExp(r'^(\d{1,2}(\.\d{0,2})?)?$').hasMatch(now.text) ? now : old)],
            decoration: const InputDecoration(suffixText: 'ชม.', isDense: true, semanticCounterText: 'ชั่วโมงทำงาน'),
            onChanged: (v) {
              widget.line.hours = Qty.tryParse(v) ?? const Qty(0);
              widget.onChanged();
            },
            onTapOutside: (_) => FocusScope.of(context).unfocus(),
          ),
        ),
        IconButton(tooltip: 'เอา ${widget.line.workerName} ออก', onPressed: widget.onRemove, icon: const Icon(Icons.close)),
      ],
    ),
  );
}

class TimesheetPage extends StatelessWidget {
  const TimesheetPage({required this.id, super.key});
  final String id;

  Future<void> _cancel(BuildContext context, AppState app, Timesheet t, Future<void> Function() reload) async {
    if (!await confirm(context, title: 'ยกเลิกใบลงเวลานี้', detail: 'ยกเลิกแล้วแก้หรือส่งอีกไม่ได้', action: 'ยกเลิกใบนี้') || !context.mounted) return;
    final messenger = ScaffoldMessenger.of(context);
    try {
      await app.api.post('${TimesheetDraft.api}/$id/cancel', {'version': t.version});
      await reload();
    } on AppException catch (e) {
      messenger.showSnackBar(SnackBar(content: Text(errorText(e))));
    }
  }

  @override
  Widget build(BuildContext context) {
    final app = AppScope.read(context);
    return Scaffold(
      appBar: AppBar(title: const Text('ใบลงเวลา')),
      body: LoadedView(
        load: () => app.load('${TimesheetDraft.api}/$id', (j) => Timesheet.fromJson(j as Json)),
        builder: (context, t, reload) {
          final groups = <String, List<TimesheetLine>>{};
          for (final l in t.lines) {
            (groups[l.wbsId] ??= []).add(l);
          }
          return [
            DocHeader(title: formatDate(t.workDate), small: '${t.docNo} · ${t.projectName}', tags: [StatusTag(t.status)]),
            if (t.canEdit) ...[
              FilledButton(
                onPressed: () async {
                  final d = app.editTimesheet(t);
                  await Navigator.push(context, MaterialPageRoute<void>(builder: (_) => TimesheetFormPage(draftId: d.id)));
                  if (context.mounted) await reload();
                },
                child: const Text('แก้ไขใบลงเวลา'),
              ),
              const SizedBox(height: 8),
              OutlinedButton(
                style: OutlinedButton.styleFrom(foregroundColor: Tones.of(context).bad),
                onPressed: () => _cancel(context, app, t, reload),
                child: const Text('ยกเลิกใบนี้'),
              ),
              const SizedBox(height: 16),
            ],
            Panel(
              children: [
                const SizedBox(height: 8),
                Fact('ผู้บันทึก', t.createdBy),
                Fact('รวม', '${formatQty(t.hours)} ชั่วโมง'),
                if (t.cost != null) Fact('ต้นทุน', '${formatBaht(t.cost!)} บาท'),
                if (t.note.isNotEmpty) Fact('หมายเหตุ', t.note),
                const SizedBox(height: 8),
              ],
            ),
            for (final lines in groups.values) ...[
              const SizedBox(height: 16),
              Panel(
                title: '${lines.first.wbsCode} ${lines.first.wbsName}',
                divided: true,
                children: [
                  for (final l in lines)
                    Padding(
                      padding: const EdgeInsets.fromLTRB(16, 10, 16, 12),
                      child: Row(
                        children: [
                          Expanded(child: Text('${l.workerName}\n${l.employeeId}')),
                          Text('${formatQty(l.hours)} ชม.', style: const TextStyle(fontWeight: FontWeight.w600)),
                        ],
                      ),
                    ),
                ],
              ),
            ],
            const SizedBox(height: 16),
            if (t.route != null) ApprovalPanel(route: t.route!, onDecided: reload),
          ];
        },
      ),
    );
  }
}
