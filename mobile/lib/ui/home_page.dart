import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../data/api.dart';
import '../data/app_state.dart';
import '../data/draft.dart';
import '../data/models.dart';
import 'approvals_page.dart';
import 'format.dart';
import 'inspection_pages.dart';
import 'project_page.dart';
import 'receiving_page.dart';
import 'reports_page.dart';
import 'safety_pages.dart';
import 'theme.dart';
import 'timesheet_pages.dart';
import 'widgets.dart';

class HomePage extends StatefulWidget {
  const HomePage({super.key});

  @override
  State<HomePage> createState() => _HomePageState();
}

typedef _Section = ({String label, IconData icon, Widget body, int queued});

class _HomePageState extends State<HomePage> {
  int _tab = 0;

  /// แถบล่างใส่ได้ 5 ช่อง หน้าที่บทบาทนี้ใช้เขียนหรืออนุมัติจึงมาก่อน ที่เหลืออยู่ใน "เพิ่มเติม"
  List<_Section> _sections(AppState app, Me me) {
    final local = app.phase == Phase.active ? app.store.documents() : const <LocalDoc>[];
    int queued<T extends LocalDoc>() => local.whereType<T>().where((d) => d.state == DraftState.queued).length;
    _Section inspections() => (label: 'ตรวจ QC', icon: Icons.verified_outlined, body: const InspectionsTab(), queued: queued<InspectionDraft>());
    _Section safety() => (label: 'ความปลอดภัย', icon: Icons.health_and_safety_outlined, body: const SafetyTab(), queued: queued<SafetyDraft>());
    _Section timesheets() => (label: 'ลงเวลา', icon: Icons.schedule_outlined, body: const TimesheetsTab(), queued: queued<TimesheetDraft>());
    final more = [('inspection', inspections), ('safety', safety), ('timesheet', timesheets)];
    return [
      if (me.can('timeline', 'READ')) (label: 'โครงการ', icon: Icons.apartment_outlined, body: const ProjectsTab(), queued: 0),
      if (me.canApprove) (label: 'อนุมัติ', icon: Icons.fact_check_outlined, body: const ApprovalsTab(), queued: 0),
      if (me.can('timeline', 'READ') && me.canReport) _reports(queued<Draft>()),
      for (final (resource, section) in more)
        if (me.can(resource, 'CREATE')) section(),
      if (me.canReceive) (label: 'รับของ', icon: Icons.inventory_2_outlined, body: const ReceivingTab(), queued: queued<ReceiptDraft>()),
      if (me.can('timeline', 'READ') && !me.canReport) _reports(queued<Draft>()),
      for (final (resource, section) in more)
        if (me.can(resource, 'READ') && !me.can(resource, 'CREATE')) section(),
    ];
  }

  static _Section _reports(int queued) => (label: 'รายงาน', icon: Icons.assignment_outlined, body: const ReportsTab(), queued: queued);
  static const _Section _account = (label: 'บัญชี', icon: Icons.person_outline, body: AccountTab(), queued: 0);

  @override
  Widget build(BuildContext context) {
    final app = AppScope.of(context);
    final me = app.me;
    if (me == null) return const SizedBox.shrink();
    final sections = [..._sections(app, me), _account];
    final rest = sections.length > 5 ? sections.sublist(4) : const <_Section>[];
    final tabs = [
      ...sections.take(sections.length - rest.length),
      if (rest.isNotEmpty) (label: 'เพิ่มเติม', icon: Icons.more_horiz, body: _MoreTab(rest), queued: rest.fold(0, (sum, s) => sum + s.queued)),
    ];
    final tab = _tab.clamp(0, tabs.length - 1);
    return Scaffold(
      appBar: AppBar(title: Text(tabs[tab].label)),
      body: Column(
        children: [
          const SyncBanner(),
          Expanded(
            child: KeyedSubtree(key: ValueKey(tab), child: tabs[tab].body),
          ),
        ],
      ),
      bottomNavigationBar: NavigationBar(
        selectedIndex: tab,
        onDestinationSelected: (i) => setState(() => _tab = i),
        destinations: [
          for (final s in tabs)
            NavigationDestination(
              icon: Badge.count(count: s.queued, isLabelVisible: s.queued > 0, child: Icon(s.icon)),
              label: s.label,
            ),
        ],
      ),
    );
  }
}

