import 'package:material_ui/material_ui.dart';

/// สีสถานะ ค่าเดียวกับ frontend/src/styles.css
class Tones extends ThemeExtension<Tones> {
  const Tones({
    required this.muted,
    required this.ok,
    required this.okBg,
    required this.warn,
    required this.warnBg,
    required this.bad,
    required this.badBg,
    required this.bar,
    required this.track,
  });

  final Color muted, ok, okBg, warn, warnBg, bad, badBg, bar, track;

  static const light = Tones(
    muted: Color(0xff566065),
    ok: Color(0xff17653a),
    okBg: Color(0xffe2f2e8),
    warn: Color(0xff8a4a00),
    warnBg: Color(0xfffdeccf),
    bad: Color(0xffb01e1e),
    badBg: Color(0xfffde6e4),
    bar: Color(0xff257de0),
    track: Color(0xffd3d8da),
  );
  static const dark = Tones(
    muted: Color(0xffa6b0b4),
    ok: Color(0xff7fd3a1),
    okBg: Color(0xff1b3325),
    warn: Color(0xfff2bd6b),
    warnBg: Color(0xff3a2b13),
    bad: Color(0xffff9d95),
    badBg: Color(0xff421f1d),
    bar: Color(0xff338ced),
    track: Color(0xff454c50),
  );

  static Tones of(BuildContext context) => Theme.of(context).extension<Tones>()!;

  @override
  Tones copyWith() => this;
  @override
  Tones lerp(Tones? other, double t) => t < 0.5 ? this : other ?? this;
}

ThemeData appTheme(Brightness brightness) {
  final dark = brightness == Brightness.dark;
  final surface = dark ? const Color(0xff1d2022) : Colors.white;
  final background = dark ? const Color(0xff141617) : const Color(0xfff4f4f2);
  final ink = dark ? const Color(0xffeceeef) : const Color(0xff1b2023);
  final line = dark ? const Color(0xff363b3e) : const Color(0xffdcdedc);
  final primary = dark ? const Color(0xfff28a4b) : const Color(0xffc2410c);
  final onPrimary = dark ? const Color(0xff1f1006) : Colors.white;
  final tones = dark ? Tones.dark : Tones.light;
  final scheme = ColorScheme.fromSeed(seedColor: const Color(0xffc2410c), brightness: brightness).copyWith(
    primary: primary,
    onPrimary: onPrimary,
    surface: surface,
    onSurface: ink,
    onSurfaceVariant: tones.muted,
    outline: dark ? const Color(0xff6c767b) : const Color(0xff8b9498),
    outlineVariant: line,
    error: tones.bad,
    secondaryContainer: dark ? const Color(0xff4a2a17) : const Color(0xfffbe3d6),
    onSecondaryContainer: ink,
    surfaceTint: Colors.transparent,
  );
  const button = Size(64, 52); // ใส่ถุงมือกดได้
  final shape = RoundedRectangleBorder(borderRadius: BorderRadius.circular(8));
  const label = TextStyle(fontFamily: 'IBM Plex Sans Thai', fontSize: 16, fontWeight: FontWeight.w600);
  final base = ThemeData(colorScheme: scheme, scaffoldBackgroundColor: background, fontFamily: 'IBM Plex Sans Thai', extensions: [tones]);
  return base.copyWith(
    textTheme: base.textTheme.copyWith(
      headlineSmall: base.textTheme.headlineSmall!.copyWith(fontSize: 22, fontWeight: FontWeight.w600, height: 1.35),
      titleMedium: base.textTheme.titleMedium!.copyWith(fontSize: 17, fontWeight: FontWeight.w600, height: 1.4),
      bodyLarge: base.textTheme.bodyLarge!.copyWith(fontSize: 16, height: 1.5),
      bodyMedium: base.textTheme.bodyMedium!.copyWith(fontSize: 16, height: 1.5),
      bodySmall: base.textTheme.bodySmall!.copyWith(fontSize: 14, height: 1.45, color: tones.muted),
    ),
    appBarTheme: AppBarTheme(
      backgroundColor: surface,
      foregroundColor: ink,
      elevation: 0,
      scrolledUnderElevation: 0,
      shape: Border(bottom: BorderSide(color: line)),
      titleTextStyle: TextStyle(fontFamily: 'IBM Plex Sans Thai', fontSize: 19, fontWeight: FontWeight.w600, color: ink),
    ),
    navigationBarTheme: NavigationBarThemeData(backgroundColor: surface, height: 72),
    bottomSheetTheme: BottomSheetThemeData(backgroundColor: surface),
    dialogTheme: DialogThemeData(backgroundColor: surface),
    dividerTheme: DividerThemeData(color: line, space: 1, thickness: 1),
    filledButtonTheme: FilledButtonThemeData(
      style: FilledButton.styleFrom(minimumSize: button, shape: shape, textStyle: label),
    ),
    outlinedButtonTheme: OutlinedButtonThemeData(
      style: OutlinedButton.styleFrom(
        minimumSize: button,
        shape: shape,
        textStyle: label,
        foregroundColor: ink,
        side: BorderSide(color: scheme.outline),
      ),
    ),
    textButtonTheme: TextButtonThemeData(
      style: TextButton.styleFrom(minimumSize: const Size(48, 48), textStyle: label),
    ),
    inputDecorationTheme: InputDecorationThemeData(
      border: OutlineInputBorder(borderRadius: BorderRadius.circular(8)),
      filled: true,
      fillColor: surface,
      errorMaxLines: 3,
      helperMaxLines: 3,
    ),
  );
}
