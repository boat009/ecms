import 'dart:async';

import 'package:camera/camera.dart';
import 'package:geolocator/geolocator.dart';
import 'package:material_ui/material_ui.dart';

import '../data/api.dart';
import 'device.dart';
import 'native.dart';
import 'photo_rules.dart';

class NativeCamera implements SiteCamera {
  const NativeCamera();

  @override
  Future<void> open(BuildContext context, {required String subject, required Future<void> Function(Shot) onShot}) => Navigator.of(context).push(
    MaterialPageRoute<void>(
      fullscreenDialog: true,
      builder: (_) => CameraPage(subject: subject, onShot: onShot),
    ),
  );
}

/// อ่านพิกัดเฉพาะตอนเรียก ไม่มีการติดตามต่อเนื่อง
Future<Fix?> locateOnce() async {
  try {
    final p = await Geolocator.getCurrentPosition(locationSettings: const LocationSettings(timeLimit: Duration(seconds: 10)));
    return (latitude: p.latitude, longitude: p.longitude, isMocked: p.isMocked);
  } on TimeoutException {
    return null;
  } on LocationServiceDisabledException {
    throw PhotoBlockedException('โปรดเปิดตำแหน่ง (GPS) ของเครื่องก่อนถ่ายรูป');
  } on PermissionDeniedException {
    throw PhotoBlockedException(_permissionMessage);
  }
}

const _permissionMessage = 'รูปหน้างานต้องมีพิกัด โปรดอนุญาตให้แอปใช้ตำแหน่งในการตั้งค่าเครื่อง';

class CameraPage extends StatefulWidget {
  const CameraPage({required this.subject, required this.onShot, super.key});
  final String subject;
  final Future<void> Function(Shot) onShot;

  @override
  State<CameraPage> createState() => _CameraPageState();
}

