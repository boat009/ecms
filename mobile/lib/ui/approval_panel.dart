import 'package:material_ui/material_ui.dart';

import '../data/api.dart';
import '../data/app_state.dart';
import '../data/models.dart';
import 'format.dart';
import 'theme.dart';
import 'widgets.dart';

/// เส้นทางอนุมัติและปุ่มลงมติ ลงมติได้เฉพาะตอนออนไลน์ (C-1, NFR-1.1)
class ApprovalPanel extends StatefulWidget {
  const ApprovalPanel({required this.route, required this.onDecided, super.key});
  final ApprovalRoute route;
  final Future<void> Function() onDecided;

  @override
  State<ApprovalPanel> createState() => _ApprovalPanelState();
}

class _ApprovalPanelState extends State<ApprovalPanel> {
  final _comment = TextEditingController();
  bool _busy = false;
  Object? _error;

  @override
  void dispose() {
    _comment.dispose();
    super.dispose();
  }

  Future<void> _decide(String decision, String done) async {
    if (decision != 'APPROVED' && _comment.text.trim().isEmpty) {
      return setState(() => _error = UserMessage('โปรดระบุเหตุผลในช่องความเห็นก่อน'));
    }
    final app = AppScope.read(context);
    final messenger = ScaffoldMessenger.of(context);
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      await app.api.post('/api/v1/approvals/${widget.route.id}/decision', {'decision': decision, 'comment': _comment.text.trim()});
      messenger.showSnackBar(SnackBar(content: Text(done)));
      _comment.clear();
      if (mounted) await widget.onDecided();
    } on AppException catch (e) {
      if (mounted) setState(() => _error = e);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final r = widget.route;
    final app = AppScope.of(context);
    return Panel(
      title: 'เส้นทางอนุมัติ TOA #${r.toaCode}${r.round > 1 ? ' · รอบที่ ${r.round}' : ''}',
      divided: true,
      children: [
        for (final s in r.slots)
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 10, 16, 12),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    Expanded(
                      child: Text('${s.step}. ${s.approver}', style: const TextStyle(fontWeight: FontWeight.w600)),
                    ),
                    StatusTag(s.status),
                  ],
                ),
                Text(
                  [s.role, if (s.decidedAt != null) formatDateTime(s.decidedAt!), if (s.decidedBy != null && s.decidedBy != s.approver) 'โดย ${s.decidedBy} แทน'].join(' · '),
                  style: Theme.of(context).textTheme.bodySmall,
                ),
                if (s.comment != null && s.comment!.isNotEmpty) Text('“${s.comment}”'),
              ],
            ),
          ),
        if (r.canDecide)
          ValueListenableBuilder(
            valueListenable: app.api.online,
            builder: (context, online, _) {
              final enabled = online && !app.needsLogin && !_busy;
              return Padding(
                padding: const EdgeInsets.all(16),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    if (!online) ...[const Note('อนุมัติเอกสารได้เฉพาะตอนออนไลน์'), const SizedBox(height: 12)],
                    TextField(
                      controller: _comment,
                      minLines: 2,
                      maxLines: 5,
                      decoration: const InputDecoration(labelText: 'ความเห็น', helperText: 'ต้องระบุเมื่อส่งกลับหรือไม่อนุมัติ'),
                    ),
                    if (_error != null) ...[const SizedBox(height: 12), Note(errorText(_error!), tone: Tone.bad)],
                    const SizedBox(height: 14),
                    FilledButton(onPressed: enabled ? () => _decide('APPROVED', 'อนุมัติแล้ว') : null, child: const Text('อนุมัติ')),
                    const SizedBox(height: 8),
                    Row(
                      children: [
                        Expanded(
                          child: OutlinedButton(onPressed: enabled ? () => _decide('RETURNED', 'ส่งกลับให้แก้ไขแล้ว') : null, child: const Text('ส่งกลับแก้ไข')),
                        ),
                        const SizedBox(width: 8),
                        Expanded(
                          child: OutlinedButton(
                            style: OutlinedButton.styleFrom(foregroundColor: Tones.of(context).bad),
                            onPressed: enabled ? () => _decide('REJECTED', 'บันทึกว่าไม่อนุมัติแล้ว') : null,
                            child: const Text('ไม่อนุมัติ'),
                          ),
                        ),
                      ],
                    ),
                  ],
                ),
              );
            },
          ),
      ],
    );
  }
}
