import 'dart:io';
import 'dart:typed_data';

import 'package:ecms_mobile/data/api.dart';
import 'package:ecms_mobile/data/app_state.dart';
import 'package:ecms_mobile/data/draft.dart';
import 'package:ecms_mobile/data/models.dart';
import 'package:ecms_mobile/data/pct.dart';
import 'package:ecms_mobile/device/device.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;

import 'fakes.dart';

/// ทดสอบกับ API จริงที่มีข้อมูลตัวอย่าง (make api) ข้ามเมื่อไม่ได้ตั้ง TEST_API_URL
final String? _url = Platform.environment['TEST_API_URL'];

const _siteEngineer = '10000000-0000-0000-0000-000000000014';
const _pm = '10000000-0000-0000-0000-000000000006';

final _jpeg = Uint8List.fromList([0xff, 0xd8, 0xff, 0xe0, 0, 16, ...'JFIF'.codeUnits, 0, ...List.filled(500, 1)]);

enum Fault { beforeServer, afterServer }

/// สัญญาณที่หลุดได้ทั้งก่อนคำขอถึงเซิร์ฟเวอร์ และหลังเซิร์ฟเวอร์ทำงานเสร็จแล้ว
class FlakyNetwork extends http.BaseClient {
  final _inner = http.Client();
  bool down = false;

  /// หลุดที่คำขอลำดับนี้ นับจาก 0
  int? failAt;
  Fault fault = Fault.beforeServer;

  @override
  Future<http.StreamedResponse> send(http.BaseRequest request) async {
    final fail = failAt != null && failAt! == 0;
    if (failAt != null) failAt = failAt! - 1;
    if (down || (fail && fault == Fault.beforeServer)) throw const SocketException('test');
    final res = await _inner.send(request);
    if (!fail) return res;
    await res.stream.drain<void>();
    throw const SocketException('test');
  }
}

class Phone {
  Phone(this.app, this.network, this.clock, this.vault, this.directory);
  final AppState app;
  final FlakyNetwork network;
  final FakeClock clock;
  final FakeVault vault;
  final Directory directory;

  static Future<Phone> start({FakeVault? vault, Directory? directory, FakeClock? clock}) async {
    final dir = directory ?? Directory.systemTemp.createTempSync('ecms');
    final v = vault ?? FakeVault();
    final c = clock ?? FakeClock();
    final net = FlakyNetwork();
    final app = AppState(fakeDevice(dir.path, vault: v, clock: c), Api(Uri.parse(_url!), net), devLogin: true);
    addTearDown(app.dispose);
    await app.start();
    return Phone(app, net, c, v, dir);
  }

  Future<void> login(String user) => app.loginAsDevUser(user, mfa: true);

  Future<SiteProject> project() async => (await app.projects()).value.firstWhere((p) => p.code == 'P-2601');

  /// รายงานหนึ่งงานที่คืบหน้า 1% พร้อมรูปของงานและรูปภาพรวม
  Future<Draft> write(PlanTask task, SiteProject p, {String note = ''}) async {
    final d = await app.newDraft(p);
    d
      ..note = note
      ..entries = [DraftEntry(taskId: task.id, wbsCode: task.wbsCode, name: task.name, approvedPct: task.physicalPct, newPct: task.physicalPct.step(1))];
    app.saveDraft(d);
    await shoot(d, task.id);
    await shoot(d, null);
    return d;
  }

  Future<void> shoot(Draft d, String? task) => app.addShot(d, task, Shot(bytes: _jpeg, takenAt: clock.now(), latitude: 13.7, longitude: 100.5));

  Future<void> send(Draft d) async {
    app.queueDraft(d);
    await app.sync.settled;
  }

  Future<Report> report(String id) async => Report.fromJson(await app.api.get('/api/v1/daily-reports/$id') as Json);
}

