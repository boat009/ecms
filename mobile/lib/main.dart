import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:http/http.dart' as http;
import 'package:material_ui/material_ui.dart';

import 'data/api.dart';
import 'data/app_state.dart';
import 'device/native.dart';
import 'ui/app.dart';

const _apiUrl = String.fromEnvironment('API_URL');
const _devLogin = bool.fromEnvironment('DEV_LOGIN');

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();
  final base = Uri.tryParse(_apiUrl);
  if (base == null || !base.hasAuthority || (kReleaseMode && base.scheme != 'https')) {
    throw StateError('build with --dart-define=API_URL=https://...');
  }
  LicenseRegistry.addLicense(() => Stream.fromFuture(rootBundle.loadString('assets/fonts/OFL.txt').then((text) => LicenseEntryWithLineBreaks(const ['IBM Plex Sans Thai'], text))));

  final state = AppState(await nativeDevice(), Api(base, http.Client()), devLogin: _devLogin);
  runApp(EcmsApp(state: state));
  unawaited(state.start());
}
