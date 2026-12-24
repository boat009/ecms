import 'dart:typed_data';

import 'package:flutter/widgets.dart';

/// ความสามารถของเครื่องที่แอปใช้ แยกเป็น interface เพื่อให้เทสต์แทนด้วยของจำลองได้
class Device {
  const Device({
    required this.vault,
    required this.clock,
    required this.unlocker,
    required this.camera,
    required this.browser,
    required this.networkChanges,
    required this.dataDirectory,
  });

  final Vault vault;
  final DeviceClock clock;
  final Unlocker unlocker;
  final SiteCamera camera;
  final LoginBrowser browser;

  /// true เมื่อเครื่องต่อเครือข่ายได้ ไม่ได้แปลว่าเซิร์ฟเวอร์ตอบ
  final Stream<bool> networkChanges;
  final String dataDirectory;
}

/// ที่เก็บความลับของระบบปฏิบัติการ (Keystore / Keychain)
abstract interface class Vault {
  Future<String?> read(String key);
  Future<void> write(String key, String value);
  Future<void> delete(String key);
}

/// เวลาที่ผ่านไปตั้งแต่เปิดเครื่อง รวมช่วงเครื่องหลับ ผู้ใช้ปรับค่านี้ไม่ได้
typedef Uptime = ({int elapsedMs, String bootId});

abstract interface class DeviceClock {
  DateTime now();
  Future<Uptime> uptime();
}

abstract interface class Unlocker {
  /// เครื่องตั้งรหัสล็อกหน้าจอหรือ biometric ไว้แล้ว
  Future<bool> isAvailable();
  Future<bool> unlock();
}

/// เปิดเบราว์เซอร์ของเครื่องแล้วรอ URL ที่พากลับมาแอป คืน null เมื่อผู้ใช้ปิดเอง
abstract interface class LoginBrowser {
  Future<Uri?> open(Uri url);
}

class Shot {
  const Shot({required this.bytes, required this.takenAt, this.latitude, this.longitude});
  final Uint8List bytes;
  final DateTime takenAt;
  final double? latitude;
  final double? longitude;
}

abstract interface class SiteCamera {
  /// คืนรูปที่ผู้ใช้ถ่ายในครั้งนั้น ทุกรูปผ่านการตรวจพิกัดจำลองแล้ว
  Future<void> open(BuildContext context, {required String subject, required Future<void> Function(Shot) onShot});
}
