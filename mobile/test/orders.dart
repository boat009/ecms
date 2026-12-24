import 'package:ecms_mobile/data/api.dart';
import 'package:ecms_mobile/data/models.dart';
import 'package:http/http.dart' as http;
import 'package:uuid/uuid.dart';

String _user(int n) => '10000000-0000-0000-0000-${n.toString().padLeft(12, '0')}';

/// ผู้ใช้ตัวอย่างใน backend/internal/seed/dev.sql
final siteEngineer = _user(14), siteStore = _user(15), qcEngineer = _user(21), pm = _user(6);
final foreman = _user(20), safetyOfficer = _user(22);
final _buyer = _user(13), _seniorQs = _user(18);

/// ผู้อนุมัติทุกคนที่อาจอยู่ในเส้นทางของ PR, PO และสัญญาผู้รับเหมาช่วง
final _approvers = [
  for (final n in [6, 4, 9, 8, 12, 11, 3, 1]) _user(n),
];

final _later = DateTime.now().add(const Duration(days: 60)).toIso8601String().substring(0, 10);

Future<Api> signIn(Uri base, String user) async {
  final api = Api(base, http.Client());
  api.token = MobileSession.fromJson(await api.post('/api/v1/auth/dev-login', {'userId': user, 'mfa': true, 'client': 'MOBILE'}) as Json).token;
  return api;
}

Future<Json> _submitAndApprove(Uri base, Api owner, String path, Json doc) async {
  await owner.post('$path/submit', {'version': doc['version']});
  for (final a in _approvers) {
    final api = await signIn(base, a);
    final Json seen;
    try {
      seen = await api.get(path) as Json;
    } on ApiException {
      continue; // บทบาทนี้ไม่เห็นเอกสารชนิดนี้
    }
    final route = seen['route'] as Json?;
    if (route != null && route['canDecide'] == true) {
      await api.post('/api/v1/approvals/${route['id']}/decision', {'decision': 'APPROVED', 'comment': ''});
    }
  }
  final done = await owner.get(path) as Json;
  if (done['status'] != 'APPROVED') throw StateError('$path is ${done['status']}');
  return done;
}

/// ขอซื้อ สั่งซื้อ และอนุมัติครบผ่าน API จริง คืน id ของ PO ที่รอรับ
Future<String> approvedOrder(Uri base, {required int qty}) async {
  final engineer = await signIn(base, siteEngineer);
  final pr = await engineer.post('/api/v1/purchase-requisitions', {
    'projectId': '30000000-0000-0000-0000-000000000001', //
    'wbsId': '20000000-0000-0000-0000-000000000003', 'purpose': 'กระเบื้องชั้น 1', 'neededBy': _later,
    'lines': [
      {'itemId': '40000000-0000-0000-0000-000000000003', 'qty': '$qty'},
    ],
  }, idempotencyKey: const Uuid().v4()) as Json;
  final prPath = '/api/v1/purchase-requisitions/${pr['id']}';
  await _submitAndApprove(base, engineer, prPath, pr);
  final buyer = await signIn(base, _buyer);
  final orderable = (await buyer.get('/api/v1/purchase-orders/orderable-requisitions') as List).cast<Json>().firstWhere((r) => r['prId'] == pr['id']);
  final po = await buyer.post('/api/v1/purchase-orders', {
    'prId': pr['id'], 'vendorId': '70000000-0000-0000-0000-000000000001', 'paymentTerms': 'เครดิต 30 วัน', 'deliveryDate': _later, 'vatRate': 7, //
    'singleSource': false,
    'lines': [
      {'prLineId': ((orderable['lines'] as List).first as Json)['prLineId'], 'qty': '$qty', 'unitPrice': '200'},
    ],
    'quotations': [
      {'vendorId': '70000000-0000-0000-0000-000000000003', 'total': '99999999'},
    ],
  }, idempotencyKey: const Uuid().v4()) as Json;
  await _submitAndApprove(base, buyer, '/api/v1/purchase-orders/${po['id']}', po);
  return po['id'] as String;
}

/// สัญญาผู้รับเหมาช่วงที่อนุมัติแล้ว ใช้เปิดผลตรวจ
Future<String> approvedSubcontract(Uri base) async {
  final qs = await signIn(base, _seniorQs);
  final c = await qs.post('/api/v1/subcontracts', {
    'projectId': '30000000-0000-0000-0000-000000000001', 'vendorId': '70000000-0000-0000-0000-000000000002', 'scope': 'งานปูกระเบื้องชั้น 1-3', //
    'advancePct': '0', 'retentionPct': '5', 'vatPct': '7', 'whtPct': '3', 'warrantyUntil': _later, 'reason': '',
    'lines': [
      {'wbsId': '20000000-0000-0000-0000-000000000003', 'description': 'ปูกระเบื้อง', 'amount': '1000'},
    ],
  }, idempotencyKey: const Uuid().v4()) as Json;
  await _submitAndApprove(base, qs, '/api/v1/subcontracts/${c['id']}', c);
  return c['id'] as String;
}

/// ให้ PM ลงมติผ่าน API
Future<void> decide(Uri base, String path, String decision) async {
  final api = await signIn(base, pm);
  final route = (await api.get(path) as Json)['route'] as Json;
  await api.post('/api/v1/approvals/${route['id']}/decision', {'decision': decision, 'comment': 'ทดสอบ'});
}
