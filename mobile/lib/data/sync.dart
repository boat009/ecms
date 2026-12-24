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
          EditableDoc() => _pushEditable(d),
          PostedDoc() => _pushOnce(d),
        };
        _store.deleteDraft(d.id);
      } on ApiException catch (e) {
        // 5xx คือระบบขัดข้อง ให้ลองใหม่รอบหน้า นอกนั้นผู้ใช้ต้องแก้ข้อมูลก่อน
        if (e.status < 500 && !d.locked) d.state = DraftState.editing;
        d.problem = d.explain(e.fields, e.message);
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

  Future<_Remote> _fetch(EditableDoc d) async => _Remote(await _api.get(d.path) as Json);

  Future<void> _pushEditable(EditableDoc d) async {
    if (!await _sendContent(d)) return;

    for (final id in _store.removedPhotos(d.id)) {
      try {
        await _api.delete('${d.path}/photos/$id');
      } on ApiException catch (e) {
        if (e.status != 404) rethrow;
      }
      _check();
      _store.forgetPhoto(id);
    }

    await _sendPhotos(d);

    try {
      await _api.post('${d.path}/submit', {'version': d.serverVersion});
    } on ApiException catch (e) {
      if (e.status != 409) rethrow;
      // ตอบกลับของรอบก่อนอาจหายระหว่างทาง จึงถามสถานะจริงก่อนส่งซ้ำ
      final now = await _fetch(d);
      if (!now.canEdit) return;
      await _api.post('${d.path}/submit', {'version': now.version});
    }
    _check();
  }

  Future<void> _sendPhotos(LocalDoc d) async {
    final photos = _store.photos(d.id, withBytes: false);
    var done = photos.where((p) => p.sent).length;
    for (final p in photos.where((p) => !p.sent)) {
      photoProgress = (done: done++, total: photos.length);
      notifyListeners();
      _store.markPhotoTried(p.id);
      await _api.putPhoto('${d.path}/photos/${p.id}', {...p.meta!, 'taskId': p.taskId}, _store.photoBytes(p.id)!);
      _check();
      _store.markPhotoSent(p.id);
    }
  }

  Future<void> _pushOnce(PostedDoc d) async {
    if (!d.posted) {
      d.tried = true;
      _store.saveDraft(d);
      try {
        await _api.post(d.collection, d.content(), idempotencyKey: d.requestKey);
      } on ApiException catch (e) {
        if (e.status < 500) d.tried = false;
        rethrow;
      } on OfflineException {
        d.missedSignal();
        if (!_closed) _store.saveDraft(d);
        rethrow;
      }
      _check();
      d
        ..posted = true
        ..problem = null;
      _store.saveDraft(d);
    }
    await _sendPhotos(d);
  }

  /// คืน false เมื่อเอกสารส่งอนุมัติไปแล้วจากรอบก่อน
  Future<bool> _sendContent(EditableDoc d) async {
    final content = d.content();
    final encoded = jsonEncode(content);
    if (d.onServer && d.sentContent == encoded) return true;

    _Remote now;
    try {
      if (d.onServer) {
        now = _Remote(await _api.put(d.path, {...content, 'version': d.serverVersion}) as Json);
      } else {
        d.tried = true;
        _store.saveDraft(d);
        now = _Remote(await _api.post(d.collection, d.createBody(), idempotencyKey: d.id) as Json);
      }
    } on ApiException catch (e) {
      if (e.status < 500) d.tried = false;
      if (e.status != 409 || d.serverId == null) rethrow;
      now = await _fetch(d);
      if (now.canEdit) now = _Remote(await _api.put(d.path, {...content, 'version': now.version}) as Json);
    }
    _check();
    if (!now.canEdit) return false;
    d.accepted(now.id, now.version, encoded);
    _store.saveDraft(d);
    return true;
  }
}

/// ส่วนที่คิวซิงค์ต้องรู้จากเอกสารบนระบบ เหมือนกันทุกชนิด
class _Remote {
  _Remote(Json j) : id = j['id'] as String, version = j['version'] as int, canEdit = j['canEdit'] as bool? ?? (j['actions'] as List).contains('EDIT');
  final String id;
  final int version;
  final bool canEdit;
}

class _Closed implements Exception {
  const _Closed();
}
