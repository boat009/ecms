/// ชนิดข้อมูลจาก api/openapi.yaml เฉพาะที่แอปใช้ test/contract_test.dart ตรวจว่ายังตรงกับสเปก
library;

import 'pct.dart';

typedef Json = Map<String, dynamic>;

List<T> listOf<T>(dynamic value, T Function(Json) parse) => [for (final j in value as List) parse(j as Json)];

class MobileSession {
  MobileSession.fromJson(Json j) : token = j['token'] as String, unlockKey = j['unlockKey'] as String;
  final String token;
  final String unlockKey;
}

class DevUser {
  DevUser.fromJson(Json j) : id = j['id'] as String, name = j['name'] as String, role = j['role'] as String;
  final String id;
  final String name;
  final String role;
}

class Me {
  Me.fromJson(Json j)
    : id = j['id'] as String,
      name = j['name'] as String,
      roleCodes = [for (final r in j['roles'] as List) (r as Json)['code'] as String],
      roleNames = [for (final r in j['roles'] as List) (r as Json)['name'] as String],
      permissions = {for (final e in (j['permissions'] as Json).entries) e.key: (e.value as List).cast<String>()},
      hidesCost = j['hidesCost'] as bool;
  final String id;
  final String name;
  final List<String> roleCodes;
  final List<String> roleNames;
  final Map<String, List<String>> permissions;
  final bool hidesCost;

  /// เฉพาะวิศวกรสนามและโฟร์แมนบันทึกรายงานได้ เซิร์ฟเวอร์ตรวจซ้ำว่าอยู่ในทีมของโครงการ (FR-2.2)
  bool get canReport => roleCodes.contains('SITE_ENGINEER') || roleCodes.contains('FOREMAN');
  bool get canApprove => permissions.values.any((a) => a.contains('APPROVE'));
  bool can(String resource, String action) => permissions[resource]?.contains(action) ?? false;
}

class PlanTask {
  PlanTask.fromJson(Json j)
    : id = j['id'] as String,
      wbsCode = j['wbsCode'] as String,
      name = j['name'] as String,
      plannedStart = j['plannedStart'] as String,
      plannedFinish = j['plannedFinish'] as String,
      isCritical = j['isCritical'] as bool,
      isLate = j['isLate'] as bool,
      physicalPct = Pct.parse(j['physicalPct'] as String),
      plannedPct = Pct.parse(j['plannedPct'] as String);
  final String id;
  final String wbsCode;
  final String name;
  final String plannedStart;
  final String plannedFinish;
  final bool isCritical;
  final bool isLate;
  final Pct physicalPct;
  final Pct plannedPct;
}

class SiteProject {
  SiteProject.fromJson(Json j)
    : id = j['id'] as String,
      code = j['code'] as String,
      name = j['name'] as String,
      status = j['status'] as String,
      pm = j['pm'] as String?,
      deliveryDate = j['deliveryDate'] as String?,
      hasPlan = j['baselineId'] != null,
      physicalPct = Pct.parse(j['physicalPct'] as String),
      plannedPct = Pct.parse(j['plannedPct'] as String),
      lateTasks = j['lateTasks'] as int,
      tasks = listOf(j['tasks'], PlanTask.fromJson);
  final String id;
  final String code;
  final String name;
  final String status;
  final String? pm;
  final String? deliveryDate;
  final bool hasPlan;
  final Pct physicalPct;
  final Pct plannedPct;
  final int lateTasks;
  final List<PlanTask> tasks;
}

class ReportSummary {
  ReportSummary.fromJson(Json j)
    : id = j['id'] as String,
      docNo = j['docNo'] as String,
      projectId = j['projectId'] as String,
      projectCode = j['projectCode'] as String,
      projectName = j['projectName'] as String,
      reportDate = j['reportDate'] as String,
      taskCount = j['taskCount'] as int,
      photoCount = j['photoCount'] as int,
      delayedSync = j['delayedSync'] as bool,
      clockSuspect = j['clockSuspect'] as bool,
      status = j['status'] as String,
      createdBy = j['createdBy'] as String;
  final String id;
  final String docNo;
  final String projectId;
  final String projectCode;
  final String projectName;
  final String reportDate;
  final int taskCount;
  final int photoCount;
  final bool delayedSync;
  final bool clockSuspect;
  final String status;
  final String createdBy;
}

class ReportEntry {
  ReportEntry.fromJson(Json j)
    : taskId = j['taskId'] as String,
      wbsCode = j['wbsCode'] as String,
      name = j['name'] as String,
      previousPct = Pct.parse(j['previousPct'] as String),
      newPct = Pct.parse(j['newPct'] as String),
      reason = j['reason'] as String?;
  final String taskId;
  final String wbsCode;
  final String name;
  final Pct previousPct;
  final Pct newPct;
  final String? reason;
}

