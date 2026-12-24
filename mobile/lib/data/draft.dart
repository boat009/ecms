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

/// เอกสารที่ยังอยู่บนเครื่อง ทุกการแก้ไขบันทึกทันที รูปที่ถ่ายแล้วจึงไม่หาย
///
/// กดส่งตอนออฟไลน์ได้เฉพาะรายงานประจำวันและใบรับของตาม NFR-1.1 ชนิดอื่นใช้ [AppState.sendOnline]
sealed class LocalDoc {
  LocalDoc({required this.id, this.capture});

  LocalDoc.fromJson(Json j) : id = j['id'] as String, capture = j['capture'] as Json?, state = DraftState.values.byName(j['state'] as String), problem = j['problem'] as String?;

  static LocalDoc parse(Json j) => switch (j['kind']) {
    ReceiptDraft.kind => ReceiptDraft.fromJson(j),
    InspectionDraft.kind => InspectionDraft.fromJson(j),
    SafetyDraft.kind => SafetyDraft.fromJson(j),
    TimesheetDraft.kind => TimesheetDraft.fromJson(j),
    _ => Draft.fromJson(j),
  };

  final String id;

  /// เวลาจากเครื่องตอนเริ่มบันทึก เป็น null เมื่อดึงรายงานที่ถูกส่งกลับมาแก้
  final Json? capture;
  DraftState state = DraftState.editing;
  String? problem;

  /// คำขอสร้างอาจถึงเซิร์ฟเวอร์แล้วโดยที่เครื่องไม่ได้คำตอบ และเอกสารชนิดนี้แก้บนระบบไม่ได้
  bool get locked;

  /// ที่อยู่ของเอกสารชนิดนี้บน API
  String get collection;

  /// id บนระบบ เป็น null เมื่อเซิร์ฟเวอร์เป็นผู้ออก id และยังไม่ตอบ
  String? get serverId => id;

  String get path => '$collection/$serverId';

  /// ข้อความจากเซิร์ฟเวอร์ในคำที่ผู้ใช้รู้ว่าต้องแก้ตรงไหน
  String explain(Map<String, String> fields, String message) => fields.isEmpty ? message : fields.values.join('\n');

  Json toJson() => {'id': id, 'capture': capture, 'state': state.name, 'problem': problem};
}

/// เอกสารที่ขึ้นระบบเป็นฉบับร่าง แก้ได้ แล้วจึงส่งอนุมัติ
sealed class EditableDoc extends LocalDoc {
  EditableDoc({required super.id, super.capture, this.serverVersion});

  EditableDoc.fromJson(super.j) : serverVersion = j['serverVersion'] as int?, sentContent = j['sentContent'] as String?, tried = j['tried'] as bool? ?? false, super.fromJson();

  /// version บนเซิร์ฟเวอร์ เป็น null เมื่อยังไม่เคยขึ้นระบบ
  int? serverVersion;

  /// เนื้อหาที่เซิร์ฟเวอร์รับแล้ว ใช้ข้ามการส่งซ้ำเมื่อลองใหม่
  String? sentContent;
  bool tried = false;

  bool get onServer => serverVersion != null;

  /// เนื้อหาที่แก้ได้
  Json content();
  Json createBody() => content();

  /// จำผลที่เซิร์ฟเวอร์รับ
  void accepted(String id, int version, String encoded) {
    serverVersion = version;
    sentContent = encoded;
  }

  @override
  Json toJson() => {...super.toJson(), 'serverVersion': serverVersion, 'sentContent': sentContent, 'tried': tried};
}

/// เอกสารแก้ได้ที่เซิร์ฟเวอร์ออก id ให้
///
/// ถ้าคำตอบตอนสร้างหายไป ต้องส่งเนื้อหาเดิมด้วย key เดิมจึงจะได้ใบเดิมกลับมา ระหว่างนั้นจึงแก้ไม่ได้
sealed class NumberedDoc extends EditableDoc {
  NumberedDoc({required super.id, super.serverVersion, this.serverId});

