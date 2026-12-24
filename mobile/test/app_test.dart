import 'dart:convert';
import 'dart:io';
import 'dart:ui' as ui;

import 'package:ecms_mobile/data/api.dart';
import 'package:ecms_mobile/data/app_state.dart';
import 'package:ecms_mobile/ui/app.dart';
import 'package:ecms_mobile/ui/project_page.dart';
import 'package:flutter/rendering.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:material_ui/material_ui.dart';

import 'fakes.dart';
import 'orders.dart';

/// เดินเส้นทางหลักทั้งแอปกับ API จริงที่มีข้อมูลตัวอย่าง (make api) ใช้กล้องและ biometric จำลอง ข้ามเมื่อไม่ได้ตั้ง TEST_API_URL
final String? _url = Platform.environment['TEST_API_URL'];

/// โฟลเดอร์เก็บภาพหน้าจอ ไม่ตั้งก็ไม่เก็บ
final String? _shots = Platform.environment['SCREENSHOT_DIR'];

class _Switch extends http.BaseClient {
  final _inner = http.Client();
  bool down = false;
  @override
  Future<http.StreamedResponse> send(http.BaseRequest request) => down ? throw const SocketException('test') : _inner.send(request);
}

/// เวลาเดินจริงและต่อเครือข่ายจริง ต่างจาก binding ปกติของเทสต์
class _LiveBinding extends LiveTestWidgetsFlutterBinding {
  @override
  bool get overrideHttpClient => false;
}

Future<void> _loadFonts() async {
  for (final f in jsonDecode(await rootBundle.loadString('FontManifest.json')) as List) {
    final font = f as Map<String, dynamic>;
    final loader = FontLoader(font['family'] as String);
    for (final a in font['fonts'] as List) {
      loader.addFont(rootBundle.load((a as Map<String, dynamic>)['asset'] as String));
    }
    await loader.load();
  }
}

