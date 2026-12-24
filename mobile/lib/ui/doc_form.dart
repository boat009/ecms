import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../data/api.dart';
import '../data/app_state.dart';
import '../data/draft.dart';
import '../data/models.dart';
import 'format.dart';
import 'photos.dart';
import 'theme.dart';
import 'widgets.dart';

/// หน้าเขียนเอกสารที่ส่งได้เฉพาะตอนออนไลน์: ผลตรวจ จุดเสี่ยง และใบลงเวลา ทุกการแก้ไขบันทึกลงเครื่องทันที
abstract class DocFormState<W extends StatefulWidget, D extends LocalDoc> extends State<W> {
  late final AppState app = AppScope.read(context);
  late final D doc = app.store.document(docId)! as D;
  late List<DraftPhoto> _photos = app.store.photos(doc.id);
  List<String> _problems = const [];
  bool _sending = false;

  String get docId;
  String get title;
  String get sendLabel;
  String get sentMessage;
  List<String> problems();
  List<Widget> fields(BuildContext context);

  void save() {
    app.saveDraft(doc);
    setState(() => _problems = const []);
  }

  Future<void> _takePhotos(String subject) async {
    await app.device.camera.open(context, subject: subject, onShot: (shot) => app.addShot(doc, null, shot));
    if (mounted) setState(() => _photos = app.store.photos(doc.id));
  }

  Future<void> _removePhoto(DraftPhoto p) async {
    if (!await confirm(context, title: 'ลบรูปนี้', detail: 'รูปที่ลบแล้วเอากลับมาไม่ได้', action: 'ลบ')) return;
    app.removePhoto(p.id);
    if (mounted) setState(() => _photos = app.store.photos(doc.id));
  }

  Future<void> _send() async {
    final found = problems();
    if (found.isNotEmpty) return setState(() => _problems = found);
    final messenger = ScaffoldMessenger.of(context);
    setState(() => _sending = true);
    final sent = await app.sendOnline(doc);
    if (!mounted) return;
    setState(() {
      _sending = false;
      if (!sent) _problems = ['ส่งได้เมื่อมีสัญญาณ ข้อมูลและรูปยังอยู่ในเครื่องนี้'];
    });
    if (!sent) return;
    messenger.showSnackBar(SnackBar(content: Text(sentMessage)));
    Navigator.pop(context);
  }

  Future<void> _discard() async {
    final onServer = doc.serverId != null && doc is EditableDoc;
    final ok = await confirm(
      context,
      title: onServer ? 'ทิ้งการแก้ไขในเครื่อง' : 'ลบฉบับร่างนี้',
      detail: onServer ? 'ฉบับบนระบบยังอยู่เหมือนเดิม' : 'ข้อความและรูปในฉบับร่างนี้จะถูกลบจากเครื่อง',
      action: onServer ? 'ทิ้ง' : 'ลบ',
    );
    if (!ok || !mounted) return;
    Navigator.pop(context);
    app.discardDraft(doc);
  }

