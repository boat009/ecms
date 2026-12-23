import 'dart:convert';
import 'dart:io';
import 'dart:math';
import 'dart:typed_data';

import 'package:path/path.dart' as p;
import 'package:sqlite3/sqlite3.dart';

import '../device/device.dart';
import 'draft.dart';

/// ฐานข้อมูลออฟไลน์แบบ SQLCipher (AES-256) แยกไฟล์และกุญแจตามผู้ใช้ (NFR-1.1)
/// รูปเก็บในฐานข้อมูลเดียวกันจึงถูกเข้ารหัสด้วย
class Store {
  Store._(this._db);

  final Database _db;

  static String _path(String directory, String userId) => p.join(directory, 'ecms_$userId.db');
  static String _keyName(String userId) => 'db_key_$userId';

  static Future<Store> open(Vault vault, String directory, String userId) async {
    final path = _path(directory, userId);
    var key = await vault.read(_keyName(userId));
    if (key == null) {
      // ไม่มีกุญแจก็เปิดไฟล์เดิมไม่ได้อีก เช่น ย้ายเครื่องหรือล้าง Keystore
      _deleteFiles(path);
      final random = Random.secure();
      key = [for (var i = 0; i < 32; i++) random.nextInt(256).toRadixString(16).padLeft(2, '0')].join();
      await vault.write(_keyName(userId), key);
    }
    final db = sqlite3.open(path);
    try {
      if (db.select('PRAGMA cipher_version').isEmpty) throw StateError('SQLCipher is not linked, refusing to store site data unencrypted');
      db
        ..execute("PRAGMA key = \"x'$key'\"")
        ..execute('PRAGMA foreign_keys = ON')
        ..execute('PRAGMA secure_delete = ON')
        ..execute('PRAGMA journal_mode = WAL');
      _migrate(db);
    } on Object {
      db.close();
      rethrow;
    }
    return Store._(db);
  }

  static void _migrate(Database db) {
    if (db.userVersion >= 1) return;
    db
      ..execute('BEGIN')
      ..execute('CREATE TABLE kv (key TEXT PRIMARY KEY, value TEXT NOT NULL) STRICT')
      ..execute('CREATE TABLE cache (path TEXT PRIMARY KEY, body TEXT NOT NULL, fetched_at INTEGER NOT NULL) STRICT')
      ..execute('CREATE TABLE drafts (id TEXT PRIMARY KEY, seq INTEGER NOT NULL, body TEXT NOT NULL) STRICT')
      ..execute('''
        CREATE TABLE photos (id TEXT PRIMARY KEY, draft_id TEXT NOT NULL REFERENCES drafts(id) ON DELETE CASCADE, seq INTEGER NOT NULL,
          task_id TEXT, meta TEXT, bytes BLOB, sent INTEGER NOT NULL, tried INTEGER NOT NULL DEFAULT 0, removed INTEGER NOT NULL DEFAULT 0) STRICT''')
      ..execute('CREATE INDEX photos_draft ON photos (draft_id, seq)')
      ..userVersion = 1
      ..execute('COMMIT');
  }

  static void _deleteFiles(String path) {
    for (final suffix in ['', '-wal', '-shm']) {
      final f = File('$path$suffix');
      if (f.existsSync()) f.deleteSync();
    }
  }

  void close() => _db.close();

  /// ลบข้อมูลทั้งหมดของผู้ใช้ออกจากเครื่อง
  Future<void> destroy(Vault vault, String directory, String userId) async {
    close();
    await vault.delete(_keyName(userId));
    _deleteFiles(_path(directory, userId));
  }

  dynamic readValue(String key) {
    final rows = _db.select('SELECT value FROM kv WHERE key = ?', [key]);
    return rows.isEmpty ? null : jsonDecode(rows.first['value'] as String);
  }

  void writeValue(String key, Object value) =>
      _db.execute('INSERT INTO kv (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value', [key, jsonEncode(value)]);

  ({String body, DateTime fetchedAt})? readCache(String path) {
    final rows = _db.select('SELECT body, fetched_at FROM cache WHERE path = ?', [path]);
    if (rows.isEmpty) return null;
    return (body: rows.first['body'] as String, fetchedAt: DateTime.fromMillisecondsSinceEpoch(rows.first['fetched_at'] as int));
  }