void main() {
  group('against the real API', skip: _url == null ? 'set TEST_API_URL' : null, () {
    late Phone phone;
    late SiteProject project;
    late PlanTask task;

    setUp(() async {
      phone = await Phone.start();
      await phone.login(_siteEngineer);
      project = await phone.project();
      task = project.tasks.firstWhere((t) => t.physicalPct < Pct.parse('90'));
    });

    test('a report written offline syncs once when the signal returns', () async {
      phone.network.down = true;
      phone.clock.advance(const Duration(hours: 3)); // session บนเซิร์ฟเวอร์ไม่ทันหมดเพราะเวลานี้เดินเฉพาะในเครื่อง
      expect((await phone.app.projects()).fetchedAt, isNotNull);
      final d = await phone.write(task, project, note: 'เขียนตอนไม่มีสัญญาณ');
      await phone.send(d);
      expect((phone.app.pendingCount, phone.app.api.online.value), (1, false));

      phone.network.down = false;
      await phone.app.syncNow();
      expect(phone.app.store.drafts(), isEmpty);
      final r = await phone.report(d.id);
      expect((r.status, r.entries.single.newPct.text, r.photos.length, r.note), ('PENDING_L1_APPROVAL', task.physicalPct.step(1).text, 2, 'เขียนตอนไม่มีสัญญาณ'));
      expect({for (final p in r.photos) p.taskId}, {task.id, null});
    });

    for (final fault in Fault.values) {
      test('losing the signal at any request never loses or duplicates anything (${fault.name})', () async {
        var failures = 0;
        for (var at = 0; ; at++) {
          final d = await phone.write(task, project, note: 'หลุดที่คำขอ $at');
          phone.network
            ..failAt = at
            ..fault = fault;
          await phone.send(d);
          final left = phone.app.pendingCount;
          final reached = phone.network.failAt! < 0;
          phone.network.failAt = null;
          await phone.app.syncNow();
          expect(phone.app.store.drafts(), isEmpty, reason: 'request $at');
          final r = await phone.report(d.id);
          expect((r.status, r.photos.length, r.route!.round), ('PENDING_L1_APPROVAL', 2, 1), reason: 'request $at');
          if (!reached) break;
          expect(left, 1);
          failures++;
        }
        expect(failures, 4); // เนื้อหา รูป 2 รูป และส่งอนุมัติ
      });
    }

    test('edits made after a half-finished sync reach the server', () async {
      final d = await phone.write(task, project, note: 'ฉบับแรก');
      phone.network
        ..failAt = 2
        ..fault = Fault.afterServer;
      await phone.send(d);
      phone.network.failAt = null;
      final mine = phone.app.store.draft(d.id)!;
      expect(phone.app.reopenDraft(mine), isTrue);
      mine.note = 'ฉบับแก้';
      final photos = phone.app.store.photos(d.id);
      phone.app.removePhoto(photos.firstWhere((p) => p.taskId == null).id);
      await phone.shoot(mine, task.id);
      await phone.send(mine);
      expect(phone.app.store.drafts(), isEmpty);
      final r = await phone.report(d.id);
      expect((r.note, r.photos.length, r.photos.every((p) => p.taskId == task.id)), ('ฉบับแก้', 2, true));
    });

    test('an answer lost while creating, then edited, still ends as one report', () async {
      final d = await phone.write(task, project, note: 'ฉบับแรก');
      phone.network
        ..failAt = 0
        ..fault = Fault.afterServer;
      await phone.send(d);
      phone.network.failAt = null;
      final mine = phone.app.store.draft(d.id)!;
      expect(mine.serverVersion, isNull);
      phone.app.reopenDraft(mine);
      mine.note = 'ฉบับแก้';
      await phone.send(mine);
      expect((await phone.report(d.id)).note, 'ฉบับแก้');
    });

    test('a rejected report comes back to the user with the reason', () async {
      final d = await phone.write(task, project);
      d.entries.single
        ..newPct = const Pct(0)
        ..reason = '';
      await phone.send(d); // ข้ามการตรวจบนเครื่อง
      final mine = phone.app.store.draft(d.id)!;
      expect(mine.state, DraftState.editing);
      expect(mine.problem, contains('ต้องระบุเหตุผล'));
    });

    test('clock changed while offline is flagged for the approver (TC-MOB-031)', () async {
      phone.network.down = true;
      phone.clock
        ..advance(const Duration(hours: 5))
        ..shiftWall(const Duration(hours: -5));
      final d = await phone.write(task, project);
      phone.network.down = false;
      await phone.send(d);
      final r = await phone.report(d.id);
      expect((r.clockSuspect, r.photos.every((p) => p.clockSuspect)), (true, true));
    });

    test('PM returns a report from the app and the engineer fixes it', () async {
      final d = await phone.write(task, project);
      await phone.send(d);
      final pm = await Phone.start();
      await pm.login(_pm);
      final route = (await pm.report(d.id)).route!;
      expect(route.canDecide, isTrue);
      await pm.app.api.post('/api/v1/approvals/${route.id}/decision', {'decision': 'RETURNED', 'comment': 'ขอรูปเพิ่ม'});

      final returned = await phone.report(d.id);
      expect(returned.canEdit, isTrue);
      final again = phone.app.editReport(returned);
      expect(again.problems(phone.app.store.photos(d.id)), isEmpty); // รูปเดิมบนเซิร์ฟเวอร์นับด้วย
      await phone.shoot(again, task.id);
      await phone.send(again);
      final r = await phone.report(d.id);
      expect((r.status, r.photos.length, r.route!.round), ('PENDING_L1_APPROVAL', 3, 2));
    });

    test('locks after 30 idle minutes, works offline after unlock, and keeps drafts per user', () async {
      final d = await phone.app.newDraft(project);
      phone.clock.advance(const Duration(minutes: 29));
      await phone.app.resumed();
      expect(phone.app.phase, Phase.active);
      await phone.app.touched();
      phone.clock.advance(const Duration(minutes: 31));
      await phone.app.resumed();
      expect(phone.app.phase, Phase.locked);

      phone.network.down = true;
      expect(await phone.app.unlock(), isTrue);
      expect(phone.app.store.draft(d.id), isNotNull);
      phone.network.down = false;

      await phone.app.logout();
      expect(phone.vault.values.keys, [startsWith('db_key_')]); // ยังมีรายงานค้าง จึงเก็บเฉพาะกุญแจฐานข้อมูล
      await phone.login(_pm);
      expect(phone.app.store.drafts(), isEmpty);
      await phone.app.logout();
      await phone.login(_siteEngineer);
      expect(phone.app.store.draft(d.id), isNotNull);
      phone.app.discardDraft(d);
      await phone.app.logout();
      expect(phone.vault.values, isEmpty);
      expect(phone.directory.listSync(), isEmpty);
    });

    test('a restarted app unlocks with the saved session and still syncs', () async {
      final d = await phone.write(task, project);
      final restarted = await Phone.start(vault: phone.vault, directory: phone.directory, clock: phone.clock);
      expect(restarted.app.phase, Phase.locked);
      expect(await restarted.app.unlock(), isTrue);
      await restarted.send(restarted.app.store.draft(d.id)!);
      expect((await restarted.report(d.id)).status, 'PENDING_L1_APPROVAL');
    });

    test('an expired session keeps the queue until the user signs in again', () async {
      final d = await phone.write(task, project);
      await phone.app.api.post('/api/v1/auth/logout', null); // เซิร์ฟเวอร์ยกเลิก session
      await phone.send(d);
      expect((phone.app.needsLogin, phone.app.pendingCount, phone.app.phase), (true, 1, Phase.active));
      await phone.app.loginAgain();
      await phone.app.syncNow();
      expect((phone.app.needsLogin, phone.app.pendingCount), (false, 0));
      expect((await phone.report(d.id)).status, 'PENDING_L1_APPROVAL');
    });
  });
}
