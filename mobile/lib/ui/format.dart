const _months = ['ม.ค.', 'ก.พ.', 'มี.ค.', 'เม.ย.', 'พ.ค.', 'มิ.ย.', 'ก.ค.', 'ส.ค.', 'ก.ย.', 'ต.ค.', 'พ.ย.', 'ธ.ค.'];

/// วันที่แบบ YYYY-MM-DD เป็น พ.ศ. รูปแบบเดียวกับหน้าเว็บ
String formatDate(String iso) {
  final d = DateTime.parse(iso);
  return '${d.day} ${_months[d.month - 1]} ${d.year + 543}';
}

/// เวลาไทยเสมอ ไม่ขึ้นกับเขตเวลาของเครื่อง
String formatDateTime(DateTime at) {
  final d = at.toUtc().add(const Duration(hours: 7));
  return '${d.day} ${_months[d.month - 1]} ${d.year + 543} ${d.hour.toString().padLeft(2, '0')}:${d.minute.toString().padLeft(2, '0')}';
}

String _group(String digits) => digits.replaceAllMapped(RegExp(r'\B(?=(\d{3})+$)'), (_) => ',');

/// จำนวนเงินจาก API เป็นข้อความทศนิยม จัดรูปแบบโดยไม่แปลงเป็น double
String formatBaht(String value) {
  final parts = value.split('.');
  final sign = parts[0].startsWith('-') ? '-' : '';
  final fraction = (parts.length > 1 ? parts[1] : '').padRight(2, '0').substring(0, 2);
  return '$sign${_group(parts[0].replaceFirst('-', ''))}.$fraction';
}

String formatQty(String value) {
  final parts = value.split('.');
  final fraction = parts.length > 1 ? parts[1].replaceFirst(RegExp(r'0+$'), '') : '';
  return _group(parts[0]) + (fraction.isEmpty ? '' : '.$fraction');
}
