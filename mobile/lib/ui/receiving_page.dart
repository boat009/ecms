import 'package:material_ui/material_ui.dart';

import '../data/app_state.dart';
import '../data/draft.dart';
import '../data/models.dart';
import '../data/sync.dart';
import 'format.dart';
import 'local_doc_row.dart';
import 'photos.dart';
import 'receipt_draft_page.dart';
import 'widgets.dart';

/// ใบสั่งซื้อที่รอรับ ฉบับร่างในเครื่อง และใบรับล่าสุด (FR-3.4)
class ReceivingTab extends StatelessWidget {
  const ReceivingTab({super.key});

  Future<Loaded<(List<Receivable>, List<ReceiptSummary>)>> _load(AppState app) async {
    final orders = await app.receivable();
    final receipts = await app.receipts();
    return Loaded((orders.value, receipts.value), fetchedAt: orders.fetchedAt ?? receipts.fetchedAt);
  }

  Future<void> _start(BuildContext context, Receivable po) async {
    final app = AppScope.read(context);
    final open = app.store.receiptDrafts().where((d) => d.poId == po.poId && d.state == DraftState.editing).firstOrNull;
    final draft = open ?? await app.newReceipt(po);
    if (context.mounted) await Navigator.push(context, MaterialPageRoute<void>(builder: (_) => ReceiptDraftPage(draftId: draft.id)));
  }

  @override
  Widget build(BuildContext context) {
    final app = AppScope.of(context);
    final drafts = app.phase == Phase.active ? app.store.receiptDrafts().reversed.toList() : const <ReceiptDraft>[];
    final small = Theme.of(context).textTheme.bodySmall;
    return LoadedView(
      key: ValueKey(drafts.length),
      load: () => _load(app),
      top: [
        if (drafts.isNotEmpty) ...[
          Panel(
            title: 'อยู่ในเครื่องนี้',
            divided: true,
            children: [
              for (final d in drafts)
                LocalDocRow(
                  doc: d,
                  title: d.poDocNo,
                  lines: [d.vendorName, if (d.posted) 'ใบรับขึ้นระบบแล้ว เหลือส่งรูป'],
                  count: '${d.lines.where((l) => l.qty.units > 0).length} รายการ',
                  page: (_) => ReceiptDraftPage(draftId: d.id),
                ),
            ],
          ),
          const SizedBox(height: 16),
        ],
      ],
      builder: (context, data, reload) {
        final (orders, receipts) = data;
        return [
          if (orders.isEmpty) const EmptyText('ไม่มีใบสั่งซื้อที่รอรับของ'),
          if (orders.isNotEmpty)
            Panel(
              title: 'รอรับของ',
              divided: true,
              children: [
                for (final po in orders)
                  InkWell(
                    onTap: po.blocked ? null : () => _start(context, po),
                    child: Padding(
                      padding: const EdgeInsets.fromLTRB(16, 12, 16, 12),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(po.vendorName, style: const TextStyle(fontWeight: FontWeight.w600)),
                          Text([for (final l in po.lines.take(2)) l.itemName, if (po.lines.length > 2) 'และอีก ${po.lines.length - 2} รายการ'].join(', ')),
                          Text('${po.docNo} · ${po.projectCode ?? 'คลัง HQ'} · ส่งภายใน ${formatDate(po.deliveryDate)}', style: small),
                          if (po.blocked)
                            Padding(
                              padding: const EdgeInsets.only(top: 4),
                              child: Text('คุณเป็นผู้ขอซื้อใบนี้ ต้องให้คนอื่นตรวจรับ', style: small),
                            ),
                        ],
                      ),
                    ),
                  ),
              ],
            ),
          if (receipts.isNotEmpty) ...[
            const SizedBox(height: 16),
            Panel(
              title: 'รับแล้วล่าสุด',
              divided: true,
              children: [
                for (final r in receipts.take(30))
                  InkWell(
                    onTap: () => Navigator.push(context, MaterialPageRoute<void>(builder: (_) => ReceiptPage(id: r.id))),
                    child: Padding(
                      padding: const EdgeInsets.fromLTRB(16, 12, 16, 12),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(r.vendorName, style: const TextStyle(fontWeight: FontWeight.w600)),
                          Text('${r.docNo} · ${formatDate(r.documentDate)} · ${r.receivedBy}', style: small),
                          const SizedBox(height: 4),
                          Wrap(spacing: 8, children: [if (r.kind == 'VENDOR_RETURN') const Tag('คืนผู้ขาย'), StatusTag(r.status)]),
                        ],
                      ),
                    ),
                  ),
              ],
            ),
          ],
        ];
      },
    );
  }
}

