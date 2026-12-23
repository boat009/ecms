import '../device/device.dart';

/// จุดอ้างอิงเวลาจากการติดต่อเซิร์ฟเวอร์ครั้งล่าสุด
class ClockAnchor {
  const ClockAnchor({required this.serverTime, required this.offsetMs, required this.elapsedMs, required this.bootId});

  factory ClockAnchor.fromJson(Map<String, dynamic> j) =>
      ClockAnchor(serverTime: DateTime.parse(j['serverTime'] as String), offsetMs: j['offsetMs'] as int, elapsedMs: j['elapsedMs'] as int, bootId: j['bootId'] as String);

  final DateTime serverTime;
  final int offsetMs;
  final int elapsedMs;
  final String bootId;

  Map<String, dynamic> toJson() => {'serverTime': serverTime.toIso8601String(), 'offsetMs': offsetMs, 'elapsedMs': elapsedMs, 'bootId': bootId};
}

/// บันทึกเวลา 3 ค่าจากเครื่องตาม NFR-1.2 ค่าที่ 4 (server_synced_at) เซิร์ฟเวอร์บันทึกเอง
class SyncClock {
  SyncClock(this._device);

  final DeviceClock _device;
  ClockAnchor? anchor;

  /// [anchor] ใหม่ทุกครั้งที่เซิร์ฟเวอร์ตอบ
  Future<ClockAnchor> synced(DateTime serverTime) async {
    final now = _device.now();
    final up = await _device.uptime();
    return anchor = ClockAnchor(serverTime: serverTime.toUtc(), offsetMs: serverTime.difference(now).inMilliseconds, elapsedMs: up.elapsedMs, bootId: up.bootId);
  }

  /// เวลาปัจจุบันที่แก้ส่วนต่างกับเซิร์ฟเวอร์แล้ว
  DateTime serverNow() => _device.now().add(Duration(milliseconds: anchor?.offsetMs ?? 0));

  /// วันนี้ตามเวลาไทย รูปแบบ YYYY-MM-DD
  String today() => serverNow().toUtc().add(const Duration(hours: 7)).toIso8601String().substring(0, 10);

  /// ค่าที่ส่งคู่กับเอกสารและรูป
  ///
  /// ถ้าเครื่องถูกเปิดใหม่หลังซิงค์ นาฬิกา monotonic เริ่มนับใหม่ จึงส่งเท่าที่วัดได้
  /// เซิร์ฟเวอร์จะเห็นว่าเวลาไม่ตรงกันและติดป้ายให้ผู้อนุมัติตรวจ
  Future<Map<String, dynamic>> capture(DateTime at) async {
    final a = anchor;
    if (a == null) throw StateError('capture before the first sync');
    final up = await _device.uptime();
    final sinceShot = _device.now().difference(at).inMilliseconds;
    final elapsed = (up.bootId == a.bootId ? up.elapsedMs - a.elapsedMs : up.elapsedMs) - sinceShot;
    return {
      'deviceCapturedAt': at.toUtc().toIso8601String(),
      'monotonicElapsedMs': elapsed < 0 ? 0 : elapsed,
      'lastServerOffsetMs': a.offsetMs,
      'lastServerSyncAt': a.serverTime.toIso8601String(),
    };
  }
}