  NumberedDoc.fromJson(super.j) : serverId = j['serverId'] as String?, super.fromJson();

  @override
  String? serverId;

  @override
  bool get locked => tried && !onServer;

  @override
  void accepted(String id, int version, String encoded) {
    serverId = id;
    super.accepted(id, version, encoded);
  }

  @override
  Json toJson() => {...super.toJson(), 'serverId': serverId};
}

/// เอกสารที่มีผลทันทีที่เซิร์ฟเวอร์รับ จึงแก้ไม่ได้อีกตั้งแต่เริ่มส่ง จนกว่าเซิร์ฟเวอร์จะตอบว่าไม่รับ
sealed class PostedDoc extends LocalDoc {
  PostedDoc({required super.id, required super.capture});

  PostedDoc.fromJson(super.j) : tried = j['tried'] as bool, posted = j['posted'] as bool, super.fromJson();

  bool tried = false;

  /// เอกสารขึ้นระบบแล้ว เหลือเฉพาะรูป
  bool posted = false;

  @override
  bool get locked => tried;

  String get requestKey => id;
  Json content();

  /// เรียกเมื่อส่งแล้วไม่ได้คำตอบ
  void missedSignal() {}

  @override
  Json toJson() => {...super.toJson(), 'tried': tried, 'posted': posted};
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
class Draft extends EditableDoc {
  Draft({required super.id, required this.projectId, required this.projectCode, required this.projectName, required this.reportDate, super.capture, super.serverVersion});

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
      super.fromJson();

  static const api = '/api/v1/daily-reports';

  @override
  String get collection => api;

  /// แอปออก id เอง ถ้าคำขอสร้างซ้ำ เซิร์ฟเวอร์ตอบ 409 แล้วแก้ใบเดิมต่อได้
  @override
  bool get locked => false;

  final String projectId;
  final String projectCode;
  final String projectName;
  String reportDate;
  String weather = '';
  int? manpower;
  String obstacles = '';
  String note = '';
  List<DraftEntry> entries = [];

  @override
  Json toJson() => {
    ...super.toJson(), 'projectId': projectId, 'projectCode': projectCode, 'projectName': projectName, 'reportDate': reportDate, //
    'weather': weather, 'manpower': manpower, 'obstacles': obstacles, 'note': note, 'entries': [for (final e in entries) e.toJson()],
  };

  @override
  Json createBody() => {'id': id, 'projectId': projectId, ...content(), ...capture!};

  /// เนื้อหาตาม DailyReportContent
  @override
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
class ReceiptDraft extends PostedDoc {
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
      super.fromJson();

  static const kind = 'receipt';
  static const api = '/api/v1/goods-receipts';

  @override
  String get collection => api;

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

  @override
  void missedSignal() => offline = true;

  /// เนื้อหาเปลี่ยนเมื่อกลายเป็นฉบับออฟไลน์ จึงใช้คนละ key ส่วนใบซ้ำกันด้วย id ของเอกสาร
  @override
  String get requestKey => '$id-${offline ? 'offline' : 'online'}';

  @override
  Json toJson() => {
    ...super.toJson(), 'kind': kind, 'poId': poId, 'poDocNo': poDocNo, 'vendorName': vendorName, 'warehouseName': warehouseName, //
    'substitute': substitute, 'documentDate': documentDate, 'deliveryNoteNo': deliveryNoteNo, 'substituteReason': substituteReason, 'note': note,
    'lines': [for (final l in lines) l.toJson()], 'offline': offline,
  };

  /// คำขอตาม ReceiptInput
  @override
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

/// ผลตรวจคุณภาพ (FR-6.1) งานผู้รับเหมาช่วงอ้างสัญญา ส่วนวัสดุอ้าง WBS
class InspectionDraft extends NumberedDoc {
  InspectionDraft({required super.id, super.serverId, super.serverVersion, this.purpose = subconWork});

