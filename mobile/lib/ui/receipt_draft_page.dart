import 'dart:async';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../data/api.dart';
import '../data/app_state.dart';
import '../data/draft.dart';
import '../data/qty.dart';
import '../data/sync.dart';
import 'format.dart';
import 'photos.dart';
import 'theme.dart';
import 'widgets.dart';

/// ตรวจรับของตาม PO ทุกการแก้ไขบันทึกลงเครื่องทันที
class ReceiptDraftPage extends StatefulWidget {
  const ReceiptDraftPage({required this.draftId, super.key});
  final String draftId;

  @override
  State<ReceiptDraftPage> createState() => _ReceiptDraftPageState();
}

class _ReceiptDraftPageState extends State<ReceiptDraftPage> {
  late final AppState _app = AppScope.read(context);
  late final ReceiptDraft _draft = _app.store.document(widget.draftId)! as ReceiptDraft;
  late List<DraftPhoto> _photos = _app.store.photos(_draft.id);
  List<String> _problems = const [];

  @override
  void initState() {
    super.initState();
    unawaited(_refreshLimits());
  }

  /// ยอดค้างรับอาจเปลี่ยนหลังเริ่มเขียน เพราะคนอื่นรับของใบเดียวกัน
  Future<void> _refreshLimits() async {
    try {
      final orders = await _app.receivable();
      if (!mounted) return;
      final latest = {
        for (final o in orders.value)
          if (o.poId == _draft.poId)
            for (final l in o.lines) l.poLineId: l.maxQty,
      };
      for (final l in _draft.lines) {
        l.maxQty = latest[l.poLineId] ?? l.maxQty;
      }
      _save();
    } on AppException {
      // ใช้ยอดที่จำไว้ในฉบับร่าง
    }
  }

  void _save() {
    _app.saveDraft(_draft);
    setState(() => _problems = const []);
  }

  Future<void> _takePhotos() async {
    await _app.device.camera.open(context, subject: 'รับของ ${_draft.poDocNo}', onShot: (shot) => _app.addShot(_draft, null, shot));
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

  Future<void> _send() async {
    final online = _app.online;
    final problems = _draft.problems(_photos, online: online);
    if (problems.isNotEmpty) return setState(() => _problems = problems);
    final excess = _draft.lines.where((l) => l.exceeds).length;
    final ok = await confirm(
      context,
      title: 'ยืนยันรับของ',
      detail: [
        'ส่งแล้วแก้ไม่ได้ ของจะเข้าสต็อก ${_draft.warehouseName} ทันทีที่ขึ้นระบบ',
        if (excess > 0) 'มี $excess รายการเกิน PO ส่วนเกินจะรอผู้จัดการตรวจก่อนเข้าสต็อก',
      ].join('\n\n'),
      action: 'รับของ',
    );
    if (!ok || !mounted) return;
    _app.queueReceipt(_draft);
    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(online ? 'กำลังส่งใบรับของ' : 'เก็บใบรับของไว้ในเครื่องแล้ว จะส่งเมื่อเชื่อมต่อได้')));
    Navigator.pop(context);
  }

  Future<void> _discard() async {
    if (!await confirm(context, title: 'ลบฉบับร่างนี้', detail: 'จำนวนและรูปที่บันทึกไว้จะถูกลบจากเครื่อง', action: 'ลบ') || !mounted) return;
    Navigator.pop(context);
    _app.discardDraft(_draft);
  }

  @override
  Widget build(BuildContext context) {
    final heading = Theme.of(context).textTheme.titleMedium;
    return Scaffold(
      appBar: AppBar(
        title: const Text('ตรวจรับของ'),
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
                  if (_draft.problem != null) ...[Note('ระบบยังไม่รับใบนี้\n${_draft.problem}', tone: Tone.bad), const SizedBox(height: 16)],
                  Panel(
                    children: [
                      ListTile(
                        title: Text(_draft.vendorName, style: heading),
                        subtitle: Text('${_draft.poDocNo} · ${_draft.warehouseName}\nรับวันที่ ${formatDate(_draft.documentDate)}'),
                      ),
                    ],
                  ),
                  const SizedBox(height: 20),
                  _text('เลขที่ใบส่งของ', _draft.deliveryNoteNo, (v) => _draft.deliveryNoteNo = v, limit: 100),
                  if (_draft.substitute) _text('เหตุผลที่รับของแทน', _draft.substituteReason, (v) => _draft.substituteReason = v, lines: 2),
                  const SizedBox(height: 4),
                  Text('จำนวนที่รับจริง', style: heading),
                  const SizedBox(height: 8),
                  Panel(
                    divided: true,
                    children: [for (final l in _draft.lines) _LineEditor(key: ValueKey(l.poLineId), line: l, onChanged: _save)],
                  ),
                  const SizedBox(height: 24),
                  Text('รูปของและใบส่งของ', style: heading),
                  const SizedBox(height: 8),
                  PhotoStrip(docPath: '${SyncEngine.receiptsPath}/${_draft.id}', photos: _photos, subject: 'รับของ ${_draft.poDocNo}', onTake: _takePhotos, onRemove: _removePhoto),
                  const SizedBox(height: 24),
                  _text('หมายเหตุ', _draft.note, (v) => _draft.note = v, lines: 2),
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
                  if (_problems.isNotEmpty) ...[Note(_problems.take(3).join('\n'), tone: Tone.bad), const SizedBox(height: 10)],
                  FilledButton(onPressed: _send, child: const Text('รับของ')),
                ],
              ),
            ),
          ),
        ],
      ),
    );
  }

  Widget _text(String label, String value, ValueChanged<String> set, {int lines = 1, int limit = 500}) => Padding(
    padding: const EdgeInsets.only(bottom: 16),
    child: TextFormField(
      initialValue: value,
      minLines: lines,
      maxLines: lines == 1 ? 1 : 6,
      inputFormatters: [LengthLimitingTextInputFormatter(limit)],
      decoration: InputDecoration(labelText: label, alignLabelWithHint: true),
      onChanged: (v) {
        set(v);
        _save();
      },
    ),
  );
}

