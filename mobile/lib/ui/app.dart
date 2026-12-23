import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../data/app_state.dart';
import 'home_page.dart';
import 'login_page.dart';
import 'theme.dart';

class EcmsApp extends StatefulWidget {
  const EcmsApp({required this.state, super.key});
  final AppState state;

  @override
  State<EcmsApp> createState() => _EcmsAppState();
}

class _EcmsAppState extends State<EcmsApp> with WidgetsBindingObserver {
  final _navigator = GlobalKey<NavigatorState>();
  String? _userId;

  @override
  void initState() {
    super.initState();
    _userId = widget.state.me?.id;
    widget.state.addListener(_closePagesOfPreviousUser);
    WidgetsBinding.instance.addObserver(this);
  }

  @override
  void dispose() {
    widget.state.removeListener(_closePagesOfPreviousUser);
    WidgetsBinding.instance.removeObserver(this);
    super.dispose();
  }

  void _closePagesOfPreviousUser() {
    final id = widget.state.me?.id;
    if (id == _userId) return;
    _userId = id;
    _navigator.currentState?.popUntil((r) => r.isFirst);
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed) unawaited(widget.state.resumed());
  }

  @override
  Widget build(BuildContext context) => AppScope(
    state: widget.state,
    child: MaterialApp(
      title: 'ECMS หน้างาน',
      debugShowCheckedModeBanner: false,
      theme: appTheme(Brightness.light),
      darkTheme: appTheme(Brightness.dark),
      locale: const Locale('th'),
      supportedLocales: const [Locale('th')],
      localizationsDelegates: GlobalMaterialLocalizations.delegates,
      builder: (context, navigator) => Listener(
        onPointerDown: (_) => unawaited(widget.state.touched()),
        child: _Gate(child: navigator!),
      ),
      navigatorKey: _navigator,
      home: Builder(builder: (context) => HomePage(key: ValueKey(AppScope.of(context).me?.id))),
    ),
  );
}

/// ครอบทุกหน้า เพื่อให้หน้าที่เปิดค้างไว้ยังอยู่หลังปลดล็อก แต่มองไม่เห็นและกดไม่ได้ระหว่างล็อก
class _Gate extends StatelessWidget {
  const _Gate({required this.child});
  final Widget child;

  @override
  Widget build(BuildContext context) {
    final phase = AppScope.of(context).phase;
    final cover = switch (phase) {
      Phase.starting => const Scaffold(body: Center(child: CircularProgressIndicator())),
      Phase.signedOut => const LoginPage(),
      Phase.locked => const LockPage(),
      Phase.active => null,
    };
    return Stack(
      fit: StackFit.expand,
      children: [
        ExcludeFocus(
          excluding: cover != null,
          child: Offstage(offstage: cover != null, child: child),
        ),
        // อยู่นอก Navigator หลัก จึงมี Navigator ของตัวเองให้กล่องยืนยัน
        if (cover != null)
          HeroControllerScope.none(
            child: Navigator(
              key: ValueKey(phase),
              onGenerateRoute: (_) => PageRouteBuilder<void>(pageBuilder: (_, _, _) => cover),
            ),
          ),
      ],
    );
  }
}
