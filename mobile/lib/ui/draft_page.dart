import 'dart:async';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../data/api.dart';
import '../data/app_state.dart';
import '../data/draft.dart';
import '../data/models.dart';
import '../data/pct.dart';
import 'format.dart';
import 'photos.dart';
import 'project_page.dart';
import 'widgets.dart';

/// เขียนรายงานประจำวัน ทุกการแก้ไขบันทึกลงเครื่องทันที ปิดแอปกลางคันข้อมูลก็ไม่หาย
class DraftPage extends StatefulWidget {
  const DraftPage({required this.draftId, super.key});
  final String draftId;

  @override
  State<DraftPage> createState() => _DraftPageState();
}

class _DraftPageState extends State<DraftPage> {
  late final AppState _app = AppScope.read(context);
  late final Draft _draft = _app.store.draft(widget.draftId)!;
  late List<DraftPhoto> _photos = _app.store.photos(_draft.id);
  List<PlanTask> _tasks = const [];
  List<String> _problems = const [];

  @override
  void initState() {
    super.initState();
    unawaited(_loadPlan());
  }

  /// ค่าที่อนุมัติแล้วอาจเปลี่ยนหลังเริ่มเขียน จึงปรับให้ตรงกับแผนล่าสุดทุกครั้งที่เปิด
  Future<void> _loadPlan() async {
    try {
      final all = await _app.projects();
      if (!mounted) return;
      _tasks = all.value.where((p) => p.id == _draft.projectId).firstOrNull?.tasks ?? const [];
      final approved = {for (final t in _tasks) t.id: t.physicalPct};
      for (final e in _draft.entries) {
        e.approvedPct = approved[e.taskId] ?? e.approvedPct;
      }
      _save();
    } on AppException {
      // ใช้ค่าที่จำไว้ในรายงาน
    }
  }

  void _save() {
    _app.saveDraft(_draft);
    setState(() => _problems = const []);
  }

  Future<void> _addTask() async {
    final used = {for (final e in _draft.entries) e.taskId};
    final task = await showModalBottomSheet<PlanTask>(
      context: context,
      isScrollControlled: true,
      useSafeArea: true,
      builder: (_) => _TaskPicker(
        tasks: [
          for (final t in _tasks)
            if (!used.contains(t.id)) t,
        ],
      ),
    );
    if (task == null) return;
    _draft.entries.add(DraftEntry(taskId: task.id, wbsCode: task.wbsCode, name: task.name, approvedPct: task.physicalPct, newPct: task.physicalPct));
    _save();
  }

  Future<void> _removeTask(DraftEntry e) async {
    final photos = _photos.where((p) => p.taskId == e.taskId).toList();
    if (photos.isNotEmpty && !await confirm(context, title: 'เอางานนี้ออก', detail: 'รูปของงานนี้ ${photos.length} รูปจะถูกลบด้วย', action: 'เอาออก')) return;
    for (final p in photos) {
      _app.removePhoto(p.id);
    }
    _draft.entries.remove(e);
    _photos = _app.store.photos(_draft.id);
    _save();
  }

  Future<void> _takePhotos(String? taskId, String subject) async {
    await _app.device.camera.open(context, subject: subject, onShot: (shot) => _app.addShot(_draft, taskId, shot));
    if (mounted) {
      setState(() {
        _photos = _app.store.photos(_draft.id);
        _problems = const [];
      });
    }
  }

  Future<void> _removePhoto(DraftPhoto p) async {
    if (!await confirm(context, title: 'ลบรูปนี้', detail: 'รูปที่ลบแล้วเอากลับมาไม่ได้', action: 'ลบ')) return;
    _app.removePhoto(p.id);
    setState(() => _photos = _app.store.photos(_draft.id));
  }

  Future<void> _pickDate() async {
    final today = DateTime.parse(_app.clock.today());
    final picked = await showDatePicker(context: context, initialDate: DateTime.parse(_draft.reportDate), firstDate: today.subtract(const Duration(days: 365)), lastDate: today);
    if (picked == null) return;
    _draft.reportDate = picked.toIso8601String().substring(0, 10);
    _save();
  }