  @override
  Widget build(BuildContext context) => Scaffold(
    appBar: AppBar(
      title: Text(title),
      actions: [IconButton(tooltip: 'ลบฉบับร่าง', onPressed: _discard, icon: const Icon(Icons.delete_outline))],
    ),
    body: Column(
      children: [
        Expanded(
          child: SingleChildScrollView(
            padding: const EdgeInsets.fromLTRB(16, 16, 16, 24),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                if (doc.problem != null) ...[Note('ระบบยังไม่รับเอกสารนี้\n${doc.problem}', tone: Tone.bad), const SizedBox(height: 16)],
                ...fields(context),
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
                FilledButton(onPressed: _sending ? null : _send, child: Text(sendLabel)),
              ],
            ),
          ),
        ),
      ],
    ),
  );

  // ---- ช่องกรอก

  Widget heading(String text) => Padding(
    padding: const EdgeInsets.only(top: 8, bottom: 8),
    child: Text(text, style: Theme.of(context).textTheme.titleMedium),
  );

  Widget text(String label, String value, ValueChanged<String> set, {int lines = 1}) => Padding(
    padding: const EdgeInsets.only(bottom: 16),
    child: TextFormField(
      initialValue: value,
      minLines: lines,
      maxLines: lines == 1 ? 1 : 8,
      inputFormatters: [LengthLimitingTextInputFormatter(500)],
      decoration: InputDecoration(labelText: label, alignLabelWithHint: true),
      onChanged: (v) {
        set(v);
        save();
      },
    ),
  );

  /// ช่องที่กดแล้วเปิดรายการให้เลือก [onTap] เป็น null เมื่อเปลี่ยนไม่ได้แล้ว
  Widget picker(String label, String? value, VoidCallback? onTap) => Padding(
    padding: const EdgeInsets.only(bottom: 16),
    child: InkWell(
      onTap: onTap,
      child: InputDecorator(
        isEmpty: value == null,
        decoration: InputDecoration(labelText: label, enabled: onTap != null, suffixIcon: onTap == null ? null : const Icon(Icons.expand_more)),
        child: value == null ? null : Text(value),
      ),
    ),
  );

  Widget choices<T>(List<(T, String)> options, T? selected, ValueChanged<T>? set) => Padding(
    padding: const EdgeInsets.only(bottom: 16),
    child: Wrap(
      spacing: 8,
      runSpacing: 8,
      children: [
        for (final (value, label) in options)
          ChoiceChip(
            label: Text(label),
            selected: value == selected,
            onSelected: set == null
                ? null
                : (_) {
                    set(value);
                    save();
                  },
          ),
      ],
    ),
  );

  Widget date(String label, String value, ValueChanged<String> set) => picker(label, formatDate(value), () async {
    final today = DateTime.parse(app.clock.today());
    final picked = await showDatePicker(context: context, initialDate: DateTime.parse(value), firstDate: today.subtract(const Duration(days: 365)), lastDate: today);
    if (picked == null) return;
    set(picked.toIso8601String().substring(0, 10));
    save();
  });

  Widget photos(String subject) => PhotoStrip(docPath: doc.path, photos: _photos, subject: subject, onTake: () => _takePhotos(subject), onRemove: _removePhoto);

  /// เลือกหนึ่งรายการจากข้อมูลบนระบบ
  Future<T?> pick<T>(String title, Future<Loaded<List<T>>> Function() load, Option Function(T) describe) async =>
      (await showOptions(context, title: title, load: load, describe: describe))?.first;

  Future<SiteProject?> pickProject() => pick('เลือกโครงการ', app.projects, (p) => (title: p.name, detail: p.code));

  /// คนส่วนใหญ่อยู่โครงการเดียว จึงเลือกให้เลย
  Future<void> preselectProject(void Function(SiteProject) set) async {
    try {
      final all = (await app.projects()).value;
      if (!mounted || all.length != 1) return;
      set(all.single);
      save();
    } on AppException {
      // ผู้ใช้เลือกเองได้
    }
  }
}

typedef Option = ({String title, String detail});

/// รายการให้เลือกพร้อมค้นหา คืน null เมื่อปิดโดยไม่เลือก [many] ให้เลือกได้หลายรายการ
Future<List<T>?> showOptions<T>(
  BuildContext context, {
  required String title,
  required Future<Loaded<List<T>>> Function() load,
  required Option Function(T) describe,
  bool many = false,
}) => showModalBottomSheet<List<T>>(
  context: context,
  isScrollControlled: true,
  useSafeArea: true,
  builder: (_) => _OptionSheet(title: title, load: load, describe: describe, many: many),
);

class _OptionSheet<T> extends StatefulWidget {
  const _OptionSheet({required this.title, required this.load, required this.describe, required this.many});
  final String title;
  final Future<Loaded<List<T>>> Function() load;
  final Option Function(T) describe;
  final bool many;

  @override
  State<_OptionSheet<T>> createState() => _OptionSheetState<T>();
}

class _OptionSheetState<T> extends State<_OptionSheet<T>> {
  final _chosen = <T>{};
  String _query = '';

