import 'dart:typed_data';

import 'models.dart';
import 'pct.dart';

enum DraftState {
  /// ผู้ใช้ยังแก้อยู่
  editing,

  /// ผู้ใช้กดส่งแล้ว รอขึ้นระบบ
  queued,
}

class DraftEntry {
  DraftEntry({required this.taskId, required this.wbsCode, required this.name, required this.approvedPct, required this.newPct, this.reason = ''});

  DraftEntry.fromJson(Json j)
    : taskId = j['taskId'] as String,
      wbsCode = j['wbsCode'] as String,
      name = j['name'] as String,
      approvedPct = Pct.parse(j['approvedPct'] as String),
      newPct = Pct.parse(j['newPct'] as String),
      reason = j['reason'] as String;

  final String taskId;
  final String wbsCode;
  final String name;

  /// ค่าที่อนุมัติแล้วตามแผนที่โหลดล่าสุด เซิร์ฟเวอร์ตรวจกับค่าปัจจุบันอีกครั้งตอนส่ง
  Pct approvedPct;
  Pct newPct;
  String reason;

  bool get decreased => newPct < approvedPct;
  bool get changed => newPct.hundredths != approvedPct.hundredths;

  Json toJson() => {'taskId': taskId, 'wbsCode': wbsCode, 'name': name, 'approvedPct': approvedPct.text, 'newPct': newPct.text, 'reason': reason};
}

/// รายงานประจำวันที่ยังอยู่บนเครื่อง
class Draft {
  Draft({required this.id, required this.projectId, required this.projectCode, required this.projectName, required this.reportDate, this.capture, this.serverVersion});

  Draft.fromJson(Json j)
    : id = j['id'] as String,
      projectId = j['projectId'] as String,
      projectCode = j['projectCode'] as String,
      projectName = j['projectName'] as String,
      reportDate = j['reportDate'] as String,
      weather = j['weather'] as String,
      manpower = j['manpower'] as int?,
      obstacles = j['obstacles'] as String,
      note = j['note'] as String,
      entries = listOf(j['entries'], DraftEntry.fromJson),
      capture = j['capture'] as Json?,
      serverVersion = j['serverVersion'] as int?,
      sentContent = j['sentContent'] as String?,
      state = DraftState.values.byName(j['state'] as String),
      problem = j['problem'] as String?;

  final String id;
  final String projectId;
  final String projectCode;
  final String projectName;
  String reportDate;
  String weather = '';
  int? manpower;
  String obstacles = '';
  String note = '';
  List<DraftEntry> entries = [];

  /// เวลาจากเครื่องตอนเริ่มบันทึก เป็น null เมื่อดึงรายงานที่ถูกส่งกลับมาแก้
  final Json? capture;

  /// version บนเซิร์ฟเวอร์ เป็น null เมื่อยังไม่เคยขึ้นระบบ
  int? serverVersion;

  /// เนื้อหาที่เซิร์ฟเวอร์รับแล้ว ใช้ข้ามการส่งซ้ำเมื่อลองใหม่
  String? sentContent;
  DraftState state = DraftState.editing;
  String? problem;

  Json toJson() => {
    'id': id, 'projectId': projectId, 'projectCode': projectCode, 'projectName': projectName, 'reportDate': reportDate, //
    'weather': weather, 'manpower': manpower, 'obstacles': obstacles, 'note': note, 'entries': [for (final e in entries) e.toJson()],
    'capture': capture, 'serverVersion': serverVersion, 'sentContent': sentContent, 'state': state.name, 'problem': problem,
  };

  /// เนื้อหาตาม DailyReportContent
  Json content() => {
    'reportDate': reportDate, 'weather': weather.trim(), 'manpower': manpower, 'obstacles': obstacles.trim(), 'note': note.trim(), //
    'entries': [
      for (final e in entries) {'taskId': e.taskId, 'newPct': e.newPct.text, 'reason': e.reason.trim()},
    ],
  };

  /// กฎเดียวกับที่เซิร์ฟเวอร์ตรวจตอนส่ง (FR-2.2) ตรวจบนเครื่องก่อนเพราะผู้ใช้อาจออฟไลน์
  List<String> problems(List<DraftPhoto> photos) => [
    if (entries.isEmpty && note.trim().isEmpty && obstacles.trim().isEmpty) 'เพิ่มความคืบหน้าอย่างน้อย 1 งาน หรือเขียนบันทึก',
    for (final e in entries) ...[
      if (e.decreased && e.reason.trim().isEmpty) '${e.name}: ความคืบหน้าลดจาก ${e.approvedPct.text}% ต้องระบุเหตุผล',
      if (e.changed && !photos.any((p) => p.taskId == e.taskId)) '${e.name}: ต้องมีรูปถ่ายอย่างน้อย 1 รูป',
    ],
  ];
}

class DraftPhoto {
  const DraftPhoto({required this.id, required this.draftId, required this.sent, this.taskId, this.meta, this.bytes});
  final String id;
  final String draftId;
  final String? taskId;
  final bool sent;

  /// null เมื่อรูปอยู่บนเซิร์ฟเวอร์อย่างเดียว
  final Json? meta;
  final Uint8List? bytes;
}
