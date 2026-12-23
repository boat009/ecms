/// เปอร์เซ็นต์ทศนิยม 2 ตำแหน่ง เก็บเป็นจำนวนเต็มของ 0.01% เพื่อไม่ให้คลาดเคลื่อนแบบ double
extension type const Pct(int hundredths) {
  static final _pattern = RegExp(r'^(\d{1,3})(?:\.(\d*))?$');

  /// คืน null เมื่อไม่ใช่ตัวเลข 0 ถึง 100 หรือมีทศนิยมเกิน 2 ตำแหน่ง
  static Pct? tryParse(String text) {
    final m = _pattern.firstMatch(text.trim());
    if (m == null) return null;
    final fraction = (m[2] ?? '').replaceFirst(RegExp(r'0+$'), '');
    if (fraction.length > 2) return null;
    final value = int.parse(m[1]!) * 100 + int.parse(fraction.padRight(2, '0'));
    return value > 10000 ? null : Pct(value);
  }

  static Pct parse(String text) => tryParse(text) ?? (throw FormatException('percent', text));

  double get fraction => hundredths / 10000;

  String get text {
    final whole = hundredths ~/ 100, rest = hundredths % 100;
    if (rest == 0) return '$whole';
    return '$whole.${rest.toString().padLeft(2, '0')}'.replaceFirst(RegExp(r'0$'), '');
  }

  Pct step(int percent) => Pct((hundredths + percent * 100).clamp(0, 10000));
  bool operator <(Pct other) => hundredths < other.hundredths;
}
