import 'dart:io';

import 'package:ecms_mobile/data/models.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:yaml/yaml.dart';

/// สร้างตัวอย่างจาก api/openapi.yaml แล้วให้ทุกชนิดข้อมูลของแอปอ่าน ถ้าสเปกเปลี่ยนชื่อหรือชนิดของช่อง เทสต์นี้จะไม่ผ่าน
void main() {
  final spec = loadYaml(File('../api/openapi.yaml').readAsStringSync()) as YamlMap;
  final schemas = ((spec['components'] as YamlMap)['schemas']) as YamlMap;

  dynamic sample(YamlMap s, {required bool nulls}) {
    if (s[r'$ref'] case final String ref) return sample(schemas[ref.split('/').last] as YamlMap, nulls: nulls);
    if (s['allOf'] case final YamlList all) {
      return <String, dynamic>{for (final part in all) ...sample(part as YamlMap, nulls: nulls) as Map<String, dynamic>};
    }
    if (s['anyOf'] case final YamlList any) return nulls ? null : sample(any.first as YamlMap, nulls: nulls);
    if (s['enum'] case final YamlList values) return values.first;
    var type = s['type'];
    if (type is YamlList) {
      if (nulls) return null;
      type = type.first;
    }
    switch (type) {
      case 'object':
        // ช่องที่ไม่บังคับถูกตัดออก แอปจึงต้องไม่พึ่งช่องเหล่านั้น
        final required = (s['required'] as YamlList?)?.toSet() ?? const {};
        return <String, dynamic>{
          for (final p in ((s['properties'] as YamlMap?) ?? YamlMap()).entries)
            if (required.contains(p.key)) p.key as String: sample(p.value as YamlMap, nulls: nulls),
          if (s['additionalProperties'] case final YamlMap extra) 'site_pr': sample(extra, nulls: nulls),
        };
      case 'array':
        return [sample(s['items'] as YamlMap, nulls: nulls)];
      case 'integer':
        return 7;
      case 'number':
        return 13.5;
      case 'boolean':
        return true;
      default:
        return switch (s['format']) {
          'date' => '2026-12-01',
          'date-time' => '2026-12-01T03:00:00Z',
          _ => (s['pattern'] as String?)?.contains(r'\d') ?? false ? '12.5' : 'text',
        };
    }
  }

  for (final (name, parse) in <(String, Object Function(Json))>[
    ('MobileSession', MobileSession.fromJson),
    ('DevUser', DevUser.fromJson),
    ('Me', Me.fromJson),
    ('TimelineProject', SiteProject.fromJson),
    ('DailyReportSummary', ReportSummary.fromJson),
    ('DailyReport', Report.fromJson),
    ('WBS', Wbs.fromJson),
    ('BillableSubcontract', SubconContract.fromJson),
    ('InspectionSummary', InspectionSummary.fromJson),
    ('Inspection', Inspection.fromJson),
    ('SafetySummary', SafetySummary.fromJson),
    ('SafetyReport', SafetyReport.fromJson),
    ('Worker', Worker.fromJson),
    ('TimesheetSummary', TimesheetSummary.fromJson),
    ('Timesheet', Timesheet.fromJson),
    ('InboxItem', InboxItem.fromJson),
    ('Requisition', Requisition.fromJson),
    ('Receivable', Receivable.fromJson),
    ('ReceiptSummary', ReceiptSummary.fromJson),
    ('Receipt', Receipt.fromJson),
  ]) {
    test('$name matches openapi.yaml', () {
      for (final nulls in [false, true]) {
        parse(sample(schemas[name] as YamlMap, nulls: nulls) as Json);
      }
    });
  }
}