  InspectionDraft.fromJson(super.j)
    : purpose = j['purpose'] as String,
      projectId = j['projectId'] as String?,
      projectName = j['projectName'] as String,
      contractId = j['contractId'] as String?,
      contractName = j['contractName'] as String,
      wbsId = j['wbsId'] as String?,
      wbsName = j['wbsName'] as String,
      description = j['description'] as String,
      result = j['result'] as String?,
      note = j['note'] as String,
      super.fromJson();

  static const kind = 'inspection';
  static const api = '/api/v1/inspections';
  static const subconWork = 'SUBCON_WORK';
  static const materialSpec = 'MATERIAL_SPEC';

  @override
  String get collection => api;

  String purpose;
  String? projectId;
  String projectName = '';
  String? contractId;
  String contractName = '';
  String? wbsId;
  String wbsName = '';
  String description = '';
  String? result;
  String note = '';

  bool get failed => result == 'FAILED';

  @override
  Json toJson() => {
    ...super.toJson(), 'kind': kind, 'purpose': purpose, 'projectId': projectId, 'projectName': projectName, 'contractId': contractId, 'contractName': contractName, //
    'wbsId': wbsId, 'wbsName': wbsName, 'description': description, 'result': result, 'note': note,
  };

  /// คำขอตาม InspectionInput
  @override
  Json content() => {
    'purpose': purpose, 'projectId': projectId, 'contractId': purpose == subconWork ? contractId : null, 'wbsId': purpose == materialSpec ? wbsId : null, //
    'description': description.trim(), 'result': result, 'note': note.trim(),
  };

  List<String> problems() => [
    if (purpose == subconWork && contractId == null) 'เลือกสัญญาผู้รับเหมาช่วง',
    if (purpose == materialSpec && projectId == null) 'เลือกโครงการ',
    if (purpose == materialSpec && projectId != null && wbsId == null) 'เลือก WBS',
    if (description.trim().isEmpty) 'ใส่งานหรือวัสดุที่ตรวจ',
    if (result == null) 'เลือกผลตรวจ',
    if (failed && note.trim().isEmpty) 'ใส่สิ่งที่ต้องแก้ไข ใช้เปิด NCR',
  ];
}

/// จุดเสี่ยงที่ จป. พบ (FR-6.1) เป็นบันทึก ไม่ต้องอนุมัติ
class SafetyDraft extends PostedDoc {
  SafetyDraft({required super.id, required super.capture, required this.reportDate});

  SafetyDraft.fromJson(super.j)
    : projectId = j['projectId'] as String?,
      projectName = j['projectName'] as String,
      reportDate = j['reportDate'] as String,
      location = j['location'] as String,
      riskLevel = j['riskLevel'] as String?,
      finding = j['finding'] as String,
      actionTaken = j['actionTaken'] as String,
      super.fromJson();

  static const kind = 'safety';
  static const api = '/api/v1/safety-reports';

  @override
  String get collection => api;

  String? projectId;
  String projectName = '';
  String reportDate;
  String location = '';
  String? riskLevel;
  String finding = '';
  String actionTaken = '';

  @override
  Json toJson() => {
    ...super.toJson(), 'kind': kind, 'projectId': projectId, 'projectName': projectName, 'reportDate': reportDate, 'location': location, //
    'riskLevel': riskLevel, 'finding': finding, 'actionTaken': actionTaken,
  };

  /// คำขอตาม SafetyInput
  @override
  Json content() => {
    'id': id, 'projectId': projectId, 'reportDate': reportDate, 'location': location.trim(), 'riskLevel': riskLevel, 'finding': finding.trim(), //
    'actionTaken': actionTaken.trim(), ...capture!,
  };

