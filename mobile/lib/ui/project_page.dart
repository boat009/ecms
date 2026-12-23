import 'package:material_ui/material_ui.dart';

import '../data/app_state.dart';
import '../data/models.dart';
import 'draft_page.dart';
import 'format.dart';
import 'home_page.dart';
import 'theme.dart';
import 'widgets.dart';

class ProjectPage extends StatefulWidget {
  const ProjectPage({required this.projectId, required this.title, super.key});
  final String projectId;
  final String title;

  @override
  State<ProjectPage> createState() => _ProjectPageState();
}

enum _Filter { open, late, all }

class _ProjectPageState extends State<ProjectPage> {
  _Filter _filter = _Filter.open;
  SiteProject? _project;

  Future<Loaded<SiteProject?>> _load() async {
    final all = await AppScope.read(context).projects();
    final p = all.value.where((p) => p.id == widget.projectId).firstOrNull;
    if (mounted) setState(() => _project = p);
    return Loaded(p, fetchedAt: all.fetchedAt);
  }

  @override
  Widget build(BuildContext context) {
    final app = AppScope.read(context);
    final canReport = app.me?.canReport == true && _project != null;
    return Scaffold(
      appBar: AppBar(title: Text(widget.title)),
      body: Column(
        children: [
          const SyncBanner(),
          Expanded(
            child: LoadedView(load: _load, builder: (context, p, _) => p == null ? const [EmptyText('คุณไม่ได้อยู่ในโครงการนี้แล้ว')] : _content(context, p)),
          ),
          if (canReport)
            SafeArea(
              top: false,
              child: Padding(
                padding: const EdgeInsets.fromLTRB(16, 10, 16, 12),
                child: SizedBox(
                  width: double.infinity,
                  child: FilledButton(
                    onPressed: () async {
                      final draft = await app.newDraft(_project!);
                      if (context.mounted) await Navigator.push(context, MaterialPageRoute<void>(builder: (_) => DraftPage(draftId: draft.id)));
                    },
                    child: const Text('เขียนรายงานประจำวัน'),
                  ),
                ),
              ),
            ),
        ],
      ),
    );
  }

  List<Widget> _content(BuildContext context, SiteProject p) {
    final tasks = p.tasks.where(
      (t) => switch (_filter) {
        _Filter.all => true,
        _Filter.late => t.isLate,
        _Filter.open => t.physicalPct.hundredths < 10000,
      },
    );
    return [
      Panel(
        children: [
          const SizedBox(height: 8),
          Fact('รหัสโครงการ', p.code),
          Fact('PM', p.pm ?? 'ยังไม่มอบหมาย'),
          Fact('วันส่งมอบ', p.deliveryDate == null ? '-' : formatDate(p.deliveryDate!)),
          Fact('ความคืบหน้า', 'จริง ${p.physicalPct.text}% · แผน ${p.plannedPct.text}%'),
          const SizedBox(height: 8),
        ],
      ),
      const SizedBox(height: 16),
      if (!p.hasPlan)
        const EmptyText('ยังไม่มีแผนที่อนุมัติ เขียนบันทึกประจำวันได้ แต่ยังรายงานความคืบหน้าไม่ได้')
      else ...[
        Wrap(
          spacing: 8,
          children: [
            for (final (f, label) in [(_Filter.open, 'ยังไม่เสร็จ'), (_Filter.late, 'ช้ากว่าแผน ${p.lateTasks}'), (_Filter.all, 'ทั้งหมด ${p.tasks.length}')])
              ChoiceChip(label: Text(label), selected: _filter == f, onSelected: (_) => setState(() => _filter = f)),
          ],
        ),
        const SizedBox(height: 12),
        if (tasks.isEmpty) const EmptyText('ไม่มีงานในกลุ่มนี้') else Panel(divided: true, children: [for (final t in tasks) TaskRow(t)]),
      ],
    ];
  }
}

class TaskRow extends StatelessWidget {
  const TaskRow(this.task, {this.onTap, super.key});
  final PlanTask task;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) => InkWell(
    onTap: onTap,
    child: Padding(
      padding: const EdgeInsets.fromLTRB(16, 12, 16, 12),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Expanded(
                child: Text(task.name, style: const TextStyle(fontWeight: FontWeight.w600)),
              ),
              const SizedBox(width: 12),
              Text('${task.physicalPct.text}%', style: const TextStyle(fontWeight: FontWeight.w600)),
            ],
          ),
          Text('${task.wbsCode} · ${formatDate(task.plannedStart)} ถึง ${formatDate(task.plannedFinish)}', style: Theme.of(context).textTheme.bodySmall),
          const SizedBox(height: 6),
          ProgressBar(actual: task.physicalPct, planned: task.plannedPct),
          if (task.isLate || task.isCritical)
            Padding(
              padding: const EdgeInsets.only(top: 6),
              child: Wrap(
                spacing: 8,
                runSpacing: 4,
                children: [
                  if (task.isLate) const Tag('ช้ากว่าแผน', tone: Tone.bad),
                  if (task.isCritical) Text('งานวิกฤต', style: TextStyle(fontSize: 14, color: Tones.of(context).muted)),
                ],
              ),
            ),
        ],
      ),
    ),
  );
}
