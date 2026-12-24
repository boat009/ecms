import 'dart:async';
import 'dart:convert';
import 'dart:math';

import 'package:crypto/crypto.dart';
import 'package:flutter/widgets.dart';
import 'package:uuid/uuid.dart';

import '../device/device.dart';
import 'api.dart';
import 'clock.dart';
import 'draft.dart';
import 'models.dart';
import 'qty.dart';
import 'store.dart';
import 'sync.dart';

enum Phase { starting, signedOut, locked, active }

/// ข้อมูลที่โหลดล่าสุด [fetchedAt] ไม่เป็น null เมื่อแสดงจากเครื่องเพราะติดต่อเซิร์ฟเวอร์ไม่ได้
class Loaded<T> {
  const Loaded(this.value, {this.fetchedAt});
  final T value;
  final DateTime? fetchedAt;
}

/// สถานะรวมของแอป: การเข้าสู่ระบบ การล็อก ฐานข้อมูล และคิวซิงค์
class AppState extends ChangeNotifier {
  AppState(this.device, this.api, {this.devLogin = false}) : clock = SyncClock(device.clock) {
    api
      ..onUnauthorized = _wakeSession
      ..onServerTime = _onServerTime;
  }

  static const idleLimit = Duration(minutes: 30); // NFR-2.2
  static const _retryEvery = Duration(minutes: 1);
  static const _sessionKey = 'session';
  static const _unlockKey = 'unlock_key';

  final Device device;
  final Api api;

  /// ใช้ผู้ใช้ตัวอย่างของเครื่องพัฒนาแทน SSO เซิร์ฟเวอร์อนุญาตเฉพาะ APP_ENV=development
  final bool devLogin;
  final SyncClock clock;

  Phase phase = Phase.starting;
  Me? me;

  /// session หมดอายุ ยังเขียนรายงานได้ แต่ต้องเข้าสู่ระบบใหม่จึงจะส่งขึ้นระบบ
  bool needsLogin = false;

  Store? _store;
  SyncEngine? _sync;
  String? _userId;
  String? _wakeKey;
  int? _lastTouchMs;
  StreamSubscription<bool>? _network;
  Timer? _timer;

  Store get store => _store!;
  SyncEngine get sync => _sync!;

  Future<void> start() async {
    _network = device.networkChanges.listen((connected) {
      if (!connected) {
        api.online.value = false;
      } else {
        unawaited(syncNow());
      }
    });
    _timer = Timer.periodic(_retryEvery, (_) => unawaited(_tick()));
    final saved = await device.vault.read(_sessionKey);
    if (saved != null) {
      final j = jsonDecode(saved) as Json;
      api.token = j['token'] as String;
      _userId = j['userId'] as String;
      _setPhase(Phase.locked);
    } else {
      _setPhase(Phase.signedOut);
    }
  }

  @override
  void dispose() {
    unawaited(_network?.cancel());
    _timer?.cancel();
    super.dispose();
  }

  void _setPhase(Phase p) {
    phase = p;
    notifyListeners();
  }

  // ---- เข้าสู่ระบบ

  Future<void> loginWithSso() async {
    await _requireDeviceLock();
    final random = Random.secure();
    final verifier = base64UrlEncode([for (var i = 0; i < 32; i++) random.nextInt(256)]).replaceAll('=', '');
    final challenge = base64UrlEncode(sha256.convert(ascii.encode(verifier)).bytes).replaceAll('=', '');
    final back = await device.browser.open(api.base.resolve('/api/v1/auth/login?client=mobile&challenge=$challenge'));
    if (back == null) return;
    final code = back.queryParameters['code'];
    if (code == null) {
      throw UserMessage(back.queryParameters['error'] == 'NO_ACCOUNT' ? 'บัญชีนี้ยังไม่ได้เปิดใช้งานใน ECMS โปรดติดต่อผู้ดูแลระบบ' : 'เข้าสู่ระบบไม่สำเร็จ โปรดลองใหม่');
    }
    await _finishLogin(await api.post('/api/v1/auth/mobile/token', {'code': code, 'verifier': verifier}, retryUnauthorized: false));
  }

  Future<List<DevUser>> devUsers() async => listOf(await api.get('/api/v1/auth/dev-users'), DevUser.fromJson);

