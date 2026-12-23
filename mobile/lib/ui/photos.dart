import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';

import '../data/api.dart';
import '../data/app_state.dart';
import '../data/sync.dart';
import 'theme.dart';

/// รูปจากในเครื่องหรือจากเซิร์ฟเวอร์ กดเพื่อดูเต็มจอ
class SitePhoto extends StatefulWidget {
  const SitePhoto({required this.reportId, required this.photoId, required this.label, this.bytes, super.key});
  final String reportId;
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
      return await AppScope.read(context).api.getBytes('${SyncEngine.reportsPath}/${widget.reportId}/photos/${widget.photoId}');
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
