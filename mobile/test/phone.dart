import 'dart:io';
import 'dart:typed_data';

import 'package:ecms_mobile/data/api.dart';
import 'package:ecms_mobile/data/app_state.dart';
import 'package:ecms_mobile/data/draft.dart';
import 'package:ecms_mobile/data/models.dart';
import 'package:ecms_mobile/device/device.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;

import 'fakes.dart';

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

  static Future<Phone> start(String url, {FakeVault? vault, Directory? directory, FakeClock? clock}) async {
    final dir = directory ?? Directory.systemTemp.createTempSync('ecms');
    final v = vault ?? FakeVault();
    final c = clock ?? FakeClock();
    final net = FlakyNetwork();
    final app = AppState(fakeDevice(dir.path, vault: v, clock: c), Api(Uri.parse(url), net), devLogin: true);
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

  Future<void> shoot(LocalDoc d, String? task) => app.addShot(d, task, Shot(bytes: _jpeg, takenAt: clock.now(), latitude: 13.7, longitude: 100.5));

  Future<void> send(Draft d) async {
    app.queueDraft(d);
    await app.sync.settled;
  }

  Future<Report> report(String id) async => Report.fromJson(await app.api.get('/api/v1/daily-reports/$id') as Json);
}
