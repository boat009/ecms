import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';

import '../data/api.dart';
import '../data/app_state.dart';
import '../data/draft.dart';
import '../data/models.dart';
import 'format.dart';
import 'theme.dart';
import 'widgets.dart';

/// รูปจากในเครื่องหรือจากเซิร์ฟเวอร์ กดเพื่อดูเต็มจอ
class SitePhoto extends StatefulWidget {
  const SitePhoto({required this.docPath, required this.photoId, required this.label, this.bytes, super.key});

  /// path ของเอกสารบน API
  final String docPath;
  final String photoId;
  final String label;
  final Uint8List? bytes;

  @override
  State<SitePhoto> createState() => _SitePhotoState();
}

class _SitePhotoState extends State<SitePhoto> {
  late final Future<Uint8List?> _bytes = widget.bytes != null ? Future.value(widget.bytes) : _download();

  Future<Uint8List?> _download() async {
    try {
      return await AppScope.read(context).api.getBytes('${widget.docPath}/photos/${widget.photoId}');
    } on AppException {
      return null;
    }
  }

  @override
  Widget build(BuildContext context) => FutureBuilder(
    future: _bytes,
    initialData: widget.bytes,
    builder: (context, snapshot) {
      final bytes = snapshot.data;
      final t = Tones.of(context);
      return ClipRRect(
        borderRadius: BorderRadius.circular(6),
        child: Material(
          color: t.track,
          child: bytes == null
              ? Center(
                  child: snapshot.connectionState == ConnectionState.done
                      ? Icon(Icons.cloud_off_outlined, color: t.muted, semanticLabel: 'โหลดรูปไม่ได้')
                      : const SizedBox.square(dimension: 20, child: CircularProgressIndicator(strokeWidth: 2)),
                )
              : InkWell(
                  onTap: () => Navigator.push(
                    context,
                    MaterialPageRoute<void>(
                      fullscreenDialog: true,
                      builder: (_) => _FullPhoto(bytes: bytes, label: widget.label),
                    ),
                  ),
                  child: Image.memory(
                    bytes,
                    fit: BoxFit.cover,
                    cacheWidth: 400,
                    semanticLabel: widget.label,
                    gaplessPlayback: true,
                    errorBuilder: (_, _, _) => Icon(Icons.broken_image_outlined, color: t.muted, semanticLabel: 'เปิดรูปไม่ได้'),
                    width: double.infinity,
                    height: double.infinity,
                  ),
                ),
        ),
      );
    },
  );
}

class _FullPhoto extends StatelessWidget {
  const _FullPhoto({required this.bytes, required this.label});
  final Uint8List bytes;
  final String label;

  @override
  Widget build(BuildContext context) => Scaffold(
    backgroundColor: Colors.black,
    appBar: AppBar(backgroundColor: Colors.black, foregroundColor: Colors.white, title: Text(label)),
    body: InteractiveViewer(
      maxScale: 6,
      child: SizedBox.expand(child: Image.memory(bytes, semanticLabel: label)),
    ),
  );
}

/// แถบรูปของฉบับร่าง พร้อมปุ่มถ่ายเพิ่ม
class PhotoStrip extends StatelessWidget {
  const PhotoStrip({required this.docPath, required this.photos, required this.subject, required this.onTake, required this.onRemove, super.key});
  final String docPath;
  final List<DraftPhoto> photos;
  final String subject;
  final VoidCallback onTake;
  final ValueChanged<DraftPhoto> onRemove;

  @override
  Widget build(BuildContext context) => SizedBox(
    height: 96,
    child: ListView(
      scrollDirection: Axis.horizontal,
      children: [
        for (final p in photos)
          Padding(
            key: ValueKey(p.id),
            padding: const EdgeInsets.only(right: 8),
            child: SizedBox(
              width: 96,
              child: Stack(
                fit: StackFit.expand,
                children: [
                  SitePhoto(docPath: docPath, photoId: p.id, label: subject, bytes: p.bytes),
                  Align(
                    alignment: Alignment.topRight,
                    child: IconButton(
                      tooltip: 'ลบรูป',
                      onPressed: () => onRemove(p),
                      icon: const CircleAvatar(
                        radius: 13,
                        backgroundColor: Colors.black54,
                        child: Icon(Icons.close, size: 18, color: Colors.white),
                      ),
                    ),
                  ),
                ],
              ),
            ),
          ),
        SizedBox(
          width: 112,
          child: OutlinedButton(
            style: OutlinedButton.styleFrom(padding: EdgeInsets.zero),
            onPressed: onTake,
            child: const Column(mainAxisSize: MainAxisSize.min, children: [Icon(Icons.photo_camera_outlined), SizedBox(height: 4), Text('ถ่ายรูป')]),
          ),
        ),
      ],
    ),
  );
}

/// รูปบนระบบหนึ่งรูปพร้อมเวลาและพิกัด
class EvidencePhotoView extends StatelessWidget {
  const EvidencePhotoView({required this.docPath, required this.photo, required this.label, super.key});
  final String docPath;
  final EvidencePhoto photo;
  final String label;

  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.only(bottom: 16),
    child: Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        AspectRatio(
          aspectRatio: 4 / 3,
          child: SitePhoto(docPath: docPath, photoId: photo.id, label: label),
        ),
        const SizedBox(height: 6),
        Text(label),
        Text(
          [formatDateTime(photo.deviceCapturedAt), if (photo.latitude != null) 'พิกัด ${photo.latitude!.toStringAsFixed(5)}, ${photo.longitude!.toStringAsFixed(5)}'].join(' · '),
          style: Theme.of(context).textTheme.bodySmall,
        ),
        Wrap(
          spacing: 8,
          children: syncTags(delayedSync: photo.delayedSync, clockSuspect: photo.clockSuspect),
        ),
      ],
    ),
  );
}