  void _send() {
    final problems = _draft.problems(_photos);
    if (problems.isNotEmpty) return setState(() => _problems = problems);
    _app.queueDraft(_draft);
    final online = _app.api.online.value && !_app.needsLogin;
    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(online ? 'กำลังส่งรายงานให้ PM' : 'เก็บรายงานไว้ในเครื่องแล้ว จะส่งให้ PM เมื่อเชื่อมต่อได้')));
    Navigator.pop(context);
  }

  Future<void> _discard() async {
    final onServer = _draft.serverVersion != null;
    final ok = await confirm(
      context,
      title: onServer ? 'ทิ้งการแก้ไขในเครื่อง' : 'ลบรายงานนี้',
      detail: onServer ? 'ฉบับบนระบบยังอยู่เหมือนเดิม' : 'ข้อความและรูปในรายงานนี้จะถูกลบจากเครื่อง',
      action: onServer ? 'ทิ้ง' : 'ลบ',
    );
    if (!ok || !mounted) return;
    Navigator.pop(context);
    _app.discardDraft(_draft);
  }

  @override
  Widget build(BuildContext context) {
    final general = _photos.where((p) => p.taskId == null).toList();
    return Scaffold(
      appBar: AppBar(
        title: const Text('รายงานประจำวัน'),
        actions: [IconButton(tooltip: 'ลบรายงาน', onPressed: _discard, icon: const Icon(Icons.delete_outline))],
      ),
      body: Column(
        children: [
          Expanded(
            child: SingleChildScrollView(
              padding: const EdgeInsets.fromLTRB(16, 16, 16, 24),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  if (_draft.problem != null) ...[Note('ระบบยังไม่รับรายงานนี้\n${_draft.problem}', tone: Tone.bad), const SizedBox(height: 16)],
                  Panel(
                    children: [
                      ListTile(
                        title: Text(_draft.projectName, style: Theme.of(context).textTheme.titleMedium),
                        subtitle: Text('${_draft.projectCode} · ${formatDate(_draft.reportDate)}'),
                        trailing: TextButton(onPressed: _pickDate, child: const Text('เปลี่ยนวันที่')),
                      ),
                    ],
                  ),
                  const SizedBox(height: 24),
                  Text('ความคืบหน้า', style: Theme.of(context).textTheme.titleMedium),
                  const SizedBox(height: 8),
                  for (final e in _draft.entries) ...[
                    _EntryEditor(
                      key: ValueKey(e.taskId),
                      entry: e,
                      photos: _strip(
                        [
                          for (final p in _photos)
                            if (p.taskId == e.taskId) p,
                        ],
                        e.taskId,
                        e.name,
                      ),
                      onChanged: _save,
                      onRemove: () => _removeTask(e),
                    ),
                    const SizedBox(height: 12),
                  ],
                  OutlinedButton(onPressed: _tasks.length > _draft.entries.length ? _addTask : null, child: Text(_draft.entries.isEmpty ? 'เลือกงานที่คืบหน้า' : 'เพิ่มงาน')),
                  if (_tasks.isEmpty) Text('โครงการนี้ยังไม่มีแผนที่อนุมัติ', style: Theme.of(context).textTheme.bodySmall),
                  const SizedBox(height: 28),
                  Text('บันทึกประจำวัน', style: Theme.of(context).textTheme.titleMedium),
                  const SizedBox(height: 12),
                  _field('สภาพอากาศ', _draft.weather, (v) => _draft.weather = v),
                  _field(
                    'แรงงาน (คน)',
                    _draft.manpower?.toString() ?? '',
                    (v) => _draft.manpower = int.tryParse(v),
                    keyboard: TextInputType.number,
                    formatters: [FilteringTextInputFormatter.digitsOnly, LengthLimitingTextInputFormatter(5)],
                  ),
                  _field('ปัญหาและอุปสรรค', _draft.obstacles, (v) => _draft.obstacles = v, lines: 3),
                  _field('บันทึก', _draft.note, (v) => _draft.note = v, lines: 3),
                  const SizedBox(height: 12),
                  Text('รูปภาพรวมหน้างาน', style: Theme.of(context).textTheme.titleMedium),
                  const SizedBox(height: 8),
                  _strip(general, null, 'ภาพรวมหน้างาน'),
                ],
              ),
            ),
          ),
          const Divider(),
          SafeArea(
            top: false,
            child: Padding(
              padding: const EdgeInsets.fromLTRB(16, 10, 16, 12),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  if (_problems.isNotEmpty) ...[
                    Note([..._problems.take(3), if (_problems.length > 3) 'และอีก ${_problems.length - 3} จุด'].join('\n'), tone: Tone.bad),
                    const SizedBox(height: 10),
                  ],
                  FilledButton(onPressed: _send, child: const Text('ส่งให้ PM อนุมัติ')),
                ],
              ),
            ),
          ),
        ],
      ),
    );
  }

  Widget _field(String label, String value, ValueChanged<String> set, {int lines = 1, TextInputType? keyboard, List<TextInputFormatter>? formatters}) => Padding(
    padding: const EdgeInsets.only(bottom: 16),
    child: TextFormField(
      initialValue: value,
      minLines: lines,
      maxLines: lines == 1 ? 1 : 8,
      keyboardType: keyboard,
      inputFormatters: formatters ?? [LengthLimitingTextInputFormatter(2000)],
      decoration: InputDecoration(labelText: label, alignLabelWithHint: true),
      onChanged: (v) {
        set(v);
        _save();
      },
    ),
  );

  Widget _strip(List<DraftPhoto> photos, String? taskId, String subject) => SizedBox(
    height: 96,
    child: ListView(
      scrollDirection: Axis.horizontal,
      children: [
        for (final p in photos)
          Padding(
            key: ValueKey(p.id),
            padding: const EdgeInsets.only(right: 8),
            child: SizedBox(
              width: 96,
              child: Stack(
                fit: StackFit.expand,
                children: [
                  SitePhoto(reportId: _draft.id, photoId: p.id, label: subject, bytes: p.bytes),
                  Align(
                    alignment: Alignment.topRight,
                    child: IconButton(
                      tooltip: 'ลบรูป',
                      onPressed: () => _removePhoto(p),
                      icon: const CircleAvatar(
                        radius: 13,
                        backgroundColor: Colors.black54,
                        child: Icon(Icons.close, size: 18, color: Colors.white),
                      ),
                    ),
                  ),
                ],
              ),
            ),
          ),
        SizedBox(
          width: 112,
          child: OutlinedButton(
            style: OutlinedButton.styleFrom(padding: EdgeInsets.zero),
            onPressed: () => _takePhotos(taskId, subject),
            child: const Column(mainAxisSize: MainAxisSize.min, children: [Icon(Icons.photo_camera_outlined), SizedBox(height: 4), Text('ถ่ายรูป')]),
          ),
        ),
      ],
    ),
  );
}

