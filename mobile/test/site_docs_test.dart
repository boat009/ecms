import 'dart:io';

import 'package:ecms_mobile/data/api.dart';
import 'package:ecms_mobile/data/draft.dart';
import 'package:ecms_mobile/data/models.dart';
import 'package:ecms_mobile/data/qty.dart';
import 'package:flutter_test/flutter_test.dart';

import 'orders.dart';
import 'phone.dart';

final String? _url = Platform.environment['TEST_API_URL'];

TimesheetDraftLine _line(String worker, String hours, {String wbs = 'w'}) =>
    TimesheetDraftLine(workerId: worker, workerName: worker, wbsId: wbs, wbsName: wbs, hours: Qty.parse(hours));

void main() {
  test('inspection rules match the server (FR-6.1)', () {
    final d = InspectionDraft(id: 'd');
    expect(d.problems(), hasLength(3));
    d
      ..purpose = InspectionDraft.materialSpec
      ..projectId = 'p'
      ..description = 'กระเบื้องล็อต 3'
      ..result = 'FAILED';
    expect(d.problems(), ['เลือก WBS', 'ใส่สิ่งที่ต้องแก้ไข ใช้เปิด NCR']);
    d
      ..wbsId = 'w'
      ..result = 'PASSED';
    expect(d.problems(), isEmpty);
  });

  test('timesheet rules match the server (FR-6.2)', () {
    final d = TimesheetDraft(id: 'd', workDate: '2026-12-01')..projectId = 'p';
    expect(d.problems(), hasLength(1));
    d.lines = [_line('หนึ่ง', '16'), _line('หนึ่ง', '8', wbs: 'v'), _line('สอง', '7.25')];
    expect(d.problems(), isEmpty);
    expect(d.totalHours.text, '31.25');
    d.lines.first.hours = Qty.parse('16.01');
    expect(d.problems().single, 'หนึ่ง: รวมทุก WBS ได้ไม่เกิน 24 ชั่วโมงต่อวัน');
    d.lines = [_line('สอง', '0'), _line('สาม', '1.001')];
    expect(d.problems(), hasLength(2));
    expect(d.explain({'lines.1.hours': 'เกิน', 'note': 'ยาว'}, ''), 'สาม: เกิน\nยาว');
  });

  group('against the real API', skip: _url == null ? 'set TEST_API_URL' : null, () {
    late Phone phone;
    late SiteProject project;
    late Wbs wbs;

    Future<void> login(String user) async {
      phone = await Phone.start(_url!);
      await phone.login(user);
      await phone.app.prepared;
      project = await phone.project();
      wbs = (await phone.app.wbs(project.id)).value.firstWhere((w) => w.id.endsWith('3'));
    }

    Future<Json> fetch(String path) async => await phone.app.api.get(path) as Json;

    Future<void> send(LocalDoc d) async {
      expect(await phone.app.sendOnline(d), isTrue);
      await phone.app.sync.settled;
    }

    Future<InspectionDraft> inspect(String description, {String result = 'PASSED'}) async {
      final d = phone.app.newInspection()
        ..purpose = InspectionDraft.materialSpec
        ..projectId = project.id
        ..wbsId = wbs.id
        ..description = description
        ..result = result
        ..note = 'สีเพี้ยน';
      phone.app.saveDraft(d);
      await phone.shoot(d, null);
      await phone.shoot(d, null);
      return d;
    }

    Future<SafetyDraft> hazard(String finding) async {
      final d = await phone.app.newSafety()
        ..projectId = project.id
        ..location = 'นั่งร้านโซน B'
        ..riskLevel = 'HIGH'
        ..finding = finding;
      phone.app.saveDraft(d);
      await phone.shoot(d, null);
      await phone.shoot(d, null);
      return d;
    }

    Future<TimesheetDraft> hours(String note, List<(int, String)> lines) async {
      final workers = {for (final w in (await phone.app.workers()).value) w.employeeId: w};
      final d = phone.app.newTimesheet()
        ..projectId = project.id
        ..note = note
        ..lines = [
          for (final (n, h) in lines) TimesheetDraftLine(workerId: workers['W00$n']!.id, workerName: workers['W00$n']!.name, wbsId: wbs.id, wbsName: wbs.name, hours: Qty.parse(h)),
        ];
      phone.app.saveDraft(d);
      return d;
    }

    /// ตัดสัญญาณทีละคำขอจนครบ แล้วตรวจว่าได้เอกสารบนระบบใบเดียว คืนจำนวนคำขอ
    Future<int> cutEverywhere(Fault fault, Future<LocalDoc> Function(String text) write, Future<List<String>> Function(String text) saved, void Function(Json) check) async {
      for (var at = 0; ; at++) {
        final text = '${fault.name} $at ${DateTime.now().microsecondsSinceEpoch}';
        final d = await write(text);
        phone.network
          ..failAt = at
          ..fault = fault;
        phone.app.queueDraft(d);
        await phone.app.sync.settled;
        final reached = phone.network.failAt! < 0;
        final left = phone.app.store.documents().firstOrNull;
        phone.network.failAt = null;
        expect(left != null, reached, reason: 'request $at');
        if (at == 0) expect(phone.app.reopenDraft(left!), isFalse); // อาจถึงระบบแล้ว
        await phone.app.syncNow();
        expect(phone.app.store.documents(), isEmpty, reason: 'request $at');
        final paths = await saved(text);
        expect(paths, hasLength(1), reason: 'request $at');
        check(await fetch(paths.single));
        if (!reached) return at;
      }
    }

    for (final fault in Fault.values) {
      test('losing the signal at any request sends one inspection (${fault.name})', () async {
        await login(qcEngineer);
        final requests = await cutEverywhere(
          fault,
          inspect,
          (text) async => [
            for (final i in (await phone.app.inspections()).value)
              if (i.description == text) '${InspectionDraft.api}/${i.id}',
          ],
          (j) {
            final i = Inspection.fromJson(j);
            expect((i.status, i.photos.length, i.route!.round), ('PENDING_APPROVAL', 2, 1));
          },
        );
        expect(requests, 4); // ผลตรวจ รูป 2 รูป และส่งอนุมัติ
      });

      test('losing the signal at any request sends one safety report (${fault.name})', () async {
        await login(safetyOfficer);
        final requests = await cutEverywhere(
          fault,
          hazard,
          (text) async => [
            for (final s in (await phone.app.safetyReports()).value)
              if (s.finding == text) '${SafetyDraft.api}/${s.id}',
          ],
          (j) {
            final s = SafetyReport.fromJson(j);
            expect((s.status, s.photos.length), ('OPEN', 2));
          },
        );
        expect(requests, 3);
      });

      test('losing the signal at any request sends one timesheet (${fault.name})', () async {
        await login(foreman);
        final requests = await cutEverywhere(
          fault,
          (text) => hours(text, [(1, '0.01'), (2, '0.02')]),
          (text) async => [
            for (final t in (await phone.app.timesheets()).value.take(5))
              if ((await fetch('${TimesheetDraft.api}/${t.id}'))['note'] == text) '${TimesheetDraft.api}/${t.id}',
          ],
          (j) {
            final t = Timesheet.fromJson(j);
            expect((t.status, t.hours, t.cost, t.route!.round), ('PENDING_L1_APPROVAL', '0.03', null, 1));
          },
        );
        expect(requests, 2);
      });
    }

    test('nothing is queued without a signal, and the draft keeps its photos (NFR-1.1)', () async {
      await login(safetyOfficer);
      phone.network.down = true;
      final d = await hazard('ไม่มีสัญญาณ');
      expect(await phone.app.sendOnline(d), isFalse);
      expect((phone.app.pendingCount, phone.app.store.photos(d.id).length), (0, 2));
      phone.network.down = false;
      await send(phone.app.store.document(d.id)!);
      expect(phone.app.store.documents(), isEmpty);
      expect(SafetyReport.fromJson(await fetch(d.path)).photos.every((p) => !p.clockSuspect), isTrue);
    });

    test('a returned inspection is fixed on the phone, then its NCR is closed', () async {
      await login(qcEngineer);
      final d = await inspect('แก้หลังส่งกลับ', result: 'FAILED');
      await send(d);
      final summary = (await phone.app.inspections()).value.firstWhere((i) => i.description == 'แก้หลังส่งกลับ' && i.status == 'PENDING_APPROVAL');
      final path = '${InspectionDraft.api}/${summary.id}';
      await decide(Uri.parse(_url!), path, 'RETURNED');
      final mine = phone.app.editInspection(Inspection.fromJson(await fetch(path)))..note = 'สีเพี้ยนทั้งล็อต';
      phone.app.removePhoto(phone.app.store.photos(mine.id).first.id);
      await phone.shoot(mine, null);
      await phone.shoot(mine, null);
      await send(mine);
      var i = Inspection.fromJson(await fetch(path));
      expect((i.status, i.note, i.photos.length, i.route!.round), ('PENDING_APPROVAL', 'สีเพี้ยนทั้งล็อต', 3, 2));
      await decide(Uri.parse(_url!), path, 'APPROVED');
      i = Inspection.fromJson(await fetch(path));
      expect((i.status, i.actions.single), ('NCR_OPEN', 'CLOSE_NCR'));
      await phone.app.api.post('$path/close-ncr', {'correctiveAction': 'เปลี่ยนกระเบื้องแล้ว', 'version': i.version});
      expect((await fetch(path))['status'], 'NCR_CLOSED');
    });

    test('an inspection of subcontractor work refers to the contract', () async {
      final id = await approvedSubcontract(Uri.parse(_url!));
      await login(qcEngineer);
      final c = (await phone.app.contracts()).value.firstWhere((c) => c.id == id);
      final d = phone.app.newInspection()
        ..contractId = c.id
        ..projectId = c.projectId
        ..description = 'ปูกระเบื้อง $id'
        ..result = 'PASSED';
      await send(d);
      final i = (await phone.app.inspections()).value.firstWhere((i) => i.description == 'ปูกระเบื้อง $id');
      expect((i.contractId, i.status), (id, 'PENDING_APPROVAL'));
    });

    test('photos refused after the report was closed can be dropped', () async {
      await login(safetyOfficer);
      final d = await hazard('ปิดก่อนรูปครบ');
      phone.network.failAt = 1;
      phone.app.queueDraft(d);
      await phone.app.sync.settled;
      phone.network.failAt = null;
      await phone.app.api.post('${d.path}/resolve', {'actionTaken': 'ติดราวแล้ว'});
      await phone.app.syncNow();
      final left = phone.app.store.documents().single as SafetyDraft;
      expect((left.posted, left.problem != null), (true, true));
    });

    test('a refused timesheet names the worker and can be fixed', () async {
      await login(foreman);
      final d = await hours('เกินวัน', [(1, '0.01'), (2, '24')]);
      await send(d);
      // ใบอื่นของวันนี้มีชั่วโมงของคนที่สองอยู่แล้ว
      final back = phone.app.store.document(d.id)! as TimesheetDraft;
      expect((back.state, back.locked), (DraftState.editing, false));
      expect(back.problem, allOf(startsWith(back.lines[1].workerName), contains('เกิน 24 ชั่วโมง')));
      back.lines[1].hours = Qty.parse('0.01');
      await send(back);
      expect(phone.app.store.documents(), isEmpty);

      final unrated = await hours('ไม่มีอัตรา', [(3, '0.01')]);
      await send(unrated);
      final draft = phone.app.store.document(unrated.id)! as TimesheetDraft;
      expect(draft.onServer, isTrue);
      expect(draft.problem, contains('HR ยังไม่ส่งอัตราค่าจ้าง'));
      final t = Timesheet.fromJson(await fetch(draft.path));
      expect(phone.app.editTimesheet(t).id, draft.id); // ใช้ฉบับในเครื่อง ไม่สร้างซ้ำ
    });

    test('the PM reads what they approve and foremen never see cost', () async {
      await login(foreman);
      final note = 'ต้นทุน ${DateTime.now().microsecondsSinceEpoch}';
      await send(await hours(note, [(1, '0.04')]));
      final id = (await phone.app.timesheets()).value.first.id;
      final path = '${TimesheetDraft.api}/$id';
      await decide(Uri.parse(_url!), path, 'APPROVED');
      final seen = Timesheet.fromJson(await fetch(path));
      expect((seen.note, seen.status, seen.cost), (note, 'APPROVED', null));
      final manager = await signIn(Uri.parse(_url!), pm);
      expect(Timesheet.fromJson(await manager.get(path) as Json).cost, '3');
      await expectLater(phone.app.api.post('$path/cancel', {'version': seen.version}), throwsA(isA<ApiException>()));
    });
  });
}