class _MoreTab extends StatelessWidget {
  const _MoreTab(this.sections);
  final List<_Section> sections;

  @override
  Widget build(BuildContext context) => ListView(
    padding: const EdgeInsets.all(16),
    children: [
      Panel(
        divided: true,
        children: [
          for (final s in sections)
            ListTile(
              leading: Icon(s.icon),
              title: Text(s.label),
              trailing: s.queued > 0 ? Tag('รอส่ง ${s.queued}', tone: Tone.warn) : const Icon(Icons.chevron_right),
              onTap: () => Navigator.push(
                context,
                MaterialPageRoute<void>(
                  builder: (_) => Scaffold(
                    appBar: AppBar(title: Text(s.label)),
                    body: SafeArea(
                      top: false,
                      child: Column(
                        children: [
                          const SyncBanner(),
                          Expanded(child: s.body),
                        ],
                      ),
                    ),
                  ),
                ),
              ),
            ),
        ],
      ),
    ],
  );
}

/// บอกสถานะการเชื่อมต่อและคิวส่งเฉพาะเมื่อมีเรื่องที่ผู้ใช้ควรรู้
class SyncBanner extends StatelessWidget {
  const SyncBanner({super.key});

  @override
  Widget build(BuildContext context) {
    final app = AppScope.of(context);
    return ValueListenableBuilder(
      valueListenable: app.api.online,
      builder: (context, online, _) {
        final pending = app.pendingCount;
        final waiting = pending > 0 ? ' มี $pending รายการรอส่ง' : '';
        final progress = app.phase == Phase.active ? app.sync.photoProgress : null;
        final (text, action) = switch ((app.needsLogin, online)) {
          (true, _) => ('หมดเวลาเข้าสู่ระบบ$waiting', TextButton(onPressed: () => unawaited(_login(context)), child: const Text('เข้าสู่ระบบ'))),
          (_, false) => (pending > 0 ? 'ออฟไลน์$waiting ระบบจะส่งให้เองเมื่อมีสัญญาณ' : 'ออฟไลน์ เขียนรายงานและรับของต่อได้', null),
          _ when progress != null => ('กำลังส่งรูป ${progress.done + 1} จาก ${progress.total}', null),
          _ when app.phase == Phase.active && app.sync.activeDraft != null => ('กำลังส่งข้อมูล', null),
          _ => (null, null),
        };
        if (text == null) return const SizedBox.shrink();
        final t = Tones.of(context);
        return Container(
          width: double.infinity,
          color: t.warnBg,
          padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 6),
          child: Row(
            children: [
              Expanded(
                child: Text(
                  text,
                  style: TextStyle(color: t.warn, fontWeight: FontWeight.w600),
                ),
              ),
              ?action,
            ],
          ),
        );
      },
    );
  }

  static Future<void> _login(BuildContext context) async {
    final app = AppScope.read(context);
    final messenger = ScaffoldMessenger.of(context);
    try {
      await app.loginAgain();
    } on Exception catch (e) {
      messenger.showSnackBar(SnackBar(content: Text(errorText(e))));
    }
  }
}

class ProjectsTab extends StatelessWidget {
  const ProjectsTab({super.key});

