import 'dart:typed_data';

import 'package:ecms_mobile/device/device.dart';
import 'package:flutter/widgets.dart';

class FakeVault implements Vault {
  final values = <String, String>{};
  @override
  Future<String?> read(String key) async => values[key];
  @override
  Future<void> write(String key, String value) async => values[key] = value;
  @override
  Future<void> delete(String key) async => values.remove(key);
}

/// นาฬิกาที่เทสต์เลื่อนได้ [advance] คือเวลาผ่านไปจริง [shiftWall] คือผู้ใช้ปรับนาฬิกาเครื่อง
class FakeClock implements DeviceClock {
  final _running = Stopwatch()..start();
  final _start = DateTime.now();
  Duration _passed = Duration.zero;
  Duration _shift = Duration.zero;
  Duration _bootedAt = -const Duration(hours: 100);
  int _boots = 1;

  Duration get _real => _running.elapsed + _passed;

  void advance(Duration d) => _passed += d;
  void shiftWall(Duration d) => _shift += d;
  void reboot() {
    _bootedAt = _real;
    _boots++;
  }

  @override
  DateTime now() => _start.add(_real + _shift);
  @override
  Future<Uptime> uptime() async => (elapsedMs: (_real - _bootedAt).inMilliseconds, bootId: '$_boots');
}

class FakeUnlocker implements Unlocker {
  bool allow = true;
  @override
  Future<bool> isAvailable() async => true;
  @override
  Future<bool> unlock() async => allow;
}

class FakeBrowser implements LoginBrowser {
  @override
  Future<Uri?> open(Uri url) async => null;
}

class FakeCamera implements SiteCamera {
  FakeCamera(this.clock, this.nextPhoto);
  final DeviceClock clock;
  final Uint8List Function() nextPhoto;

  @override
  Future<void> open(BuildContext context, {required String subject, required Future<void> Function(Shot) onShot}) =>
      onShot(Shot(bytes: nextPhoto(), takenAt: clock.now(), latitude: 13.7563, longitude: 100.5018));
}

Device fakeDevice(String directory, {FakeVault? vault, FakeClock? clock, FakeUnlocker? unlocker, Uint8List Function()? nextPhoto, Stream<bool>? network}) {
  final c = clock ?? FakeClock();
  return Device(
    vault: vault ?? FakeVault(),
    clock: c,
    unlocker: unlocker ?? FakeUnlocker(),
    camera: FakeCamera(c, nextPhoto ?? () => Uint8List(0)),
    browser: FakeBrowser(),
    networkChanges: network ?? const Stream.empty(),
    dataDirectory: directory,
  );
}