  Future<void> loginAsDevUser(String userId, {required bool mfa}) async {
    await _requireDeviceLock();
    await _finishLogin(await api.post('/api/v1/auth/dev-login', {'userId': userId, 'mfa': mfa, 'client': 'MOBILE'}, retryUnauthorized: false));
  }

  /// ไม่มีรหัสล็อกหน้าจอ ใครหยิบเครื่องก็เปิดแอปได้
  Future<void> _requireDeviceLock() async {
    if (!await device.unlocker.isAvailable()) throw UserMessage('โปรดตั้งรหัสล็อกหน้าจอหรือลายนิ้วมือของเครื่องก่อนใช้งาน');
  }

  Future<void> _finishLogin(dynamic json) async {
    final session = MobileSession.fromJson(json as Json);
    api.token = session.token;
    final raw = await api.getText('/api/v1/me');
    final user = Me.fromJson(jsonDecode(raw) as Json);
    if (_userId != user.id) await _closeStore();
    await device.vault.write(_unlockKey, session.unlockKey);
    await device.vault.write(_sessionKey, jsonEncode({'token': session.token, 'userId': user.id}));
    _userId = user.id;
    _wakeKey = session.unlockKey;
    needsLogin = false;
    await _openStore();
    store.writeValue('me', jsonDecode(raw) as Json);
    await _activate(user);
  }

  /// เข้าสู่ระบบใหม่หลัง session หมดอายุ โดยหน้าที่เปิดอยู่และรายงานในเครื่องยังอยู่ครบ
  Future<void> loginAgain() => devLogin ? loginAsDevUser(me!.id, mfa: true) : loginWithSso();

  /// ปลดล็อกด้วย biometric หรือรหัสเครื่อง ใช้ได้ทั้งออฟไลน์และออนไลน์
  Future<bool> unlock() async {
    if (!await device.unlocker.unlock()) return false;
    _wakeKey = await device.vault.read(_unlockKey);
    await _openStore();
    final saved = store.readValue('me');
    if (saved == null) {
      await logout();
      return false;
    }
    await _activate(Me.fromJson(saved as Json));
    unawaited(_refreshMe());
    return true;
  }

  Future<void> _activate(Me user) async {
    me = user;
    _lastTouchMs = (await device.clock.uptime()).elapsedMs;
    _setPhase(Phase.active);
    unawaited(syncNow());
    prepared = _prepareOffline(user);
  }

  Future<void> _refreshMe() async {
    try {
      final raw = await api.getText('/api/v1/me');
      if (phase != Phase.active) return;
      me = Me.fromJson(jsonDecode(raw) as Json);
      store.writeValue('me', jsonDecode(raw) as Json);
      notifyListeners();
    } on AppException {
      // ใช้สิทธิ์ที่จำไว้ต่อ เซิร์ฟเวอร์ตรวจสิทธิ์จริงทุกคำขออยู่แล้ว
    }
  }

  Future<bool>? _waking;

  /// session หลับเมื่อไม่ได้เรียก API นาน เช่น ทำงานออฟไลน์ กุญแจนี้มีในหน่วยความจำเฉพาะหลังปลดล็อก
  Future<bool> _wakeSession() => _waking ??= _wake().whenComplete(() => _waking = null);

  Future<bool> _wake() async {
    final key = _wakeKey;
    if (key == null || phase != Phase.active) return false;
    try {
      await api.post('/api/v1/auth/mobile/unlock', {'unlockKey': key}, retryUnauthorized: false);
      return true;
    } on SessionExpiredException {
      needsLogin = true;
      notifyListeners();
      return false;
    } on AppException {
      return false;
    }
  }

  /// รายงานที่ยังไม่ได้ส่งยังอยู่ในเครื่องแบบเข้ารหัส และกลับมาเมื่อผู้ใช้เดิมเข้าสู่ระบบ
  Future<void> logout() async {
    try {
      await api.post('/api/v1/auth/logout', null, retryUnauthorized: false);
    } on AppException {
      // ออฟไลน์อยู่ session บนเซิร์ฟเวอร์หมดเองใน 30 นาที
    }
    api.token = null;
    await device.vault.delete(_sessionKey);
    await device.vault.delete(_unlockKey);
    await _closeStore(wipeIfEmpty: true);
    me = null;
    _userId = null;
    _wakeKey = null;
    needsLogin = false;
    _setPhase(Phase.signedOut);
  }