  @override
  Widget build(BuildContext context) {
    final app = AppScope.read(context);
    return LoadedView(
      load: app.projects,
      builder: (context, projects, _) => [
        if (projects.isEmpty) const EmptyText('ยังไม่ได้รับมอบหมายโครงการ เมื่อ PM เพิ่มคุณเข้าทีม โครงการจะแสดงที่นี่'),
        if (projects.isNotEmpty) Panel(divided: true, children: [for (final p in projects) _ProjectRow(p)]),
      ],
    );
  }
}

class _ProjectRow extends StatelessWidget {
  const _ProjectRow(this.project);
  final SiteProject project;

  @override
  Widget build(BuildContext context) {
    final p = project;
    final small = Theme.of(context).textTheme.bodySmall;
    return InkWell(
      onTap: () => Navigator.push(
        context,
        MaterialPageRoute<void>(
          builder: (_) => ProjectPage(projectId: p.id, title: p.name),
        ),
      ),
      child: Padding(
        padding: const EdgeInsets.fromLTRB(16, 14, 16, 14),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(p.name, style: Theme.of(context).textTheme.titleMedium),
            Text([p.code, if (p.pm != null) 'PM ${p.pm}'].join(' · '), style: small),
            if (p.hasPlan) ...[
              const SizedBox(height: 10),
              ProgressBar(actual: p.physicalPct, planned: p.plannedPct),
              const SizedBox(height: 6),
              Wrap(
                spacing: 12,
                runSpacing: 4,
                crossAxisAlignment: WrapCrossAlignment.center,
                children: [
                  Text('จริง ${p.physicalPct.text}%', style: const TextStyle(fontWeight: FontWeight.w600)),
                  Text('แผน ${p.plannedPct.text}%', style: small),
                  if (p.lateTasks > 0) Tag('ช้ากว่าแผน ${p.lateTasks} งาน', tone: Tone.bad),
                ],
              ),
            ] else
              Padding(
                padding: const EdgeInsets.only(top: 6),
                child: Text('ยังไม่มีแผนที่อนุมัติ', style: small),
              ),
          ],
        ),
      ),
    );
  }
}

class AccountTab extends StatelessWidget {
  const AccountTab({super.key});

  @override
  Widget build(BuildContext context) {
    final app = AppScope.of(context);
    final me = app.me;
    if (me == null) return const SizedBox.shrink(); // เปิดจากเพิ่มเติมแล้วออกจากระบบ
    final unsent = app.store.documents().length;
    final synced = app.clock.anchor?.serverTime;
    return ListView(
      padding: const EdgeInsets.all(16),
      children: [
        Panel(
          children: [
            const SizedBox(height: 8),
            Fact('ชื่อ', me.name),
            Fact('บทบาท', me.roleNames.join(', ')),
            Fact('ติดต่อระบบล่าสุด', synced == null ? '-' : formatDateTime(synced)),
            Fact('ค้างในเครื่อง', unsent == 0 ? 'ไม่มี' : '$unsent รายการ'),
            const SizedBox(height: 8),
          ],
        ),
        const SizedBox(height: 16),
        OutlinedButton(onPressed: app.lock, child: const Text('ล็อกแอป')),
        const SizedBox(height: 8),
        OutlinedButton(
          onPressed: () async {
            final detail = unsent > 0
                ? 'ยังมี $unsent รายการค้างในเครื่อง ข้อมูลจะเก็บแบบเข้ารหัสไว้จนกว่าคุณจะเข้าสู่ระบบในเครื่องนี้อีกครั้ง'
                : 'ข้อมูลโครงการที่บันทึกไว้ในเครื่องจะถูกลบ';
            if (await confirm(context, title: 'ออกจากระบบ', detail: detail, action: 'ออกจากระบบ')) await app.logout();
          },
          child: const Text('ออกจากระบบ'),
        ),
        const SizedBox(height: 24),
        Text('พิกัด GPS บันทึกเฉพาะตอนถ่ายรูปหน้างาน แอปไม่ติดตามตำแหน่งตลอดเวลา', style: Theme.of(context).textTheme.bodySmall),
      ],
    );
  }
}
