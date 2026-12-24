import 'package:material_ui/material_ui.dart';

import '../data/app_state.dart';
import '../data/draft.dart';
import 'theme.dart';
import 'widgets.dart';

/// เอกสารในเครื่องหนึ่งฉบับพร้อมสถานะการส่ง กดเพื่อเขียนต่อหรือดึงกลับมาแก้
class LocalDocRow extends StatelessWidget {
  const LocalDocRow({required this.doc, required this.title, required this.lines, required this.count, required this.page, this.photos = true, super.key});
  final LocalDoc doc;
  final String title;
  final List<String> lines;
  final String count;
  final WidgetBuilder page;

  /// false เมื่อเอกสารชนิดนี้ไม่มีรูป
  final bool photos;

  Future<void> _open(BuildContext context, AppState app) async {
    if (doc case PostedDoc(posted: true, problem: _?)) {
      // เช่น จุดเสี่ยงถูกปิดก่อนรูปขึ้นครบ ส่งซ้ำอย่างไรก็ไม่ผ่าน
      if (await confirm(
            context,
            title: 'ระบบยังไม่รับรูปที่เหลือ',
            detail: 'เอกสารขึ้นระบบแล้ว แอปจะลองส่งรูปต่อเอง ถ้าไม่ต้องการแล้วลบรูปที่เหลือจากเครื่องได้',
            action: 'ลบรูป',
          ) &&
          app.sync.activeDraft != doc.id) {
        app.discardDraft(doc);
      }
      return;
    }
    if (doc.state == DraftState.queued) {
      if (!await confirm(context, title: 'เอกสารนี้รอส่งอยู่', detail: 'ถ้าแก้ไข ต้องกดส่งอีกครั้ง', action: 'แก้ไข')) return;
      final fresh = app.store.document(doc.id);
      if (!context.mounted) return;
      if (fresh == null || !app.reopenDraft(fresh)) {
        ScaffoldMessenger.of(context).showSnackBar(const SnackBar(content: Text('เอกสารนี้ส่งขึ้นระบบแล้วหรือกำลังส่งอยู่ จึงแก้ไม่ได้')));
        return;
      }
    }
    if (context.mounted) await Navigator.push(context, MaterialPageRoute<void>(builder: page));
  }

  @override
  Widget build(BuildContext context) {
    final app = AppScope.read(context);
    final sending = app.sync.activeDraft == doc.id;
    final (label, tone) = switch (doc.state) {
      _ when sending => ('กำลังส่ง', Tone.warn),
      DraftState.queued => ('รอส่ง', Tone.warn),
      DraftState.editing when doc.problem != null => ('ต้องแก้ไข', Tone.bad),
      DraftState.editing => ('กำลังเขียน', Tone.plain),
    };
    return InkWell(
      onTap: sending ? null : () => _open(context, app),
      child: Padding(
        padding: const EdgeInsets.fromLTRB(16, 12, 16, 12),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Expanded(
                  child: Text(title, style: const TextStyle(fontWeight: FontWeight.w600)),
                ),
                Tag(label, tone: tone),
              ],
            ),
            for (final l in lines) Text(l),
            Text([count, if (photos) '${app.store.photos(doc.id, withBytes: false).length} รูป'].join(' · '), style: Theme.of(context).textTheme.bodySmall),
            if (doc.problem != null)
              Padding(
                padding: const EdgeInsets.only(top: 4),
                child: Text(doc.problem!, style: TextStyle(color: Tones.of(context).bad)),
              ),
          ],
        ),
      ),
    );
  }
}
