import 'dart:io';
import 'dart:typed_data';

import 'package:ecms_mobile/data/clock.dart';
import 'package:ecms_mobile/data/draft.dart';
import 'package:ecms_mobile/data/pct.dart';
import 'package:ecms_mobile/data/store.dart';
import 'package:ecms_mobile/device/photo_rules.dart';
import 'package:ecms_mobile/ui/format.dart';
import 'package:flutter_test/flutter_test.dart';

import 'fakes.dart';

void main() {
  test('percent keeps two decimals exactly', () {
    expect(
      [
        for (final s in ['0', '35', '35.5', '35.50', '99.99', '100', '100.00']) Pct.parse(s).text,
      ],
      ['0', '35', '35.5', '35.5', '99.99', '100', '100'],
    );
    expect([
      for (final s in ['', '.', '-1', '100.01', '101', '1.234', '1e2', 'x']) Pct.tryParse(s),
    ], everyElement(isNull));
    expect(Pct.parse('98').step(5).text, '100');
    expect(Pct.parse('3').step(-5).text, '0');
  });

  test('formats dates in Thai time and money without rounding through double', () {
    expect(formatDate('2026-12-05'), '5 ธ.ค. 2569');
    expect(formatDateTime(DateTime.utc(2026, 12, 31, 18, 5)), '1 ม.ค. 2570 01:05');
    expect(formatBaht('9007199254740993.5'), '9,007,199,254,740,993.50');
    expect(formatQty('1250.5000'), '1,250.5');
  });

  group('capture time (NFR-1.2)', () {
    /// ต่างกันเกิน 5 นาทีเมื่อใด เซิร์ฟเวอร์ติดป้ายเวลาเครื่องผิดปกติ
    Future<Duration> mismatch(void Function(FakeClock) offline) async {
      final device = FakeClock();
      final clock = SyncClock(device);
      await clock.synced(device.now().add(const Duration(minutes: 3)));
      offline(device);
      final c = await clock.capture(device.now());
      final byWall = DateTime.parse(c['deviceCapturedAt'] as String).add(Duration(milliseconds: c['lastServerOffsetMs'] as int));
      final byUptime = DateTime.parse(c['lastServerSyncAt'] as String).add(Duration(milliseconds: c['monotonicElapsedMs'] as int));
      return byWall.difference(byUptime).abs();
    }

    test('an honest clock agrees, even when it was wrong before the sync', () async {
      expect(await mismatch((d) => d.advance(const Duration(hours: 9))), lessThan(const Duration(seconds: 1)));
    });
    test('changing the clock or rebooting offline shows a mismatch', () async {
      expect(
        await mismatch(
          (d) => d
            ..advance(const Duration(hours: 9))
            ..shiftWall(const Duration(hours: -5)),
        ),
        greaterThan(const Duration(hours: 4)),
      );
      expect(
        await mismatch(
          (d) => d
            ..advance(const Duration(hours: 9))
            ..reboot()
            ..advance(const Duration(hours: 1)),
        ),
        greaterThan(const Duration(hours: 8)),
      );
    });
  });

  group('site photo (NFR-1.3)', () {
    final taken = DateTime(2026, 12, 23, 10);
    Future<void> shoot(Fix? fix) async {
      final shot = await takeSitePhoto(now: () => taken, shoot: () async => Uint8List(3), locate: () async => fix);
      expect((shot.takenAt, shot.latitude), (taken, fix?.latitude));
    }

    test('mock location blocks the photo', () => expect(shoot((latitude: 1, longitude: 2, isMocked: true)), throwsA(isA<PhotoBlockedException>())));
    test('real location and no GPS signal are accepted', () async {
      await shoot((latitude: 13.7, longitude: 100.5, isMocked: false));
      await shoot(null);
    });
  });

  test('draft rules match the server (FR-2.2)', () {
    final d = Draft(id: 'd', projectId: 'p', projectCode: 'P', projectName: 'P', reportDate: '2026-12-01');
    expect(d.problems([]), hasLength(1));
    d.note = 'ฝนตก หยุดงาน';
    expect(d.problems([]), isEmpty);
    final e = DraftEntry(taskId: 't', wbsCode: '03', name: 'เทคาน', approvedPct: Pct.parse('40'), newPct: Pct.parse('30'));
    d.entries = [e];
    expect(d.problems([]), hasLength(2));
    e.reason = 'วัดใหม่';
    expect(d.problems([const DraftPhoto(id: 'x', draftId: 'd', sent: false, taskId: 't')]), isEmpty);
    e.newPct = Pct.parse('40');
    expect(d.problems([]), isEmpty);
  });

  test('the database file is encrypted and needs its key (NFR-1.1)', () async {
    final dir = Directory.systemTemp.createTempSync('ecms');
    addTearDown(() => dir.deleteSync(recursive: true));
    final vault = FakeVault();
    var store = await Store.open(vault, dir.path, 'u');
    store.saveDraft(Draft(id: 'd', projectId: 'p', projectCode: 'P', projectName: 'SECRET-SITE', reportDate: '2026-12-01'));
    store.addPhoto(DraftPhoto(id: 'x', draftId: 'd', sent: false, meta: const {}, bytes: Uint8List.fromList('SECRET-PHOTO'.codeUnits)));
    final files = dir.listSync().whereType<File>().toList();
    expect(files, isNotEmpty);
    for (final f in files) {
      final raw = String.fromCharCodes(f.readAsBytesSync());
      expect(raw, isNot(contains('SECRET')));
      expect(raw, isNot(contains('SQLite format 3')));
    }
    store.close();

    store = await Store.open(vault, dir.path, 'u');
    expect(store.draft('d')!.projectName, 'SECRET-SITE');
    store.close();

    vault.values['db_key_u'] = '0' * 64;
    await expectLater(Store.open(vault, dir.path, 'u'), throwsA(anything));
  });
}