  // ---- ล็อกเมื่อไม่ใช้งาน

  /// เรียกทุกครั้งที่ผู้ใช้แตะจอ
  Future<void> touched() async {
    if (phase == Phase.active) _lastTouchMs = (await device.clock.uptime()).elapsedMs;
  }

  Future<void> resumed() async {
    await _lockIfIdle();
    if (phase == Phase.active) unawaited(syncNow());
  }

  Future<void> _tick() async {
    await _lockIfIdle();
    if (phase == Phase.active && pendingCount > 0) await syncNow();
  }

  Future<void> _lockIfIdle() async {
    final last = _lastTouchMs;
    if (phase != Phase.active || last == null) return;
    final now = (await device.clock.uptime()).elapsedMs;
    if (now < last || now - last >= idleLimit.inMilliseconds) lock();
  }

  void lock() {
    _wakeKey = null;
    _setPhase(Phase.locked);
  }

  // ---- ฐานข้อมูลและซิงค์

  Future<void> _openStore() async {
    if (_store != null) return;
    _store = await Store.open(device.vault, device.dataDirectory, _userId!);
    if (clock.anchor != null) {
      store.writeValue('clock', clock.anchor!.toJson());
    } else if (store.readValue('clock') case final Json saved) {
      clock.anchor = ClockAnchor.fromJson(saved);
    }
    _sync = SyncEngine(api, store)..addListener(notifyListeners);
  }

  Future<void> _closeStore({bool wipeIfEmpty = false}) async {
    final s = _store, engine = _sync;
    if (s == null || engine == null) return;
    engine.removeListener(notifyListeners);
    _store = null;
    _sync = null;
    await engine.close();
    if (wipeIfEmpty && s.documents().isEmpty) {
      await s.destroy(device.vault, device.dataDirectory, _userId!);
    } else {
      s.close();
    }
  }

  Future<void> _onServerTime(DateTime serverTime) async {
    final anchor = await clock.synced(serverTime);
    _store?.writeValue('clock', anchor.toJson());
  }

  int get pendingCount => _store?.documents().where((d) => d.state == DraftState.queued).length ?? 0;

  Future<void> syncNow() async {
    if (phase != Phase.active || needsLogin || _sync == null) return;
    await sync.run();
  }

  /// โหลดจากเซิร์ฟเวอร์และเก็บลงเครื่อง ถ้าติดต่อไม่ได้ใช้ฉบับที่เก็บไว้
  Future<Loaded<T>> load<T>(String path, T Function(dynamic json) parse) async {
    try {
      final body = await api.getText(path);
      final value = parse(jsonDecode(body));
      _store?.writeCache(path, body, device.clock.now());
      return Loaded(value);
    } on ApiException {
      rethrow;
    } on AppException {
      final cached = _store?.readCache(path);
      if (cached == null) rethrow;
      return Loaded(parse(jsonDecode(cached.body)), fetchedAt: cached.fetchedAt);
    }
  }

  static const timelinePath = '/api/v1/timeline';

  Future<Loaded<List<SiteProject>>> projects() => load(timelinePath, (j) => listOf(j, SiteProject.fromJson));
  Future<Loaded<List<ReportSummary>>> reports() => load(Draft.api, (j) => listOf(j, ReportSummary.fromJson));

  static const receivablePath = '${ReceiptDraft.api}/receivable-orders';

  Future<Loaded<List<Receivable>>> receivable() => load(receivablePath, (j) => listOf(j, Receivable.fromJson));
  Future<Loaded<List<ReceiptSummary>>> receipts() => load(ReceiptDraft.api, (j) => listOf(j, ReceiptSummary.fromJson));