void main() {
  _LiveBinding();
  setUpAll(_loadFonts);

  for (final brightness in Brightness.values) {
    testWidgets('engineer reports offline and PM approves (${brightness.name})', (tester) async {
      await tester.binding.setSurfaceSize(const Size(412, 892));
      tester.platformDispatcher.platformBrightnessTestValue = brightness;
      addTearDown(tester.platformDispatcher.clearAllTestValues);
      final dir = Directory.systemTemp.createTempSync('ecms');
      addTearDown(() => dir.deleteSync(recursive: true));
      final photo = await tester.runAsync(_photo);
      final network = _Switch(), clock = FakeClock();
      final state = AppState(fakeDevice(dir.path, clock: clock, nextPhoto: () => photo!), Api(Uri.parse(_url!), network), devLogin: true);
      final boundary = GlobalKey();
      await tester.pumpWidget(
        RepaintBoundary(
          key: boundary,
          child: EcmsApp(state: state),
        ),
      );
      await state.start();

      Future<void> until(Finder f) async {
        for (var i = 0; i < 100 && f.evaluate().isEmpty; i++) {
          await tester.pump(const Duration(milliseconds: 100));
        }
        await tester.pumpAndSettle();
        expect(f, findsWidgets);
      }

      Future<void> tap(String text) async {
        await until(find.text(text));
        await tester.ensureVisible(find.text(text).last);
        await tester.pumpAndSettle();
        await tester.tap(find.text(text).last);
        await tester.pumpAndSettle();
      }

      Future<void> shot(String name) async {
        if (_shots == null) return;
        await tester.pump(const Duration(milliseconds: 300));
        final image = await (boundary.currentContext!.findRenderObject()! as RenderRepaintBoundary).toImage(pixelRatio: 2);
        final png = await image.toByteData(format: ui.ImageByteFormat.png);
        File('$_shots/$name-${brightness.name}.png').writeAsBytesSync(png!.buffer.asUint8List());
      }

      await until(find.text('สมศักดิ์ ลงพื้นที่'));
      await shot('1-login');
      await tap('สมศักดิ์ ลงพื้นที่');
      await until(find.text('อาคารสำนักงานตัวอย่าง A'));
      await shot('2-projects');
      await tap('อาคารสำนักงานตัวอย่าง A');
      await until(find.text('เขียนรายงานประจำวัน'));
      await shot('3-project');

      network.down = true;
      await tap('เขียนรายงานประจำวัน');
      await tap('ส่งให้ PM อนุมัติ');
      expect(find.textContaining('เพิ่มความคืบหน้าอย่างน้อย 1 งาน'), findsOneWidget);
      await tap('เลือกงานที่คืบหน้า');
      await until(find.text('ปิด'));
      await shot('4-pick-task');
      final task = find.descendant(of: find.byType(BottomSheet), matching: find.byType(TaskRow));
      await tester.tap(task.first);
      await tester.pumpAndSettle();
      await tap('+5');
      await tap('ส่งให้ PM อนุมัติ');
      expect(find.textContaining('ต้องมีรูปถ่ายอย่างน้อย 1 รูป'), findsOneWidget);
      await shot('5-missing-photo');
      await tester.ensureVisible(find.text('ถ่ายรูป').first);
      await tester.tap(find.text('ถ่ายรูป').first);
      await tester.pumpAndSettle();
      await tester.enterText(find.widgetWithText(TextFormField, 'บันทึก'), 'ทดสอบเส้นทางหลัก ${brightness.name}');
      await tester.enterText(find.widgetWithText(TextFormField, 'แรงงาน (คน)'), '24');
      await tester.enterText(find.widgetWithText(TextFormField, 'สภาพอากาศ'), 'แดดจัด');
      FocusManager.instance.primaryFocus?.unfocus();
      await tester.ensureVisible(find.text('รายงานประจำวัน').first);
      await tester.drag(find.byType(SingleChildScrollView).first, const Offset(0, 2000));
      await tester.pumpAndSettle();
      await shot('6-draft');
      await tap('ส่งให้ PM อนุมัติ');
      await until(find.textContaining('มี 1 รายการรอส่ง'));
      await tester.pump(const Duration(seconds: 5)); // รอข้อความแจ้งด้านล่างหาย
      await tester.tap(find.byType(BackButton));
      await tester.pumpAndSettle();
      await tap('รายงาน');
      await until(find.text('รอส่ง'));
      await shot('7-queued-offline');

      final id = state.store.drafts().single.id;
      network.down = false;
      await state.syncNow();
      await tester.pumpAndSettle();
      expect(state.store.drafts(), isEmpty);
      await until(find.text('รอ PM อนุมัติ'));
      await shot('8-sent');

      clock.advance(const Duration(minutes: 31));
      final unlocker = state.device.unlocker as FakeUnlocker..allow = false;
      await state.resumed();
      await until(find.text('แอปถูกล็อกอยู่'));
      await shot('9-locked');
      expect(find.text('รอ PM อนุมัติ'), findsNothing);
      unlocker.allow = true;
      await tap('ปลดล็อก');
      await until(find.text('รอ PM อนุมัติ'));

      await state.logout();
      await tap('กิตติ ชัยวงศ์');
      await tap('อนุมัติ');
      await until(find.textContaining('สมศักดิ์ ลงพื้นที่'));
      await shot('a-inbox');
      await tester.ensureVisible(find.textContaining('สมศักดิ์ ลงพื้นที่').last);
      await tester.pumpAndSettle();
      await tester.tap(find.textContaining('สมศักดิ์ ลงพื้นที่').last);
      await until(find.text('ทดสอบเส้นทางหลัก ${brightness.name}'));
      await shot('b-report');
      await tester.scrollUntilVisible(find.text('ไม่อนุมัติ'), 300, scrollable: find.byType(Scrollable).last);
      await tester.pumpAndSettle();
      network.down = true;
      state.api.online.value = false;
      await tester.pumpAndSettle();
      expect(find.text('อนุมัติเอกสารได้เฉพาะตอนออนไลน์'), findsOneWidget);
      expect(tester.widget<FilledButton>(find.widgetWithText(FilledButton, 'อนุมัติ')).onPressed, isNull);
      network.down = false;
      state.api.online.value = true;
      await tester.pumpAndSettle();
      await shot('c-decide');
      await tester.tap(find.widgetWithText(FilledButton, 'อนุมัติ'));
      await until(find.text('อนุมัติแล้ว'));
      final saved = await state.api.get('/api/v1/daily-reports/$id') as Map<String, dynamic>;
      expect(saved['status'], 'APPROVED');

      // สโตร์สนามรับของที่จุดไม่มีสัญญาณ
      await state.logout();
      await approvedOrder(Uri.parse(_url!), qty: 1200);
      await tap('บุญมี เก็บของ');
      await tester.runAsync(() => state.prepared);
      network.down = true;
      await tap('รับของ');
      await until(find.text('รอรับของ'));
      await shot('d-orders');
      await tester.tap(find.textContaining('กระเบื้องแกรนิตโต้').first);
      await until(find.text('ตรวจรับของ'));
      await tester.pump(const Duration(seconds: 5)); // รอข้อความแจ้งด้านล่างหาย
      await tester.pumpAndSettle();
      await tap('รับของ');
      expect(find.textContaining('ใส่เลขที่ใบส่งของ'), findsOneWidget);
      await tester.enterText(find.widgetWithText(TextFormField, 'เลขที่ใบส่งของ'), 'DN-2569/118');
      await tester.enterText(find.widgetWithText(TextField, 'จำนวนที่รับ'), '1300');
      await tester.pumpAndSettle();
      expect(find.textContaining('เกินที่รับได้'), findsOneWidget);
      FocusManager.instance.primaryFocus?.unfocus();
      await tap('ถ่ายรูป');
      await shot('e-receipt-draft');
      final receipt = state.store.receiptDrafts().single.id;
      await tap('รับของ');
      await until(find.textContaining('ส่วนเกินจะรอผู้จัดการตรวจ'));
      await shot('f-confirm');
      await tester.tap(find.widgetWithText(TextButton, 'รับของ'));
      await until(find.text('รอส่ง'));
      await tester.pump(const Duration(seconds: 5));
      await shot('g-receipt-queued');
      network.down = false;
      await state.syncNow();
      expect(state.store.documents(), isEmpty);
      await tap('มีส่วนเกินรอตรวจ');
      await until(find.text('ส่วนที่รับเกิน PO'));
      await shot('h-receipt');
      expect((await state.api.get('/api/v1/goods-receipts/$receipt') as Map<String, dynamic>)['status'], 'EXCEPTION');
      await tester.pumpWidget(const SizedBox());
      state.dispose();
    }, skip: _url == null);
  }
}

Future<Uint8List> _photo() async {
  final file = Platform.environment['TEST_PHOTO'];
  if (file != null) return File(file).readAsBytesSync();
  final recorder = ui.PictureRecorder();
  final canvas = Canvas(recorder)..drawColor(const Color(0xff9db4c0), BlendMode.src);
  canvas.drawRect(const Rect.fromLTWH(0, 170, 400, 130), Paint()..color = const Color(0xff8d7b68));
  for (var i = 0; i < 5; i++) {
    canvas.drawRect(Rect.fromLTWH(30.0 + i * 80, 60, 16, 140), Paint()..color = const Color(0xff5c5f61));
  }
  canvas.drawRect(const Rect.fromLTWH(20, 50, 350, 16), Paint()..color = const Color(0xff6f7375));
  final png = await (await recorder.endRecording().toImage(400, 300)).toByteData(format: ui.ImageByteFormat.png);
  return png!.buffer.asUint8List();
}