class _EntryEditor extends StatefulWidget {
  const _EntryEditor({required this.entry, required this.photos, required this.onChanged, required this.onRemove, super.key});
  final DraftEntry entry;
  final Widget photos;
  final VoidCallback onChanged;
  final VoidCallback onRemove;

  @override
  State<_EntryEditor> createState() => _EntryEditorState();
}

class _EntryEditorState extends State<_EntryEditor> {
  late final _pct = TextEditingController(text: widget.entry.newPct.text);
  bool _invalid = false;

  @override
  void dispose() {
    _pct.dispose();
    super.dispose();
  }

  void _set(Pct value, {bool typed = false}) {
    widget.entry.newPct = value;
    if (!typed) _pct.text = value.text;
    setState(() => _invalid = false);
    widget.onChanged();
  }

  @override
  Widget build(BuildContext context) {
    final e = widget.entry;
    return Panel(
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 10, 4, 0),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Expanded(
                child: Padding(
                  padding: const EdgeInsets.only(top: 6),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(e.name, style: const TextStyle(fontWeight: FontWeight.w600)),
                      Text('${e.wbsCode} · อนุมัติแล้ว ${e.approvedPct.text}%', style: Theme.of(context).textTheme.bodySmall),
                    ],
                  ),
                ),
              ),
              IconButton(tooltip: 'เอางานนี้ออก', onPressed: widget.onRemove, icon: const Icon(Icons.close)),
            ],
          ),
        ),
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 10, 16, 16),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Row(
                children: [
                  OutlinedButton(onPressed: () => _set(e.newPct.step(-5)), child: const Text('−5')),
                  const SizedBox(width: 8),
                  Expanded(
                    child: TextField(
                      controller: _pct,
                      textAlign: TextAlign.center,
                      style: const TextStyle(fontSize: 20, fontWeight: FontWeight.w600),
                      keyboardType: const TextInputType.numberWithOptions(decimal: true),
                      inputFormatters: [FilteringTextInputFormatter.allow(RegExp(r'[\d.]'))],
                      decoration: InputDecoration(suffixText: '%', isDense: true, errorText: _invalid ? 'ใส่ 0 ถึง 100' : null, semanticCounterText: 'ความคืบหน้าใหม่'),
                      onChanged: (v) {
                        final value = Pct.tryParse(v);
                        value == null ? setState(() => _invalid = true) : _set(value, typed: true);
                      },
                      onTapOutside: (_) {
                        FocusScope.of(context).unfocus();
                        if (_invalid) _set(e.newPct); // กลับไปค่าที่บันทึกไว้ เพื่อไม่ให้จอแสดงเลขที่ไม่ได้ส่ง
                      },
                    ),
                  ),
                  const SizedBox(width: 8),
                  OutlinedButton(onPressed: () => _set(e.newPct.step(5)), child: const Text('+5')),
                ],
              ),
              if (e.decreased) ...[
                const SizedBox(height: 12),
                TextFormField(
                  initialValue: e.reason,
                  minLines: 2,
                  maxLines: 5,
                  inputFormatters: [LengthLimitingTextInputFormatter(2000)],
                  decoration: InputDecoration(labelText: 'เหตุผลที่ลดลง', helperText: 'ต้องระบุ เพราะต่ำกว่า ${e.approvedPct.text}% ที่อนุมัติแล้ว'),
                  onChanged: (v) {
                    e.reason = v;
                    widget.onChanged();
                  },
                ),
              ],
              const SizedBox(height: 12),
              widget.photos,
            ],
          ),
        ),
      ],
    );
  }
}