const _resolutions = {'RETURN_TO_VENDOR': 'คืนส่วนเกินให้ผู้ขาย', 'AMEND_PO': 'แก้ PO ให้ครอบคลุมส่วนเกิน'};

class ReceiptPage extends StatelessWidget {
  const ReceiptPage({required this.id, super.key});
  final String id;

  @override
  Widget build(BuildContext context) {
    final app = AppScope.read(context);
    final path = '${SyncEngine.receiptsPath}/$id';
    return Scaffold(
      appBar: AppBar(title: const Text('ใบรับของ')),
      body: LoadedView(
        load: () => app.load(path, (j) => Receipt.fromJson(j as Json)),
        builder: (context, r, _) => [
          Text(r.vendorName, style: Theme.of(context).textTheme.headlineSmall),
          Text('${r.docNo} · ${formatDate(r.documentDate)}', style: Theme.of(context).textTheme.bodySmall),
          const SizedBox(height: 8),
          Wrap(
            spacing: 8,
            runSpacing: 6,
            children: [
              if (r.kind == 'VENDOR_RETURN') const Tag('คืนผู้ขาย'),
              StatusTag(r.status),
              ...syncTags(delayedSync: r.delayedSync, clockSuspect: r.clockSuspect),
            ],
          ),
          const SizedBox(height: 16),
          Panel(
            children: [
              const SizedBox(height: 8),
              Fact('ใบสั่งซื้อ', r.poDocNo),
              Fact('ใบส่งของ', r.deliveryNoteNo),
              Fact('คลัง', r.warehouseName),
              Fact('ผู้รับ', r.receivedBy),
              if (r.substituteReason != null) Fact('เหตุผลที่รับแทน', r.substituteReason!),
              if (r.note.isNotEmpty) Fact('หมายเหตุ', r.note),
              Fact('ขึ้นระบบ', formatDateTime(r.createdAt)),
              const SizedBox(height: 8),
            ],
          ),
          const SizedBox(height: 16),
          Panel(title: 'รายการ', divided: true, children: [for (final l in r.lines) _Quantity(l.itemName, l.itemCode, '${formatQty(l.qty)} ${l.unit}')]),
          if (r.exceptions.isNotEmpty) ...[
            const SizedBox(height: 16),
            Panel(
              title: 'ส่วนที่รับเกิน PO',
              divided: true,
              children: [for (final x in r.exceptions) _Quantity(x.itemName, _resolutions[x.resolution] ?? 'ยังไม่เข้าสต็อก รอตรวจ', '${formatQty(x.excessQty)} ${x.unit}')],
            ),
          ],
          const SizedBox(height: 20),
          Text('รูปหลักฐาน ${r.photos.length} รูป', style: Theme.of(context).textTheme.titleMedium),
          const SizedBox(height: 8),
          for (final p in r.photos) EvidencePhotoView(key: ValueKey(p.id), docPath: path, photo: p, label: 'รูปรับของ ${r.docNo}'),
        ],
      ),
    );
  }
}

class _Quantity extends StatelessWidget {
  const _Quantity(this.name, this.detail, this.qty);
  final String name;
  final String detail;
  final String qty;

  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.fromLTRB(16, 10, 16, 12),
    child: Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(name),
              Text(detail, style: Theme.of(context).textTheme.bodySmall),
            ],
          ),
        ),
        const SizedBox(width: 12),
        Text(qty, style: const TextStyle(fontWeight: FontWeight.w600)),
      ],
    ),
  );
}
