import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../data/api.dart';
import '../data/app_state.dart';
import '../data/pct.dart';
import 'format.dart';
import 'theme.dart';

enum Tone { plain, ok, warn, bad }

class Tag extends StatelessWidget {
  const Tag(this.text, {this.tone = Tone.plain, super.key});
  final String text;
  final Tone tone;

  @override
  Widget build(BuildContext context) {
    final t = Tones.of(context);
    final (color, background) = switch (tone) {
      Tone.plain => (t.muted, t.track.withValues(alpha: 0.5)),
      Tone.ok => (t.ok, t.okBg),
      Tone.warn => (t.warn, t.warnBg),
      Tone.bad => (t.bad, t.badBg),
    };
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
      decoration: BoxDecoration(color: background, borderRadius: BorderRadius.circular(5)),
      child: Text(
        text,
        style: TextStyle(fontSize: 14, fontWeight: FontWeight.w600, color: color),
      ),
    );
  }
}

const _statuses = <String, (String, Tone)>{
  'DRAFT': ('ฉบับร่าง', Tone.plain),
  'PENDING_APPROVAL': ('รออนุมัติ', Tone.warn),
  'PENDING_L1_APPROVAL': ('รอ PM อนุมัติ', Tone.warn),
  'RETURNED': ('ส่งกลับแก้ไข', Tone.warn),
  'REJECTED': ('ไม่อนุมัติ', Tone.bad),
  'APPROVED': ('อนุมัติแล้ว', Tone.ok),
  'ORDERED': ('ออก PO แล้ว', Tone.ok),
  'CANCELLED': ('ยกเลิก', Tone.plain),
  'POSTED': ('เข้าสต็อกแล้ว', Tone.ok),
  'EXCEPTION': ('มีส่วนเกินรอตรวจ', Tone.warn),
  'QC_PASSED': ('ผ่าน QC', Tone.ok),
  'NCR_OPEN': ('NCR ยังไม่ปิด', Tone.bad),
  'NCR_CLOSED': ('ปิด NCR แล้ว', Tone.ok),
  'OPEN': ('รอแก้ไข', Tone.warn),
  'RESOLVED': ('แก้ไขแล้ว', Tone.ok),
  'WAITING': ('รออนุมัติ', Tone.warn),
  'ON_HOLD': ('พักงาน', Tone.warn),
  'CLOSED': ('ปิดโครงการ', Tone.plain),
};

class StatusTag extends StatelessWidget {
  const StatusTag(this.status, {super.key});
  final String status;

  @override
  Widget build(BuildContext context) {
    final (text, tone) = _statuses[status] ?? (status, Tone.plain);
    return Tag(text, tone: tone);
  }
}

const _flags = {'OVER_BUDGET': 'เกินงบ', 'SPLIT_SUSPECTED': 'รวมยอดตามกฎ Anti-Splitting', 'OVER_PRICE': 'งบสูงกว่าราคาเสนอขาย', 'DELIVERY_IMPACT': 'กระทบวันส่งมอบ'};

List<Widget> flagTags(List<String> flags) => [for (final f in flags) Tag(_flags[f] ?? f, tone: Tone.bad)];

List<Widget> syncTags({required bool delayedSync, required bool clockSuspect}) => [
  if (delayedSync) const Tag('ส่งขึ้นระบบช้า'),
  if (clockSuspect) const Tag('เวลาเครื่องผิดปกติ', tone: Tone.warn),
];

class Note extends StatelessWidget {
  const Note(this.text, {this.tone = Tone.warn, this.action, super.key});
  final String text;
  final Tone tone;
  final Widget? action;

  @override
  Widget build(BuildContext context) {
    final t = Tones.of(context);
    final (color, background) = tone == Tone.bad ? (t.bad, t.badBg) : (t.warn, t.warnBg);
    return Semantics(
      liveRegion: true,
      child: Container(
        width: double.infinity,
        padding: const EdgeInsets.fromLTRB(14, 10, 14, 10),
        decoration: BoxDecoration(color: background, borderRadius: BorderRadius.circular(8)),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(text, style: TextStyle(color: color, height: 1.5)),
            ?action,
          ],
        ),
      ),
    );
  }
}

/// กลุ่มข้อมูลพื้นเดียว คั่นรายการข้างในด้วยเส้น
class Panel extends StatelessWidget {
  const Panel({required this.children, this.title, this.divided = false, super.key});
  final String? title;
  final List<Widget> children;
  final bool divided;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Container(
      width: double.infinity,
      clipBehavior: Clip.antiAlias,
      decoration: BoxDecoration(
        color: scheme.surface,
        border: Border.all(color: scheme.outlineVariant),
        borderRadius: BorderRadius.circular(10),
      ),
      child: Material(
        type: MaterialType.transparency,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            if (title != null)
              Padding(
                padding: const EdgeInsets.fromLTRB(16, 14, 16, 6),
                child: Text(title!, style: Theme.of(context).textTheme.titleMedium),
              ),
            for (final (i, c) in children.indexed) ...[if (divided && i > 0) const Divider(), c],
          ],
        ),
      ),
    );
  }
}