  @override
  Widget build(BuildContext context) => Padding(
    padding: EdgeInsets.only(bottom: MediaQuery.viewInsetsOf(context).bottom),
    child: Column(
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 16, 8, 12),
          child: Row(
            children: [
              Expanded(
                child: TextField(
                  decoration: InputDecoration(labelText: widget.title, prefixIcon: const Icon(Icons.search)),
                  onChanged: (v) => setState(() => _query = v.trim().toLowerCase()),
                ),
              ),
              TextButton(onPressed: () => Navigator.pop(context), child: const Text('ปิด')),
            ],
          ),
        ),
        const Divider(),
        Expanded(
          child: LoadedView(
            load: widget.load,
            builder: (context, all, _) {
              final found = [
                for (final v in all)
                  if (widget.describe(v) case final o when '${o.title} ${o.detail}'.toLowerCase().contains(_query)) (v, o),
              ];
              if (found.isEmpty) return [EmptyText(all.isEmpty ? 'ยังไม่มีรายการให้เลือก' : 'ไม่พบรายการที่ตรงกับคำค้น')];
              return [
                Panel(divided: true, children: [for (final (v, o) in found) _row(v, o)]),
              ];
            },
          ),
        ),
        if (widget.many)
          SafeArea(
            top: false,
            child: Padding(
              padding: const EdgeInsets.fromLTRB(16, 10, 16, 12),
              child: SizedBox(
                width: double.infinity,
                child: FilledButton(
                  onPressed: _chosen.isEmpty ? null : () => Navigator.pop(context, _chosen.toList()),
                  child: Text(_chosen.isEmpty ? 'เลือกอย่างน้อย 1 รายการ' : 'เพิ่ม ${_chosen.length} รายการ'),
                ),
              ),
            ),
          ),
      ],
    ),
  );

  Widget _row(T value, Option o) {
    final detail = o.detail.isEmpty ? null : Text(o.detail);
    if (!widget.many) return ListTile(title: Text(o.title), subtitle: detail, onTap: () => Navigator.pop(context, [value]));
    return CheckboxListTile(
      title: Text(o.title),
      subtitle: detail,
      value: _chosen.contains(value),
      onChanged: (on) => setState(() => on! ? _chosen.add(value) : _chosen.remove(value)),
    );
  }
}

/// แท็บที่มีเอกสารในเครื่อง เอกสารบนระบบ และปุ่มเริ่มฉบับใหม่
class DocListTab<D extends LocalDoc, S> extends StatelessWidget {
  const DocListTab({
    required this.load,
    required this.idOf,
    required this.localRow,
    required this.row,
    required this.page,
    required this.empty,
    this.newLabel,
    this.create,
    super.key,
  });

  final Future<Loaded<List<S>>> Function(AppState app) load;
  final String Function(S) idOf;
  final Widget Function(D doc) localRow;
  final Widget Function(S summary) row;
  final Widget Function(S summary) page;
  final String empty;

  /// null เมื่อผู้ใช้สร้างเอกสารชนิดนี้ไม่ได้
  final String? newLabel;
  final Future<Widget> Function(AppState app)? create;

  @override
  Widget build(BuildContext context) {
    final app = AppScope.of(context);
    final local = app.phase == Phase.active ? app.store.documents().whereType<D>().toList().reversed.toList() : <D>[];
    final onDevice = {for (final d in local) d.serverId};
    return Column(
      children: [
        Expanded(
          child: LoadedView(
            key: ValueKey(local.length), // คิวส่งสำเร็จหนึ่งฉบับ รายการบนเซิร์ฟเวอร์ก็เปลี่ยน
            load: () => load(app),
            top: [
              if (local.isNotEmpty) ...[
                Panel(title: 'อยู่ในเครื่องนี้', divided: true, children: [for (final d in local) localRow(d)]),
                const SizedBox(height: 16),
              ],
            ],
            builder: (context, all, reload) {
              final others = all.where((s) => !onDevice.contains(idOf(s))).toList();
              return [
                if (others.isEmpty && local.isEmpty) EmptyText(empty),
                if (others.isNotEmpty)
                  Panel(
                    title: 'บนระบบ',
                    divided: true,
                    children: [
                      for (final s in others)
                        InkWell(
                          onTap: () async {
                            await Navigator.push(context, MaterialPageRoute<void>(builder: (_) => page(s)));
                            if (context.mounted) await reload();
                          },
                          child: Padding(padding: const EdgeInsets.fromLTRB(16, 12, 16, 12), child: row(s)),
                        ),
                    ],
                  ),
              ];
            },
          ),
        ),
        if (create case final create?) ...[
          const Divider(),
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 10, 16, 12),
            child: SizedBox(
              width: double.infinity,
              child: FilledButton(
                onPressed: () async {
                  final form = await create(app);
                  if (context.mounted) await Navigator.push(context, MaterialPageRoute<void>(builder: (_) => form));
                },
                child: Text(newLabel!),
              ),
            ),
          ),
        ],
      ],
    );
  }
}

