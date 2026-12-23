import 'dart:typed_data';

import 'models.dart';
import 'pct.dart';
import 'qty.dart';

enum DraftState {
  /// ผู้ใช้ยังแก้อยู่
  editing,

  /// ผู้ใช้กดส่งแล้ว รอขึ้นระบบ
  queued,
}

/// เอกสารที่ยังอยู่บนเครื่อง ตามที่ NFR-1.1 ให้ทำออฟไลน์ได้: รายงานประจำวันและใบรับของ
sealed class LocalDoc {
  LocalDoc({required this.id, this.capture});

  LocalDoc.fromJson(Json j) : id = j['id'] as String, capture = j['capture'] as Json?, state = DraftState.values.byName(j['state'] as String), problem = j['problem'] as String?;

  static LocalDoc parse(Json j) => j['kind'] == ReceiptDraft.kind ? ReceiptDraft.fromJson(j) : Draft.fromJson(j);

  final String id;

  /// เวลาจากเครื่องตอนเริ่มบันทึก เป็น null เมื่อดึงรายงานที่ถูกส่งกลับมาแก้
  final Json? capture;
  DraftState state = DraftState.editing;
  String? problem;

  /// คำขอสร้างอาจถึงเซิร์ฟเวอร์แล้วโดยที่เครื่องไม่ได้คำตอบ และเอกสารชนิดนี้แก้บนระบบไม่ได้
  bool get locked => false;

  Json toJson() => {'id': id, 'capture': capture, 'state': state.name, 'problem': problem};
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
class Draft extends LocalDoc {
  Draft({required super.id, required this.projectId, required this.projectCode, required this.projectName, required this.reportDate, super.capture, this.serverVersion});

  Draft.fromJson(super.j)
    : projectId = j['projectId'] as String,
      projectCode = j['projectCode'] as String,
      projectName = j['projectName'] as String,
      reportDate = j['reportDate'] as String,
      weather = j['weather'] as String,
      manpower = j['manpower'] as int?,
      obstacles = j['obstacles'] as String,
      note = j['note'] as String,
      entries = listOf(j['entries'], DraftEntry.fromJson),
      serverVersion = j['serverVersion'] as int?,
      sentContent = j['sentContent'] as String?,
      super.fromJson();

  final String projectId;
  final String projectCode;
  final String projectName;
  String reportDate;
  String weather = '';
  int? manpower;
  String obstacles = '';
  String note = '';
  List<DraftEntry> entries = [];

  /// version บนเซิร์ฟเวอร์ เป็น null เมื่อยังไม่เคยขึ้นระบบ
  int? serverVersion;

  /// เนื้อหาที่เซิร์ฟเวอร์รับแล้ว ใช้ข้ามการส่งซ้ำเมื่อลองใหม่
  String? sentContent;