  void writeCache(String path, String body, DateTime at) => _db.execute(
    'INSERT INTO cache (path, body, fetched_at) VALUES (?, ?, ?) ON CONFLICT (path) DO UPDATE SET body = excluded.body, fetched_at = excluded.fetched_at',
    [path, body, at.millisecondsSinceEpoch],
  );

  static LocalDoc _doc(Row r) => LocalDoc.parse(jsonDecode(r['body'] as String) as Map<String, dynamic>);

  /// เรียงตามที่สร้าง เอกสารที่เขียนก่อนจึงขึ้นระบบก่อน
  List<LocalDoc> documents() => [for (final r in _db.select('SELECT body FROM drafts ORDER BY seq')) _doc(r)];
  List<Draft> drafts() => documents().whereType<Draft>().toList();
  List<ReceiptDraft> receiptDrafts() => documents().whereType<ReceiptDraft>().toList();

  LocalDoc? document(String id) {
    final rows = _db.select('SELECT body FROM drafts WHERE id = ?', [id]);
    return rows.isEmpty ? null : _doc(rows.first);
  }

  Draft? draft(String id) => document(id) as Draft?;

  void saveDraft(LocalDoc d) => _db.execute(
    'INSERT INTO drafts (id, seq, body) VALUES (?, (SELECT coalesce(max(seq), 0) + 1 FROM drafts), ?) ON CONFLICT (id) DO UPDATE SET body = excluded.body',
    [d.id, jsonEncode(d.toJson())],
  );

  void deleteDraft(String id) => _db.execute('DELETE FROM drafts WHERE id = ?', [id]);

  void addPhoto(DraftPhoto photo) => _db.execute(
    'INSERT INTO photos (id, draft_id, seq, task_id, meta, bytes, sent) VALUES (?, ?, (SELECT coalesce(max(seq), 0) + 1 FROM photos), ?, ?, ?, ?)',
    [photo.id, photo.draftId, photo.taskId, photo.meta == null ? null : jsonEncode(photo.meta), photo.bytes, photo.sent ? 1 : 0],
  );

  List<DraftPhoto> photos(String draftId, {bool withBytes = true}) => [
    for (final r in _db.select('SELECT id, task_id, meta, ${withBytes ? 'bytes' : 'NULL AS bytes'}, sent FROM photos WHERE draft_id = ? AND removed = 0 ORDER BY seq', [draftId]))
      DraftPhoto(
        id: r['id'] as String,
        draftId: draftId,
        taskId: r['task_id'] as String?,
        meta: r['meta'] == null ? null : jsonDecode(r['meta'] as String) as Map<String, dynamic>,
        bytes: r['bytes'] as Uint8List?,
        sent: r['sent'] == 1,
      ),
  ];

  Uint8List? photoBytes(String id) => _db.select('SELECT bytes FROM photos WHERE id = ?', [id]).firstOrNull?['bytes'] as Uint8List?;

  /// ก่อนส่งรูป เพราะถ้าสัญญาณหลุดระหว่างรอคำตอบ รูปอาจถึงเซิร์ฟเวอร์แล้ว
  void markPhotoTried(String id) => _db.execute('UPDATE photos SET tried = 1 WHERE id = ?', [id]);

  void markPhotoSent(String id) => _db.execute('UPDATE photos SET sent = 1 WHERE id = ?', [id]);

  /// รูปที่ขึ้นระบบแล้วหรืออาจขึ้นแล้วต้องจำไว้เพื่อสั่งลบบนเซิร์ฟเวอร์ตอนซิงค์
  void removePhoto(String id) {
    _db
      ..execute('DELETE FROM photos WHERE id = ? AND sent = 0 AND tried = 0', [id])
      ..execute('UPDATE photos SET removed = 1, bytes = NULL WHERE id = ?', [id]);
  }

  List<String> removedPhotos(String draftId) => [
    for (final r in _db.select('SELECT id FROM photos WHERE draft_id = ? AND removed = 1', [draftId])) r['id'] as String,
  ];

  void forgetPhoto(String id) => _db.execute('DELETE FROM photos WHERE id = ?', [id]);
}
