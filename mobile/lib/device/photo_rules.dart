import 'dart:async';
import 'dart:typed_data';

import '../data/api.dart';
import 'device.dart';

typedef Fix = ({double latitude, double longitude, bool isMocked});

class PhotoBlockedException extends AppException {
  PhotoBlockedException(this.message);
  @override
  final String message;
}

/// ถ่ายรูปพร้อมอ่านพิกัด ณ ตอนกดชัตเตอร์ (NFR-1.3, NFR-2.3)
///
/// [locate] คืน null เมื่อรับสัญญาณ GPS ไม่ได้ เช่น ในชั้นใต้ดิน รูปนั้นเก็บได้แต่ไม่มีพิกัด
/// ถ้าพิกัดมาจากแอปจำลองตำแหน่ง รูปถูกทิ้งทันที
Future<Shot> takeSitePhoto({required DateTime Function() now, required Future<Uint8List> Function() shoot, required Future<Fix?> Function() locate}) async {
  final takenAt = now();
  final (bytes, fix) = await (shoot(), locate()).wait;
  if (fix != null && fix.isMocked) throw PhotoBlockedException('ตรวจพบการจำลองตำแหน่ง (Mock Location) โปรดปิดแล้วถ่ายใหม่');
  return Shot(bytes: bytes, takenAt: takenAt, latitude: fix?.latitude, longitude: fix?.longitude);
}