class Fact extends StatelessWidget {
  const Fact(this.label, this.value, {super.key});
  final String label;
  final String value;

  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 5),
    child: Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        SizedBox(
          width: 116,
          child: Text(label, style: TextStyle(color: Tones.of(context).muted)),
        ),
        Expanded(child: Text(value)),
      ],
    ),
  );
}

/// แถบความคืบหน้าจริงเทียบกับเส้นแผน
class ProgressBar extends StatelessWidget {
  const ProgressBar({required this.actual, required this.planned, super.key});
  final Pct actual;
  final Pct planned;

  @override
  Widget build(BuildContext context) {
    final t = Tones.of(context);
    return Semantics(
      label: 'คืบหน้า ${actual.text}% แผน ${planned.text}%',
      child: SizedBox(
        height: 14,
        child: LayoutBuilder(
          builder: (_, box) => Stack(
            alignment: Alignment.centerLeft,
            children: [
              Container(
                height: 8,
                decoration: BoxDecoration(color: t.track, borderRadius: BorderRadius.circular(4)),
              ),
              Container(
                height: 8,
                width: box.maxWidth * actual.fraction,
                decoration: BoxDecoration(color: t.bar, borderRadius: BorderRadius.circular(4)),
              ),
              Positioned(
                left: (box.maxWidth - 2.5) * planned.fraction,
                child: Container(width: 2.5, height: 14, color: Theme.of(context).colorScheme.onSurface),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

/// โหลดข้อมูล แสดงฉบับในเครื่องเมื่อออฟไลน์ และดึงใหม่ได้ด้วยการลากลง
class LoadedView<T> extends StatefulWidget {
  const LoadedView({required this.load, required this.builder, this.top = const [], super.key});
  final Future<Loaded<T>> Function() load;
  final List<Widget> Function(BuildContext context, T value, Future<void> Function() reload) builder;

  /// ข้อมูลในเครื่องที่ต้องเห็นเสมอ แม้ยังโหลดจากเซิร์ฟเวอร์ไม่ได้
  final List<Widget> top;

  @override
  State<LoadedView<T>> createState() => LoadedViewState<T>();
}

class LoadedViewState<T> extends State<LoadedView<T>> {
  Loaded<T>? _data;
  Object? _error;

  @override
  void initState() {
    super.initState();
    unawaited(reload());
  }

  Future<void> reload() async {
    try {
      final data = await widget.load();
      if (mounted) {
        setState(() {
          _data = data;
          _error = null;
        });
      }
    } on AppException catch (e) {
      if (mounted) setState(() => _error = e);
    }
  }

  @override
  Widget build(BuildContext context) {
    final data = _data;
    return RefreshIndicator(
      onRefresh: reload,
      child: ListView(
        physics: const AlwaysScrollableScrollPhysics(),
        padding: const EdgeInsets.fromLTRB(16, 16, 16, 32),
        children: [
          ...widget.top,
          if (data == null && _error == null)
            const Padding(
              padding: EdgeInsets.all(48),
              child: Center(child: CircularProgressIndicator()),
            ),
          if (_error != null)
            Note(
              errorText(_error!),
              tone: Tone.bad,
              action: TextButton(onPressed: reload, child: const Text('ลองใหม่')),
            ),
          if (data?.fetchedAt case final at?) ...[Note('แสดงข้อมูลที่บันทึกไว้เมื่อ ${formatDateTime(at)}'), const SizedBox(height: 14)],
          if (data != null) ...widget.builder(context, data.value, reload),
        ],
      ),
    );
  }
}

class EmptyText extends StatelessWidget {
  const EmptyText(this.text, {super.key});
  final String text;

  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.symmetric(vertical: 40, horizontal: 24),
    child: Text(
      text,
      textAlign: TextAlign.center,
      style: TextStyle(color: Tones.of(context).muted),
    ),
  );
}

Future<bool> confirm(BuildContext context, {required String title, required String detail, required String action}) async =>
    await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text(title, style: Theme.of(context).textTheme.titleMedium),
        content: Text(detail),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context, false), child: const Text('ยกเลิก')),
          TextButton(onPressed: () => Navigator.pop(context, true), child: Text(action)),
        ],
      ),
    ) ??
    false;