class ReportPhoto {
  ReportPhoto.fromJson(Json j)
    : id = j['id'] as String,
      taskId = j['taskId'] as String?,
      latitude = (j['latitude'] as num?)?.toDouble(),
      longitude = (j['longitude'] as num?)?.toDouble(),
      deviceCapturedAt = DateTime.parse(j['deviceCapturedAt'] as String),
      delayedSync = j['delayedSync'] as bool,
      clockSuspect = j['clockSuspect'] as bool;
  final String id;
  final String? taskId;
  final double? latitude;
  final double? longitude;
  final DateTime deviceCapturedAt;
  final bool delayedSync;
  final bool clockSuspect;
}

class Report extends ReportSummary {
  Report.fromJson(super.j)
    : weather = j['weather'] as String?,
      manpower = j['manpower'] as int?,
      obstacles = j['obstacles'] as String?,
      note = j['note'] as String?,
      serverSyncedAt = DateTime.parse(j['serverSyncedAt'] as String),
      version = j['version'] as int,
      canEdit = j['canEdit'] as bool,
      entries = listOf(j['entries'], ReportEntry.fromJson),
      photos = listOf(j['photos'], ReportPhoto.fromJson),
      route = j['route'] == null ? null : ApprovalRoute.fromJson(j['route'] as Json),
      super.fromJson();
  final String? weather;
  final int? manpower;
  final String? obstacles;
  final String? note;
  final DateTime serverSyncedAt;
  final int version;
  final bool canEdit;
  final List<ReportEntry> entries;
  final List<ReportPhoto> photos;
  final ApprovalRoute? route;
}

class InboxItem {
  InboxItem.fromJson(Json j)
    : docId = j['docId'] as String,
      docType = j['docType'] as String,
      docNo = j['docNo'] as String,
      title = j['title'] as String,
      project = j['project'] as String?,
      amount = j['amount'] as String?,
      tags = (j['tags'] as List).cast<String>(),
      requester = j['requester'] as String,
      onBehalfOf = j['onBehalfOf'] as String?,
      waitingFrom = DateTime.parse(j['waitingFrom'] as String);
  final String docId;
  final String docType;
  final String docNo;
  final String title;
  final String? project;
  final String? amount;
  final List<String> tags;
  final String requester;
  final String? onBehalfOf;
  final DateTime waitingFrom;
}

class ApprovalSlot {
  ApprovalSlot.fromJson(Json j)
    : step = j['step'] as int,
      role = j['role'] as String,
      approver = j['approver'] as String,
      status = j['status'] as String,
      decidedBy = j['decidedBy'] as String?,
      comment = j['comment'] as String?,
      decidedAt = j['decidedAt'] == null ? null : DateTime.parse(j['decidedAt'] as String);
  final int step;
  final String role;
  final String approver;
  final String status;
  final String? decidedBy;
  final String? comment;
  final DateTime? decidedAt;
}

class ApprovalRoute {
  ApprovalRoute.fromJson(Json j)
    : id = j['id'] as String,
      toaCode = j['toaCode'] as String,
      round = j['round'] as int,
      tags = (j['tags'] as List).cast<String>(),
      canDecide = j['canDecide'] as bool,
      slots = listOf(j['slots'], ApprovalSlot.fromJson);
  final String id;
  final String toaCode;
  final int round;
  final List<String> tags;
  final bool canDecide;
  final List<ApprovalSlot> slots;
}

class RequisitionLine {
  RequisitionLine.fromJson(Json j)
    : itemCode = j['itemCode'] as String,
      itemName = j['itemName'] as String,
      unit = j['unit'] as String,
      qty = j['qty'] as String,
      amount = j['amount'] as String?;
  final String itemCode;
  final String itemName;
  final String unit;
  final String qty;
  final String? amount;
}

class Requisition {
  Requisition.fromJson(Json j)
    : docNo = j['docNo'] as String,
      projectCode = j['projectCode'] as String,
      wbsCode = j['wbsCode'] as String,
      wbsName = j['wbsName'] as String,
      purpose = j['purpose'] as String,
      neededBy = j['neededBy'] as String,
      total = j['total'] as String?,
      status = j['status'] as String,
      createdBy = j['createdBy'] as String,
      lines = listOf(j['lines'], RequisitionLine.fromJson),
      route = j['route'] == null ? null : ApprovalRoute.fromJson(j['route'] as Json);
  final String docNo;
  final String projectCode;
  final String wbsCode;
  final String wbsName;
  final String purpose;
  final String neededBy;
  final String? total;
  final String status;
  final String createdBy;
  final List<RequisitionLine> lines;
  final ApprovalRoute? route;
}