class _TaskPicker extends StatefulWidget {
  const _TaskPicker({required this.tasks});
  final List<PlanTask> tasks;

  @override
  State<_TaskPicker> createState() => _TaskPickerState();
}

class _TaskPickerState extends State<_TaskPicker> {
  String _query = '';

  @override
  Widget build(BuildContext context) {
    final q = _query.trim().toLowerCase();
    bool matches(PlanTask t) => q.isEmpty || t.name.toLowerCase().contains(q) || t.wbsCode.toLowerCase().contains(q);
    final found = widget.tasks.where(matches);
    // งานที่ยังไม่เสร็จมาก่อน
    final tasks = [...found.where((t) => t.physicalPct.hundredths < 10000), ...found.where((t) => t.physicalPct.hundredths == 10000)];
    return Padding(
      padding: EdgeInsets.only(bottom: MediaQuery.viewInsetsOf(context).bottom),
      child: Column(
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 16, 8, 12),
            child: Row(
              children: [
                Expanded(
                  child: TextField(
                    decoration: const InputDecoration(labelText: 'ค้นหาชื่องานหรือรหัส WBS', prefixIcon: Icon(Icons.search)),
                    onChanged: (v) => setState(() => _query = v),
                  ),
                ),
                TextButton(onPressed: () => Navigator.pop(context), child: const Text('ปิด')),
              ],
            ),
          ),
          const Divider(),
          Expanded(
            child: tasks.isEmpty
                ? const EmptyText('ไม่พบงานที่ตรงกับคำค้น')
                : ListView.separated(
                    itemCount: tasks.length,
                    separatorBuilder: (_, _) => const Divider(),
                    itemBuilder: (context, i) => TaskRow(tasks[i], onTap: () => Navigator.pop(context, tasks[i])),
                  ),
          ),
        ],
      ),
    );
  }
}