  @override
  Json toJson() => {
    ...super.toJson(), 'projectId': projectId, 'projectCode': projectCode, 'projectName': projectName, 'reportDate': reportDate, //
    'weather': weather, 'manpower': manpower, 'obstacles': obstacles, 'note': note, 'entries': [for (final e in entries) e.toJson()],
    'serverVersion': serverVersion, 'sentContent': sentContent,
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

class ReceiptDraftLine {
  ReceiptDraftLine({required this.poLineId, required this.itemCode, required this.itemName, required this.unit, required this.maxQty, this.qty = const Qty(0)});

  ReceiptDraftLine.fromJson(Json j)
    : poLineId = j['poLineId'] as String,
      itemCode = j['itemCode'] as String,
      itemName = j['itemName'] as String,
      unit = j['unit'] as String,
      maxQty = Qty.parse(j['maxQty'] as String),
      qty = Qty.parse(j['qty'] as String);

  final String poLineId;
  final String itemCode;
  final String itemName;
  final String unit;

  /// รับเพิ่มได้ตาม PO ที่โหลดล่าสุด รวมค่าที่ยอมให้เกิน เซิร์ฟเวอร์ตรวจกับยอดจริงอีกครั้ง
  Qty maxQty;
  Qty qty;

  bool get exceeds => qty > maxQty;

  Json toJson() => {'poLineId': poLineId, 'itemCode': itemCode, 'itemName': itemName, 'unit': unit, 'maxQty': maxQty.text, 'qty': qty.text};
}

/// ฉบับร่างรับของตาม PO (NFR-1.2) ไม่มีราคา เพราะสโตร์สนามไม่มีสิทธิ์เห็น (SRS 2.2)
class ReceiptDraft extends LocalDoc {
  ReceiptDraft({
    required super.id,
    required super.capture,
    required this.poId,
    required this.poDocNo,
    required this.vendorName,
    required this.warehouseName,
    required this.substitute,
    required this.documentDate,
    required this.lines,
  });

  ReceiptDraft.fromJson(super.j)
    : poId = j['poId'] as String,
      poDocNo = j['poDocNo'] as String,
      vendorName = j['vendorName'] as String,
      warehouseName = j['warehouseName'] as String,
      substitute = j['substitute'] as bool,
      documentDate = j['documentDate'] as String,
      deliveryNoteNo = j['deliveryNoteNo'] as String,
      substituteReason = j['substituteReason'] as String,
      note = j['note'] as String,
      lines = listOf(j['lines'], ReceiptDraftLine.fromJson),
      offline = j['offline'] as bool,
      tried = j['tried'] as bool,
      posted = j['posted'] as bool,
      super.fromJson();

  static const kind = 'receipt';

  final String poId;
  final String poDocNo;
  final String vendorName;
  final String warehouseName;

  /// ผู้ใช้รับแทนผู้รับปกติ ต้องให้เหตุผลตามทางเลือกสำรองของ SOD-02
  final bool substitute;
  final String documentDate;
  String deliveryNoteNo = '';
  String substituteReason = '';
  String note = '';
  final List<ReceiptDraftLine> lines;

  /// ส่งไม่ได้ทันทีตอนกดส่ง ส่วนที่เกิน PO จึงเข้าคิวให้ PM ตรวจแทนการถูกปฏิเสธ
  bool offline = false;
  bool tried = false;

  /// ใบรับขึ้นระบบแล้ว เหลือเฉพาะรูป
  bool posted = false;

  @override
  bool get locked => tried;

  @override
  Json toJson() => {
    ...super.toJson(), 'kind': kind, 'poId': poId, 'poDocNo': poDocNo, 'vendorName': vendorName, 'warehouseName': warehouseName, //
    'substitute': substitute, 'documentDate': documentDate, 'deliveryNoteNo': deliveryNoteNo, 'substituteReason': substituteReason, 'note': note,
    'lines': [for (final l in lines) l.toJson()], 'offline': offline, 'tried': tried, 'posted': posted,
  };

  /// คำขอตาม ReceiptInput
  Json content() => {
    'id': id, 'poId': poId, 'kind': 'RECEIPT', 'deliveryNoteNo': deliveryNoteNo.trim(), 'documentDate': documentDate, 'note': note.trim(), //
    'substituteReason': substituteReason.trim(), 'offline': offline, 'capture': capture,
    'lines': [
      for (final l in lines)
        if (l.qty.units > 0) {'poLineId': l.poLineId, 'qty': l.qty.text},
    ],
  };

  List<String> problems(List<DraftPhoto> photos, {required bool online}) => [
    if (deliveryNoteNo.trim().isEmpty) 'ใส่เลขที่ใบส่งของ',
    if (substitute && substituteReason.trim().isEmpty) 'ใส่เหตุผลที่รับของแทน',
    if (!lines.any((l) => l.qty.units > 0)) 'ใส่จำนวนที่รับอย่างน้อย 1 รายการ',
    if (online)
      for (final l in lines)
        if (l.exceeds) '${l.itemName}: รับเพิ่มได้ไม่เกิน ${l.maxQty.text} ${l.unit}',
    if (photos.isEmpty) 'ถ่ายรูปของที่รับหรือใบส่งของอย่างน้อย 1 รูป',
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
