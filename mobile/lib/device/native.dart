import 'dart:io';

import 'package:connectivity_plus/connectivity_plus.dart';
import 'package:flutter/services.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:flutter_web_auth_2/flutter_web_auth_2.dart';
import 'package:local_auth/local_auth.dart';
import 'package:local_auth_android/local_auth_android.dart';
import 'package:path_provider/path_provider.dart';

import 'device.dart';
import 'native_camera.dart';

Future<Device> nativeDevice() async => Device(
  vault: _SecureVault(),
  clock: _NativeClock(),
  unlocker: _LocalAuth(),
  camera: const NativeCamera(),
  browser: _SystemBrowser(),
  networkChanges: Connectivity().onConnectivityChanged.map((r) => r.any((c) => c != ConnectivityResult.none)),
  dataDirectory: (await getApplicationSupportDirectory()).path,
);

class _SecureVault implements Vault {
  // ไม่ซิงค์ผ่าน iCloud และไม่ย้ายไปเครื่องอื่นพร้อมข้อมูลสำรอง
  static const _storage = FlutterSecureStorage(iOptions: IOSOptions(accessibility: KeychainAccessibility.first_unlock_this_device));

  @override
  Future<String?> read(String key) => _storage.read(key: key);
  @override
  Future<void> write(String key, String value) => _storage.write(key: key, value: value);
  @override
  Future<void> delete(String key) => _storage.delete(key: key);
}

class _NativeClock implements DeviceClock {
  static const _channel = MethodChannel('th.ecms.mobile/clock');

  @override
  DateTime now() => DateTime.now();

  @override
  Future<Uptime> uptime() async {
    final r = (await _channel.invokeMapMethod<String, Object>('uptime'))!;
    return (elapsedMs: r['elapsedMs']! as int, bootId: r['bootId']! as String);
  }
}

class _LocalAuth implements Unlocker {
  final _auth = LocalAuthentication();

  @override
  Future<bool> isAvailable() => _auth.isDeviceSupported();

  @override
  Future<bool> unlock() async {
    try {
      return await _auth.authenticate(
        localizedReason: 'ปลดล็อก ECMS หน้างาน',
        authMessages: const [AndroidAuthMessages(signInTitle: 'ยืนยันตัวตน', signInHint: 'ใช้ลายนิ้วมือ ใบหน้า หรือรหัสเครื่อง', cancelButton: 'ยกเลิก')],
        persistAcrossBackgrounding: true,
      );
    } on LocalAuthException {
      return false; // ผู้ใช้ยกเลิกหรือสแกนไม่ผ่าน หน้าล็อกยังอยู่ให้ลองใหม่
    }
  }
}

class _SystemBrowser implements LoginBrowser {
  @override
  Future<Uri?> open(Uri url) async {
    try {
      return Uri.parse(await FlutterWebAuth2.authenticate(url: url.toString(), callbackUrlScheme: 'th.ecms.mobile', options: const FlutterWebAuth2Options(preferEphemeral: true)));
    } on PlatformException catch (e) {
      if (e.code == 'CANCELED') return null;
      rethrow;
    }
  }
}

/// ลบไฟล์รูปชั่วคราวที่กล้องเขียนไว้ เพราะไฟล์นั้นไม่ได้เข้ารหัส
Future<Uint8List> readAndDelete(String path) async {
  final file = File(path);
  try {
    return await file.readAsBytes();
  } finally {
    await file.delete();
  }
}
