import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';

import 'api.dart';
import 'draft.dart';
import 'models.dart';
import 'store.dart';

/// ส่งเอกสารที่ผู้ใช้กดส่งแล้วขึ้นระบบทีละฉบับ
///
/// ทุกขั้นส่งซ้ำได้ ถ้าสัญญาณหลุดกลางทาง รอบถัดไปทำต่อโดยไม่เกิดเอกสารหรือรูปซ้ำ
class SyncEngine extends ChangeNotifier {
  SyncEngine(this._api, this._store);

  final Api _api;
  final Store _store;

  Future<void> _running = Future.value();
  bool _busy = false;
  bool _again = false;
  bool _closed = false;

  /// เอกสารที่กำลังส่ง ผู้ใช้แก้ฉบับนี้ไม่ได้จนกว่าจะจบ
  String? activeDraft;
  ({int done, int total})? photoProgress;

  /// จบเมื่อรอบที่กำลังทำอยู่เสร็จ
  Future<void> get settled => _running;

  static const reportsPath = '/api/v1/daily-reports';
  static const receiptsPath = '/api/v1/goods-receipts';

  Future<void> run() {
    if (_busy) {
      _again = true;
      return _running;
    }
    _busy = true;
    return _running = _loop();
  }

  /// หยุดหลังคำขอที่ค้างอยู่จบ เรียกก่อนปิดฐานข้อมูล
  Future<void> close() async {
    _closed = true;
    await _running;
  }

  Future<void> _loop() async {
    // _busy ต้องเป็น false ทันทีที่เลิกดู _again มิฉะนั้นคำสั่งส่งที่มาคาบเกี่ยวจะไม่มีใครทำ
    try {
      do {
        _again = false;
        await _sendQueued();
      } while (_again && !_closed);
    } finally {
      _busy = false;
    }
  }

  Future<void> _sendQueued() async {
    for (final d in _store.documents().where((d) => d.state == DraftState.queued)) {
      if (_closed) return;
      activeDraft = d.id;
      notifyListeners();
      try {
        await switch (d) {
          Draft() => _pushReport(d),
          ReceiptDraft() => _pushReceipt(d),
        };
        _store.deleteDraft(d.id);
      } on ApiException catch (e) {
        // 5xx คือระบบขัดข้อง ให้ลองใหม่รอบหน้า นอกนั้นผู้ใช้ต้องแก้ข้อมูลก่อน
        if (e.status < 500 && !d.locked) d.state = DraftState.editing;
        d.problem = errorText(e);
        _store.saveDraft(d);
      } on AppException {
        return; // ไม่มีสัญญาณหรือต้องเข้าสู่ระบบใหม่ คิวยังอยู่ครบ
      } on _Closed {
        return;
      } finally {
        activeDraft = null;
        photoProgress = null;
        if (!_closed) notifyListeners();
      }
    }
  }

  void _check() {
    if (_closed) throw const _Closed();
  }

  Future<Report> _fetch(String path) async => Report.fromJson(await _api.get(path) as Json);

  Future<void> _pushReport(Draft d) async {
    final path = '$reportsPath/${d.id}';
    if (!await _sendContent(d, path)) return;

    for (final id in _store.removedPhotos(d.id)) {
      try {
        await _api.delete('$path/photos/$id');
      } on ApiException catch (e) {
        if (e.status != 404) rethrow;
      }
      _check();
      _store.forgetPhoto(id);
    }

    await _sendPhotos(d.id, path);

    try {
      await _api.post('$path/submit', {'version': d.serverVersion});
    } on ApiException catch (e) {
      if (e.status != 409) rethrow;
      // ตอบกลับของรอบก่อนอาจหายระหว่างทาง จึงถามสถานะจริงก่อนส่งซ้ำ
      final now = await _fetch(path);
      if (!now.canEdit) return;
      await _api.post('$path/submit', {'version': now.version});
    }
    _check();
  }

  Future<void> _sendPhotos(String docId, String path) async {
    final photos = _store.photos(docId, withBytes: false);
    var done = photos.where((p) => p.sent).length;
    for (final p in photos.where((p) => !p.sent)) {
      photoProgress = (done: done++, total: photos.length);
      notifyListeners();
      _store.markPhotoTried(p.id);
      await _api.putPhoto('$path/photos/${p.id}', {...p.meta!, 'taskId': p.taskId}, _store.photoBytes(p.id)!);
      _check();
      _store.markPhotoSent(p.id);
    }
  }

  /// ใบรับของลงบัญชีและเข้าสต็อกทันทีที่เซิร์ฟเวอร์รับ จึงแก้ไม่ได้อีกตั้งแต่เริ่มส่ง จนกว่าเซิร์ฟเวอร์จะตอบว่าไม่รับ
  Future<void> _pushReceipt(ReceiptDraft d) async {
    if (!d.posted) {
      d.tried = true;
      _store.saveDraft(d);
      try {
        // เนื้อหาเปลี่ยนเมื่อกลายเป็นฉบับออฟไลน์ จึงใช้คนละ key ส่วนใบซ้ำกันด้วย id ของเอกสาร
        await _api.post(receiptsPath, d.content(), idempotencyKey: '${d.id}-${d.offline ? 'offline' : 'online'}');
      } on ApiException catch (e) {
        if (e.status < 500) d.tried = false;
        rethrow;
      } on OfflineException {
        d.offline = true;
        if (!_closed) _store.saveDraft(d);
        rethrow;
      }
      _check();
      d
        ..posted = true
        ..problem = null;
      _store.saveDraft(d);
    }
    await _sendPhotos(d.id, '$receiptsPath/${d.id}');
  }

  /// คืน false เมื่อรายงานส่งอนุมัติไปแล้วจากรอบก่อน
  Future<bool> _sendContent(Draft d, String path) async {
    final content = d.content();
    final encoded = jsonEncode(content);
    if (d.serverVersion != null && d.sentContent == encoded) return true;

    Report report;
    try {
      report = Report.fromJson(
        await (d.serverVersion == null
                ? _api.post(reportsPath, {'id': d.id, 'projectId': d.projectId, ...content, ...d.capture!}, idempotencyKey: d.id)
                : _api.put(path, {...content, 'version': d.serverVersion}))
            as Json,
      );
    } on ApiException catch (e) {
      if (e.status != 409) rethrow;
      report = await _fetch(path);
      if (report.canEdit) report = Report.fromJson(await _api.put(path, {...content, 'version': report.version}) as Json);
    }
    _check();
    if (!report.canEdit) return false;
    d
      ..serverVersion = report.version
      ..sentContent = encoded;
    _store.saveDraft(d);
    return true;
  }
}

class _Closed implements Exception {
  const _Closed();
}