  List<String> problems() => [
    if (projectId == null) 'เลือกโครงการ',
    if (location.trim().isEmpty) 'ใส่จุดที่พบ',
    if (riskLevel == null) 'เลือกระดับความเสี่ยง',
    if (finding.trim().isEmpty) 'ใส่สิ่งที่พบ',
  ];
}

class TimesheetDraftLine {
  TimesheetDraftLine({required this.workerId, required this.workerName, required this.wbsId, required this.wbsName, required this.hours});

  TimesheetDraftLine.fromJson(Json j)
    : workerId = j['workerId'] as String,
      workerName = j['workerName'] as String,
      wbsId = j['wbsId'] as String,
      wbsName = j['wbsName'] as String,
      hours = Qty.parse(j['hours'] as String);

  final String workerId;
  final String workerName;
  final String wbsId;
  final String wbsName;
  Qty hours;

  Json toJson() => {'workerId': workerId, 'workerName': workerName, 'wbsId': wbsId, 'wbsName': wbsName, 'hours': hours.text};
}

/// เวลาแรงงานและเครื่องจักรหนึ่งวัน (FR-6.2) ไม่มีอัตราค่าจ้างในแอป
class TimesheetDraft extends NumberedDoc {
  TimesheetDraft({required super.id, required this.workDate, super.serverId, super.serverVersion});

  TimesheetDraft.fromJson(super.j)
    : projectId = j['projectId'] as String?,
      projectName = j['projectName'] as String,
      workDate = j['workDate'] as String,
      note = j['note'] as String,
      lines = listOf(j['lines'], TimesheetDraftLine.fromJson),
      super.fromJson();

  static const kind = 'timesheet';
  static const api = '/api/v1/timesheets';
  static const _day = Qty(24 * 10000);

  @override
  String get collection => api;

  String? projectId;
  String projectName = '';
  String workDate;
  String note = '';
  List<TimesheetDraftLine> lines = [];

  Qty get totalHours => Qty(lines.fold(0, (sum, l) => sum + l.hours.units));

  @override
  Json toJson() => {
    ...super.toJson(), 'kind': kind, 'projectId': projectId, 'projectName': projectName, 'workDate': workDate, 'note': note, //
    'lines': [for (final l in lines) l.toJson()],
  };

  /// คำขอตาม TimesheetInput
  @override
  Json content() => {
    'projectId': projectId, 'workDate': workDate, 'note': note.trim(), //
    'lines': [
      for (final l in lines) {'workerId': l.workerId, 'wbsId': l.wbsId, 'hours': l.hours.text},
    ],
  };

  /// เซิร์ฟเวอร์อ้างบรรทัดด้วยลำดับ แต่หน้าจอจัดกลุ่มตาม WBS จึงบอกเป็นชื่อ
  @override
  String explain(Map<String, String> fields, String message) => super.explain({
    for (final MapEntry(:key, :value) in fields.entries)
      key: switch (int.tryParse(RegExp(r'^lines\.(\d+)\.').firstMatch(key)?[1] ?? '')) {
        final i? when i < lines.length => '${lines[i].workerName}: $value',
        _ => value,
      },
  }, message);

  List<String> problems() {
    final names = <String, String>{}, total = <String, int>{};
    for (final l in lines) {
      names[l.workerId] = l.workerName;
      total[l.workerId] = (total[l.workerId] ?? 0) + l.hours.units;
    }
    return [
      if (projectId == null) 'เลือกโครงการ',
      if (lines.isEmpty) 'เพิ่มคนงานหรือเครื่องจักรอย่างน้อย 1 รายการ',
      for (final l in lines)
        if (l.hours.units == 0) '${l.workerName}: ใส่ชั่วโมงทำงาน' else if (l.hours.units % 100 != 0) '${l.workerName}: ชั่วโมงมีทศนิยมได้ไม่เกิน 2 ตำแหน่ง',
      for (final MapEntry(key: id, value: units) in total.entries)
        if (Qty(units) > _day) '${names[id]}: รวมทุก WBS ได้ไม่เกิน 24 ชั่วโมงต่อวัน',
    ];
  }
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
