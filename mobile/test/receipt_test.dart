import 'dart:io';

import 'package:ecms_mobile/data/draft.dart';
import 'package:ecms_mobile/data/models.dart';
import 'package:ecms_mobile/data/qty.dart';
import 'package:flutter_test/flutter_test.dart';

import 'orders.dart';
import 'phone.dart';

final String? _url = Platform.environment['TEST_API_URL'];

void main() {
  test('quantities keep 4 decimals exactly', () {
    expect(
      [
        for (final t in ['0', '12', '1.50', '0.0001', '99999999999999.9999']) Qty.parse(t).text,
      ],
      ['0', '12', '1.5', '0.0001', '99999999999999.9999'],
    );
    for (final bad in ['', '-1', '1.00001', 'x', '1,000']) {
      expect(Qty.tryParse(bad), isNull, reason: bad);
    }
    expect((Qty.parse('0.3') - Qty.parse('0.1')).text, '0.2');
  });

  group('against the real API', skip: _url == null ? 'set TEST_API_URL' : null, () {
    late String poId;
    late Phone phone;

    setUpAll(() async => poId = await approvedOrder(Uri.parse(_url!), qty: 100));

    setUp(() async {
      phone = await Phone.start(_url!);
      await phone.login(siteStore);
      await phone.app.prepared;
    });

    Future<Receivable> order(Phone p) async => (await p.app.receivable()).value.firstWhere((o) => o.poId == poId);

    Future<ReceiptDraft> write(Phone p, String qty) async {
      final d = await p.app.newReceipt(await order(p));
      d
        ..deliveryNoteNo = 'DN-1'
        ..lines.single.qty = Qty.parse(qty);
      p.app.saveDraft(d);
      await p.shoot(d, null);
      await p.shoot(d, null);
      return d;
    }

    Future<void> send(Phone p, ReceiptDraft d) async {
      p.app.queueReceipt(d);
      await p.app.sync.settled;
    }

    Future<Receipt> receipt(Phone p, String id) async => Receipt.fromJson(await p.app.api.get('/api/v1/goods-receipts/$id') as Json);

    test('a receipt written without ever opening the page offline syncs with its photos', () async {
      phone.network.down = true;
      final before = (await order(phone)).lines.single.receivedQty;
      final d = await write(phone, '2.5');
      expect(d.problems(phone.app.store.photos(d.id), online: false), isEmpty);
      await send(phone, d);
      expect((phone.app.pendingCount, phone.app.store.receiptDrafts().single.offline), (1, true));
      phone.network.down = false;
      await phone.app.syncNow();
      expect(phone.app.store.documents(), isEmpty);
      final r = await receipt(phone, d.id);
      expect((r.status, r.photos.length, r.lines.single.qty, r.clockSuspect), ('POSTED', 2, '2.5', false));
      expect(((await order(phone)).lines.single.receivedQty - before).text, '2.5');
    });

    for (final fault in Fault.values) {
      test('losing the signal at any request receives the goods exactly once (${fault.name})', () async {
        var failures = 0;
        for (var at = 0; ; at++) {
          final before = (await order(phone)).lines.single.receivedQty;
          final d = await write(phone, '1');
          phone.network
            ..failAt = at
            ..fault = fault;
          await send(phone, d);
          final reached = phone.network.failAt! < 0;
          final left = phone.app.store.receiptDrafts().firstOrNull;
          phone.network.failAt = null;
          if (left != null) {
            // ของอาจเข้าสต็อกแล้ว จึงต้องแก้ไม่ได้จนกว่าจะรู้ผล
            expect(phone.app.reopenDraft(left), isFalse);
          }
          await phone.app.syncNow();
          expect(phone.app.store.documents(), isEmpty, reason: 'request $at');
          expect((await receipt(phone, d.id)).photos.length, 2);
          expect(((await order(phone)).lines.single.receivedQty - before).text, '1', reason: 'request $at');
          if (!reached) break;
          expect(left, isNotNull);
          failures++;
        }
        expect(failures, 3); // ใบรับและรูป 2 รูป
      });
    }

    test('too much online comes back to be fixed, too much offline waits for the PM', () async {
      final most = (await order(phone)).lines.single.maxQty;
      final d = await write(phone, Qty(most.units + 30000).text);
      expect(d.problems(phone.app.store.photos(d.id), online: true).single, contains('รับเพิ่มได้ไม่เกิน ${most.text}'));
      await send(phone, d); // ข้ามการตรวจบนเครื่อง
      final back = phone.app.store.receiptDrafts().single;
      expect(back.state, DraftState.editing);
      expect(back.problem, contains('รับเพิ่มได้ไม่เกิน'));

      phone.network.down = true;
      await expectLater(phone.app.receivable(), completes); // แอปรู้ว่าออฟไลน์
      expect(back.problems(phone.app.store.photos(d.id), online: false), isEmpty);
      await send(phone, back);
      phone.network.down = false;
      await phone.app.syncNow();
      final r = await receipt(phone, d.id);
      expect((r.status, r.lines.single.qty, r.exceptions.single.excessQty), ('EXCEPTION', most.text, '3'));
    });

    test('the requester cannot receive and a substitute must give a reason (SOD-02)', () async {
      poId = await approvedOrder(Uri.parse(_url!), qty: 10);
      final engineer = await Phone.start(_url!);
      await engineer.login(siteEngineer);
      expect((await order(engineer)).blocked, isTrue);

      final qc = await Phone.start(_url!);
      await qc.login(qcEngineer);
      final d = await write(qc, '1');
      expect(d.problems(qc.app.store.photos(d.id), online: true), ['ใส่เหตุผลที่รับของแทน']);
      d.substituteReason = 'สโตร์ลา';
      await send(qc, d);
      expect((await receipt(qc, d.id)).substituteReason, 'สโตร์ลา');
    });
  });
}