/// สรุปเอกสารบนระบบหนึ่งแถว
class DocRow extends StatelessWidget {
  const DocRow({required this.title, required this.tag, required this.detail, required this.small, super.key});
  final String title;
  final Widget tag;
  final String detail;
  final String small;

  @override
  Widget build(BuildContext context) => Column(
    crossAxisAlignment: CrossAxisAlignment.start,
    children: [
      Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Expanded(
            child: Text(title, style: const TextStyle(fontWeight: FontWeight.w600)),
          ),
          const SizedBox(width: 8),
          tag,
        ],
      ),
      Text(detail),
      Text(small, style: Theme.of(context).textTheme.bodySmall),
    ],
  );
}

/// ช่องข้อความพร้อมปุ่ม สำหรับคำสั่งที่ทำบนเซิร์ฟเวอร์ทันที เช่น ปิด NCR
class ActionPanel extends StatefulWidget {
  const ActionPanel({required this.label, required this.action, required this.done, required this.onSubmit, super.key});
  final String label;
  final String action;
  final String done;
  final Future<void> Function(String text) onSubmit;

  @override
  State<ActionPanel> createState() => _ActionPanelState();
}

class _ActionPanelState extends State<ActionPanel> {
  final _text = TextEditingController();
  bool _busy = false;
  String? _error;

  @override
  void dispose() {
    _text.dispose();
    super.dispose();
  }

  Future<void> _submit() async {
    if (_text.text.trim().isEmpty) return setState(() => _error = 'ใส่${widget.label}ก่อน');
    final messenger = ScaffoldMessenger.of(context);
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      await widget.onSubmit(_text.text.trim());
      messenger.showSnackBar(SnackBar(content: Text(widget.done)));
    } on AppException catch (e) {
      if (mounted) setState(() => _error = errorText(e));
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) => Column(
    crossAxisAlignment: CrossAxisAlignment.stretch,
    children: [
      TextField(
        controller: _text,
        minLines: 2,
        maxLines: 6,
        inputFormatters: [LengthLimitingTextInputFormatter(500)],
        decoration: InputDecoration(labelText: widget.label, alignLabelWithHint: true),
      ),
      if (_error != null) ...[const SizedBox(height: 10), Note(_error!, tone: Tone.bad)],
      const SizedBox(height: 12),
      FilledButton(onPressed: _busy ? null : _submit, child: Text(widget.action)),
    ],
  );
}

/// หัวหน้ารายละเอียดเอกสาร
class DocHeader extends StatelessWidget {
  const DocHeader({required this.title, required this.small, required this.tags, super.key});
  final String title;
  final String small;
  final List<Widget> tags;

  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.only(bottom: 16),
    child: Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(title, style: Theme.of(context).textTheme.headlineSmall),
        Text(small, style: TextStyle(fontSize: 14, color: Tones.of(context).muted)),
        const SizedBox(height: 8),
        Wrap(spacing: 8, runSpacing: 6, children: tags),
      ],
    ),
  );
}

List<Widget> evidencePhotos(BuildContext context, String docPath, List<EvidencePhoto> photos, String label) => [
  const SizedBox(height: 20),
  Text(photos.isEmpty ? 'ไม่มีรูปถ่าย' : 'รูปถ่าย ${photos.length} รูป', style: Theme.of(context).textTheme.titleMedium),
  const SizedBox(height: 8),
  for (final p in photos) EvidencePhotoView(key: ValueKey(p.id), docPath: docPath, photo: p, label: label),
];