  Future<Loaded<List<InspectionSummary>>> inspections() => load(InspectionDraft.api, (j) => listOf(j, InspectionSummary.fromJson));
  Future<Loaded<List<SafetySummary>>> safetyReports() => load(SafetyDraft.api, (j) => listOf(j, SafetySummary.fromJson));
  Future<Loaded<List<TimesheetSummary>>> timesheets() => load(TimesheetDraft.api, (j) => listOf(j, TimesheetSummary.fromJson));
  Future<Loaded<List<SubconContract>>> contracts() => load('/api/v1/subcontracts/billable', (j) => listOf(j, SubconContract.fromJson));
  Future<Loaded<List<Worker>>> workers() => load('/api/v1/workers', (j) => listOf(j, Worker.fromJson));
  Future<Loaded<List<Wbs>>> wbs(String projectId) => load('/api/v1/projects/$projectId/wbs', (j) => listOf(j, Wbs.fromJson));

  /// จบเมื่อเก็บข้อมูลที่ต้องใช้ตอนออฟไลน์ครบหรือสัญญาณหลุด
  Future<void> prepared = Future.value();

  /// โหลดไว้ก่อน ผู้ใช้จึงเขียนรายงานและรับของในจุดที่ไม่มีสัญญาณได้ แม้ยังไม่เคยเปิดหน้านั้น
  Future<void> _prepareOffline(Me user) async {
    try {
      if (user.can('timeline', 'READ')) await Future.wait([projects(), reports()]);
      if (user.canReceive) await Future.wait([receivable(), receipts()]);
    } on AppException {
      // โหลดใหม่เมื่อเปิดหน้านั้น
    }
  }

  // ---- ใบรับของบนเครื่อง

  Future<ReceiptDraft> newReceipt(Receivable po) async {
    final d = ReceiptDraft(
      id: const Uuid().v4(),
      capture: await clock.capture(device.clock.now()),
      poId: po.poId,
      poDocNo: po.docNo,
      vendorName: po.vendorName,
      warehouseName: po.warehouseName,
      substitute: po.substitute,
      documentDate: clock.today(),
      lines: [for (final l in po.lines) ReceiptDraftLine(poLineId: l.poLineId, itemCode: l.itemCode, itemName: l.itemName, unit: l.unit, maxQty: l.maxQty)],
    );
    saveDraft(d);
    return d;
  }

  bool get online => api.online.value && !needsLogin;

  void queueReceipt(ReceiptDraft d) {
    d.offline = !online;
    queueDraft(d);
  }

  /// ส่งเอกสารที่ NFR-1.1 ไม่ให้ทำออฟไลน์ คืน false เมื่อไม่มีสัญญาณ โดยฉบับร่างยังอยู่ในเครื่อง
  ///
  /// ถ้าสัญญาณหลุดหลังเริ่มส่ง คิวจะส่งส่วนที่เหลือต่อเอง
  Future<bool> sendOnline(LocalDoc d) async {
    await _refreshMe(); // online เป็นผลของคำขอล่าสุด ซึ่งอาจผ่านมานานแล้ว
    if (!online) return false;
    queueDraft(d);
    return true;
  }

  // ---- ผลตรวจ จุดเสี่ยง และใบลงเวลาบนเครื่อง

  InspectionDraft newInspection() => _opened(InspectionDraft(id: const Uuid().v4()));

  Future<SafetyDraft> newSafety() async => _opened(SafetyDraft(id: const Uuid().v4(), capture: await clock.capture(device.clock.now()), reportDate: clock.today()));

  TimesheetDraft newTimesheet() => _opened(TimesheetDraft(id: const Uuid().v4(), workDate: clock.today()));

  /// ดึงผลตรวจที่ยังแก้ได้มาแก้บนเครื่อง ถ้าดึงไว้แล้วใช้ฉบับบนเครื่อง
  InspectionDraft editInspection(Inspection i) {
    if (_local<InspectionDraft>(i.id) case final existing?) return existing;
    final d = _opened(
      InspectionDraft(id: i.id, serverId: i.id, serverVersion: i.version, purpose: i.purpose)
        ..projectId = i.projectId
        ..projectName = i.projectName
        ..contractId = i.contractId
        ..contractName = [?i.contractDocNo, ?i.vendorName].join(' ')
        ..wbsId = i.wbsId
        ..wbsName = i.wbsCode ?? ''
        ..description = i.description
        ..result = i.result
        ..note = i.note,
    );
    for (final p in i.photos) {
      store.addPhoto(DraftPhoto(id: p.id, draftId: d.id, sent: true));
    }
    return d;
  }

