/// จำนวนของ ทศนิยมไม่เกิน 4 ตำแหน่ง เก็บเป็นจำนวนเต็มของ 0.0001 เพื่อไม่ให้คลาดเคลื่อนแบบ double
extension type const Qty(int units) {
  static final _pattern = RegExp(r'^(\d{1,14})(?:\.(\d*))?$');

  /// คืน null เมื่อไม่ใช่ตัวเลขที่ไม่ติดลบ หรือมีทศนิยมเกิน 4 ตำแหน่ง
  static Qty? tryParse(String text) {
    final m = _pattern.firstMatch(text.trim());
    if (m == null) return null;
    final fraction = (m[2] ?? '').replaceFirst(RegExp(r'0+$'), '');
    if (fraction.length > 4) return null;
    return Qty(int.parse(m[1]!) * 10000 + int.parse(fraction.padRight(4, '0')));
  }

  static Qty parse(String text) => tryParse(text) ?? (throw FormatException('quantity', text));

  String get text {
    final fraction = (units % 10000).toString().padLeft(4, '0').replaceFirst(RegExp(r'0+$'), '');
    return '${units ~/ 10000}${fraction.isEmpty ? '' : '.$fraction'}';
  }

  bool operator >(Qty other) => units > other.units;
  Qty operator -(Qty other) => Qty(units - other.units);
}