class _LineEditor extends StatefulWidget {
  const _LineEditor({required this.line, required this.onChanged, super.key});
  final ReceiptDraftLine line;
  final VoidCallback onChanged;

  @override
  State<_LineEditor> createState() => _LineEditorState();
}

class _LineEditorState extends State<_LineEditor> {
  late final _qty = TextEditingController(text: widget.line.qty.units == 0 ? '' : widget.line.qty.text);
  bool _invalid = false;

  @override
  void dispose() {
    _qty.dispose();
    super.dispose();
  }

  void _typed(String text) {
    final value = text.trim().isEmpty ? const Qty(0) : Qty.tryParse(text);
    setState(() => _invalid = value == null);
    if (value == null) return;
    widget.line.qty = value;
    widget.onChanged();
  }

  @override
  Widget build(BuildContext context) {
    final l = widget.line;
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 12, 16, 14),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(l.itemName, style: const TextStyle(fontWeight: FontWeight.w600)),
          Text('${l.itemCode} · รับเพิ่มได้ ${formatQty(l.maxQty.text)} ${l.unit}', style: Theme.of(context).textTheme.bodySmall),
          const SizedBox(height: 10),
          TextField(
            controller: _qty,
            style: const TextStyle(fontSize: 20, fontWeight: FontWeight.w600),
            keyboardType: const TextInputType.numberWithOptions(decimal: true),
            inputFormatters: [FilteringTextInputFormatter.allow(RegExp(r'[\d.]')), LengthLimitingTextInputFormatter(19)],
            decoration: InputDecoration(labelText: 'จำนวนที่รับ', suffixText: l.unit, isDense: true, errorText: _invalid ? 'ใส่ตัวเลข ทศนิยมไม่เกิน 4 ตำแหน่ง' : null),
            onChanged: _typed,
            onTapOutside: (_) {
              FocusScope.of(context).unfocus();
              if (!_invalid) return;
              _qty.text = l.qty.units == 0 ? '' : l.qty.text; // จอต้องไม่แสดงเลขที่ไม่ได้บันทึก
              setState(() => _invalid = false);
            },
          ),
          if (l.exceeds)
            Padding(
              padding: const EdgeInsets.only(top: 6),
              child: Text(
                'เกินที่รับได้ ${formatQty((l.qty - l.maxQty).text)} ${l.unit}',
                style: TextStyle(color: Tones.of(context).bad, fontWeight: FontWeight.w600),
              ),
            ),
        ],
      ),
    );
  }
}