  TimesheetDraft editTimesheet(Timesheet t) =>
      _local<TimesheetDraft>(t.id) ??
      _opened(
        TimesheetDraft(id: t.id, serverId: t.id, serverVersion: t.version, workDate: t.workDate)
          ..projectId = t.projectId
          ..projectName = t.projectName
          ..note = t.note
          ..lines = [
            for (final l in t.lines)
              TimesheetDraftLine(workerId: l.workerId, workerName: l.workerName, wbsId: l.wbsId, wbsName: '${l.wbsCode} ${l.wbsName}', hours: Qty.parse(l.hours)),
          ],
      );

  T? _local<T extends LocalDoc>(String serverId) => store.documents().whereType<T>().where((d) => d.serverId == serverId).firstOrNull;

  T _opened<T extends LocalDoc>(T d) {
    saveDraft(d);
    return d;
  }

  // ---- รายงานบนเครื่อง

  Future<Draft> newDraft(SiteProject project) async {
    final d = Draft(
      id: const Uuid().v4(),
      projectId: project.id,
      projectCode: project.code,
      projectName: project.name,
      reportDate: clock.today(),
      capture: await clock.capture(device.clock.now()),
    );
    store.saveDraft(d);
    notifyListeners();
    return d;
  }

  /// ดึงรายงานบนเซิร์ฟเวอร์ที่ยังแก้ได้มาแก้บนเครื่อง ถ้าดึงไว้แล้วใช้ฉบับบนเครื่อง
  Draft editReport(Report r) {
    if (store.draft(r.id) case final Draft existing) return existing;
    final d = Draft(id: r.id, projectId: r.projectId, projectCode: r.projectCode, projectName: r.projectName, reportDate: r.reportDate, serverVersion: r.version)
      ..weather = r.weather ?? ''
      ..manpower = r.manpower
      ..obstacles = r.obstacles ?? ''
      ..note = r.note ?? ''
      ..entries = [for (final e in r.entries) DraftEntry(taskId: e.taskId, wbsCode: e.wbsCode, name: e.name, approvedPct: e.previousPct, newPct: e.newPct, reason: e.reason ?? '')];
    store.saveDraft(d);
    for (final p in r.photos) {
      store.addPhoto(DraftPhoto(id: p.id, draftId: d.id, taskId: p.taskId, sent: true));
    }
    notifyListeners();
    return d;
  }

  void saveDraft(LocalDoc d) {
    store.saveDraft(d);
    notifyListeners();
  }

  void discardDraft(LocalDoc d) {
    store.deleteDraft(d.id);
    notifyListeners();
  }

  Future<void> addShot(LocalDoc d, String? taskId, Shot shot) async {
    final meta = {...await clock.capture(shot.takenAt), 'source': 'IN_APP_CAMERA', 'mockLocation': false, 'latitude': shot.latitude, 'longitude': shot.longitude};
    store.addPhoto(DraftPhoto(id: const Uuid().v4(), draftId: d.id, taskId: taskId, sent: false, meta: meta, bytes: shot.bytes));
    notifyListeners();
  }

  void removePhoto(String id) {
    store.removePhoto(id);
    notifyListeners();
  }

  void queueDraft(LocalDoc d) {
    d
      ..state = DraftState.queued
      ..problem = null;
    saveDraft(d);
    unawaited(syncNow());
  }

  /// ดึงเอกสารที่รอส่งกลับมาแก้ ทำไม่ได้ขณะกำลังส่งหรืออาจถึงระบบแล้ว
  bool reopenDraft(LocalDoc d) {
    if (sync.activeDraft == d.id || d.locked) return false;
    d.state = DraftState.editing;
    saveDraft(d);
    return true;
  }
}

class UserMessage extends AppException {
  UserMessage(this.message);
  @override
  final String message;
}

class AppScope extends InheritedNotifier<AppState> {
  const AppScope({required AppState state, required super.child, super.key}) : super(notifier: state);

  static AppState of(BuildContext context) => context.dependOnInheritedWidgetOfExactType<AppScope>()!.notifier!;

  /// ใช้ใน callback และ initState ที่ไม่ต้องสร้างหน้าใหม่เมื่อสถานะเปลี่ยน
  static AppState read(BuildContext context) => context.getInheritedWidgetOfExactType<AppScope>()!.notifier!;
}
