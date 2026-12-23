import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../data/api.dart';
import '../data/app_state.dart';
import '../data/models.dart';
import 'theme.dart';
import 'widgets.dart';

class _Frame extends StatelessWidget {
  const _Frame({required this.children});
  final List<Widget> children;

  @override
  Widget build(BuildContext context) => Scaffold(
    body: SafeArea(
      child: Center(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(24),
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 440),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                const Align(alignment: Alignment.centerLeft, child: _Mark()),
                const SizedBox(height: 20),
                ...children,
              ],
            ),
          ),
        ),
      ),
    ),
  );
}

class _Mark extends StatelessWidget {
  const _Mark();

  @override
  Widget build(BuildContext context) => Container(
    width: 56,
    height: 56,
    decoration: BoxDecoration(color: const Color(0xffc2410c), borderRadius: BorderRadius.circular(12)),
    child: const Icon(Icons.home_work_outlined, color: Colors.white, size: 32),
  );
}

class LoginPage extends StatefulWidget {
  const LoginPage({super.key});

  @override
  State<LoginPage> createState() => _LoginPageState();
}

class _LoginPageState extends State<LoginPage> {
  bool _busy = false;
  Object? _error;
  List<DevUser>? _users;

  @override
  void initState() {
    super.initState();
    if (AppScope.read(context).devLogin) unawaited(_loadUsers());
  }

  Future<void> _loadUsers() => _run(() async {
    final users = await AppScope.read(context).devUsers();
    if (mounted) setState(() => _users = users);
  });

  Future<void> _run(Future<void> Function() action) async {
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      await action();
    } on Exception catch (e) {
      if (mounted) setState(() => _error = e);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final app = AppScope.read(context);
    return _Frame(
      children: [
        Text('ECMS หน้างาน', style: Theme.of(context).textTheme.headlineSmall),
        Text('บันทึกความคืบหน้าและรายงานประจำวัน', style: TextStyle(color: Tones.of(context).muted)),
        const SizedBox(height: 28),
        if (_error != null) ...[Note(errorText(_error!), tone: Tone.bad), const SizedBox(height: 16)],
        if (!app.devLogin)
          FilledButton(onPressed: _busy ? null : () => _run(app.loginWithSso), child: Text(_busy ? 'กำลังเข้าสู่ระบบ' : 'เข้าสู่ระบบด้วยบัญชีองค์กร'))
        else ...[
          const Note('โหมดเครื่องพัฒนา ใช้ข้อมูลสมมติและไม่ตรวจรหัสผ่าน'),
          const SizedBox(height: 16),
          if (_users == null)
            OutlinedButton(onPressed: _busy ? null : _loadUsers, child: Text(_busy ? 'กำลังโหลดรายชื่อ' : 'โหลดรายชื่ออีกครั้ง'))
          else
            Panel(
              divided: true,
              children: [
                for (final u in _users!) ListTile(title: Text(u.name), subtitle: Text(u.role), enabled: !_busy, onTap: () => _run(() => app.loginAsDevUser(u.id, mfa: true))),
              ],
            ),
        ],
      ],
    );
  }
}

class LockPage extends StatefulWidget {
  const LockPage({super.key});

  @override
  State<LockPage> createState() => _LockPageState();
}

class _LockPageState extends State<LockPage> {
  bool _busy = false;
  Object? _error;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) => unawaited(_unlock()));
  }

  Future<void> _unlock() async {
    if (_busy || !mounted) return;
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      await AppScope.read(context).unlock();
    } on Exception catch (e) {
      if (mounted) setState(() => _error = e);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) => _Frame(
    children: [
      Text('แอปถูกล็อกอยู่', style: Theme.of(context).textTheme.headlineSmall),
      Text('ใช้ลายนิ้วมือ ใบหน้า หรือรหัสเครื่องเพื่อเปิด ใช้ได้แม้ไม่มีสัญญาณ', style: TextStyle(color: Tones.of(context).muted)),
      const SizedBox(height: 28),
      if (_error != null) ...[Note(errorText(_error!), tone: Tone.bad), const SizedBox(height: 16)],
      FilledButton(onPressed: _busy ? null : _unlock, child: const Text('ปลดล็อก')),
      const SizedBox(height: 8),
      TextButton(
        onPressed: _busy
            ? null
            : () async {
                if (await confirm(context, title: 'ออกจากระบบ', detail: 'รายงานที่ยังไม่ได้ส่งจะอยู่ในเครื่องนี้จนกว่าคุณจะเข้าสู่ระบบอีกครั้ง', action: 'ออกจากระบบ') &&
                    context.mounted) {
                  await AppScope.read(context).logout();
                }
              },
        child: const Text('ใช้บัญชีอื่น'),
      ),
    ],
  );
}