class _CameraPageState extends State<CameraPage> with WidgetsBindingObserver {
  CameraController? _camera;
  String? _problem;
  String? _warning;
  bool _opening = false;
  bool _busy = false;
  int _count = 0;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    unawaited(_open());
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    unawaited(_camera?.dispose());
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.inactive && _camera != null && !_busy) {
      final c = _camera;
      setState(() => _camera = null);
      unawaited(c?.dispose());
    } else if (state == AppLifecycleState.resumed && _camera == null) {
      unawaited(_open());
    }
  }

  Future<void> _open() async {
    if (_opening) return; // หน้าต่างขอสิทธิ์ทำให้แอปสลับสถานะระหว่างเปิดกล้อง
    _opening = true;
    CameraController? c;
    try {
      if (!await Geolocator.isLocationServiceEnabled()) throw PhotoBlockedException('โปรดเปิดตำแหน่ง (GPS) ของเครื่องก่อนถ่ายรูป');
      var permission = await Geolocator.checkPermission();
      if (permission == LocationPermission.denied) permission = await Geolocator.requestPermission();
      if (permission == LocationPermission.denied || permission == LocationPermission.deniedForever) throw PhotoBlockedException(_permissionMessage);

      final cameras = await availableCameras();
      if (cameras.isEmpty) throw PhotoBlockedException('ไม่พบกล้องในเครื่องนี้');
      // 1080p คุณภาพ 80 ได้รูปราว 500 KB ตาม NFR-4.1
      c = CameraController(cameras.firstWhere((c) => c.lensDirection == CameraLensDirection.back, orElse: () => cameras.first), ResolutionPreset.veryHigh, enableAudio: false);
      await c.initialize();
      await c.setJpegImageQuality(80);
      await c.setFlashMode(FlashMode.off);
      if (!mounted) return unawaited(c.dispose());
      setState(() {
        _camera = c;
        _problem = null;
      });
    } on CameraException catch (e) {
      unawaited(c?.dispose());
      final denied = e.code.startsWith('CameraAccess');
      if (mounted) setState(() => _problem = denied ? 'โปรดอนุญาตให้แอปใช้กล้องในการตั้งค่าเครื่อง' : 'เปิดกล้องไม่ได้ โปรดปิดแอปอื่นที่ใช้กล้องแล้วลองใหม่');
    } on AppException catch (e) {
      if (mounted) setState(() => _problem = e.message);
    } finally {
      _opening = false;
    }
  }

  Future<void> _shoot() async {
    final c = _camera;
    if (c == null || _busy) return;
    setState(() {
      _busy = true;
      _warning = null;
    });
    try {
      final shot = await takeSitePhoto(now: DateTime.now, shoot: () async => readAndDelete((await c.takePicture()).path), locate: locateOnce);
      await widget.onShot(shot);
      if (mounted) {
        setState(() {
          _count++;
          if (shot.latitude == null) _warning = 'บันทึกรูปแล้ว แต่รับสัญญาณ GPS ไม่ได้ รูปนี้ไม่มีพิกัด';
        });
      }
    } on ParallelWaitError<Object?, (AsyncError?, AsyncError?)> catch (e) {
      final errors = e.errors;
      _fail((errors.$2 ?? errors.$1)!.error);
    } on Exception catch (e) {
      _fail(e);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  void _fail(Object e) {
    if (mounted) setState(() => _warning = e is AppException ? e.message : 'ถ่ายรูปไม่สำเร็จ โปรดลองใหม่');
  }

  @override
  Widget build(BuildContext context) {
    final c = _camera;
    return Scaffold(
      backgroundColor: Colors.black,
      appBar: AppBar(
        backgroundColor: Colors.black,
        foregroundColor: Colors.white,
        title: Text(widget.subject, maxLines: 1, overflow: TextOverflow.ellipsis),
      ),
      body: SafeArea(
        child: Column(
          children: [
            Expanded(
              child: Center(
                child: _problem != null
                    ? Padding(
                        padding: const EdgeInsets.all(24),
                        child: Column(
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            Text(
                              _problem!,
                              textAlign: TextAlign.center,
                              style: const TextStyle(color: Colors.white),
                            ),
                            const SizedBox(height: 16),
                            OutlinedButton(
                              style: OutlinedButton.styleFrom(foregroundColor: Colors.white),
                              onPressed: _open,
                              child: const Text('ลองใหม่'),
                            ),
                          ],
                        ),
                      )
                    : c == null
                    ? const CircularProgressIndicator(color: Colors.white)
                    : CameraPreview(c),
              ),
            ),
            if (_warning != null)
              Container(
                width: double.infinity,
                color: const Color(0xfffdeccf),
                padding: const EdgeInsets.all(12),
                child: Text(_warning!, style: const TextStyle(color: Color(0xff8a4a00))),
              ),
            Padding(
              padding: const EdgeInsets.symmetric(vertical: 20, horizontal: 24),
              child: Row(
                children: [
                  Expanded(
                    child: Text(_count == 0 ? 'พิกัดบันทึกเฉพาะตอนถ่าย' : 'ถ่ายแล้ว $_count รูป', style: const TextStyle(color: Colors.white)),
                  ),
                  Semantics(
                    button: true,
                    label: 'ถ่ายรูป',
                    child: InkResponse(
                      onTap: c == null || _busy ? null : _shoot,
                      child: Container(
                        width: 72,
                        height: 72,
                        decoration: BoxDecoration(
                          shape: BoxShape.circle,
                          color: c == null || _busy ? Colors.white38 : Colors.white,
                          border: Border.all(color: Colors.white54, width: 5, strokeAlign: BorderSide.strokeAlignOutside),
                        ),
                        child: _busy ? const Padding(padding: EdgeInsets.all(22), child: CircularProgressIndicator(strokeWidth: 3)) : null,
                      ),
                    ),
                  ),
                  Expanded(
                    child: Align(
                      alignment: Alignment.centerRight,
                      child: TextButton(
                        style: TextButton.styleFrom(foregroundColor: Colors.white),
                        onPressed: _busy ? null : () => Navigator.pop(context),
                        child: const Text('เสร็จ'),
                      ),
                    ),
                  ),
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }
}
